package sshmachines

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Resource monitoring for SSH machines.
//
// There is no agent and no extra port: the sample is one `sh -c` on the
// existing SSH transport, reading the files every Linux box already has
// (/proc, df). Telnet and serial machines are explicitly unsupported — their
// only channel is an interactive shell, and scraping a terminal is not a
// metric.
//
// The sample is cached for a few seconds and single-flighted per machine: the
// UI may poll it from several tabs, and each sample costs one channel on the
// pooled SSH transport plus ~300 ms of wall clock (the CPU delta needs two
// /proc/stat reads). Only a host with no pool (or a dead one) pays a dial.

// ErrMetricsUnsupported is returned for machines that have no metric source
// (telnet, serial, the built-in host card, which has its own host monitor).
var ErrMetricsUnsupported = errors.New("resource metrics need an ssh machine")

// DiskUsage is one mounted filesystem, as `df -P -k` reports it. Pseudo
// filesystems (tmpfs, devtmpfs, proc, …) are filtered out at parse time: they
// are noise on a resource panel and their "size" is a memory limit.
type DiskUsage struct {
	Filesystem string  `json:"filesystem"`
	Mount      string  `json:"mount"`
	TotalBytes uint64  `json:"total_bytes"`
	UsedBytes  uint64  `json:"used_bytes"`
	UsedPct    float64 `json:"used_percent"`
}

// Metrics is one resource sample of a remote machine.
type Metrics struct {
	SampledAt  time.Time `json:"sampled_at"`
	CPUs       int       `json:"cpus"`
	CPUPercent float64   `json:"cpu_percent"`
	Load1      float64   `json:"load1"`
	Load5      float64   `json:"load5"`
	Load15     float64   `json:"load15"`
	MemTotalKB uint64    `json:"mem_total_kb"`
	MemAvailKB uint64    `json:"mem_available_kb"`
	MemUsedPct float64   `json:"mem_used_percent"`
	// Disk is the filesystem holding "/" (the dashboard's headline number);
	// Disks carries the real mounts worth showing (fullest first, under 1 %
	// hidden except "/", capped) so a data volume filling up does not go
	// unnoticed.
	DiskTotalBytes uint64      `json:"disk_total_bytes"`
	DiskUsedBytes  uint64      `json:"disk_used_bytes"`
	DiskUsedPct    float64     `json:"disk_used_percent"`
	Disks          []DiskUsage `json:"disks,omitempty"`
	UptimeSeconds  int64       `json:"uptime_seconds"`
}

// sampleScript emits the raw files between markers so one round trip is enough
// and the parser can be strict about what it reads. -P and -k keep df portable
// and byte-parseable; the shell stays POSIX (busybox included), with grep -E
// and nproc's grep fallback.
const sampleScript = `export LC_ALL=C
echo '@@load'; cat /proc/loadavg
echo '@@cpu1'; head -1 /proc/stat
echo '@@mem'; grep -E '^(MemTotal|MemAvailable|MemFree):' /proc/meminfo
echo '@@disk'; df -P -k
echo '@@up'; cat /proc/uptime
echo '@@ncpu'; (nproc 2>/dev/null || grep -c '^processor' /proc/cpuinfo)
sleep 0.3
echo '@@cpu2'; head -1 /proc/stat
`

// execRunner runs a script on the machine and returns its combined output. It
// is a field so unit tests exercise parsing/caching without a live host.
type execRunner func(ctx context.Context, m *Machine, sec MachineSecret, script string) (string, error)

// sshSessionSource is the part of the SFTP registry the monitor needs: the
// pooled SSH transport and a way to drop it only when it is dead and idle.
type sshSessionSource interface {
	AcquireSSH(machineID string, timeout time.Duration) (*ssh.Client, func(), error)
	DropIdle(machineID string)
}

// sampleTimeout bounds one sample from the leader's perspective. The request
// that triggered it may be abandoned (the tab navigated away) and a wedged
// `df` on a hung NFS mount must not pin a pooled channel forever.
const sampleTimeout = 15 * time.Second

// noSFTPTTL remembers a host that speaks SSH but has no SFTP subsystem: the
// pooled session cannot be established, so sampling falls back to a plain
// dial. Retrying the pool on every poll would pay two handshakes each time.
const noSFTPTTL = 10 * time.Minute

// Monitor samples and caches remote resource usage.
type Monitor struct {
	// ttl is the fallback cache window; ttlSource, when set, is read on every
	// sample so the Settings page can change it without a restart.
	ttl       time.Duration
	ttlSource func() time.Duration
	run       execRunner
	sessions  sshSessionSource

	mu       sync.Mutex
	cache    map[string]cachedSample
	inflight map[string]*sampleCall
	noSFTP   map[string]time.Time
}

type cachedSample struct {
	metrics Metrics
	at      time.Time
}

type sampleCall struct {
	done    chan struct{}
	metrics Metrics
	err     error
}

// NewMonitor builds a Monitor with the default (SSH) runner and a 5 s cache.
func NewMonitor() *Monitor {
	return &Monitor{
		ttl:      5 * time.Second,
		cache:    map[string]cachedSample{},
		inflight: map[string]*sampleCall{},
		noSFTP:   map[string]time.Time{},
	}
}

// SetRunner replaces the exec seam (tests).
func (m *Monitor) SetRunner(fn execRunner) {
	if fn != nil {
		m.run = fn
	}
}

// SetTTL changes the fallback cache window (tests, and the initial value when
// no live source is wired).
func (m *Monitor) SetTTL(d time.Duration) {
	if d > 0 {
		m.ttl = d
	}
}

// SetTTLSource wires the live cache window, read on every sample. The Settings
// page writes the backing key, so an operator can trade freshness for SSH load
// without restarting the service.
func (m *Monitor) SetTTLSource(fn func() time.Duration) {
	if fn != nil {
		m.ttlSource = fn
	}
}

// SetSessions lets samples reuse the pooled SSH transport instead of dialing a
// fresh connection every poll. Nil keeps the historical dial-per-sample path.
func (m *Monitor) SetSessions(src sshSessionSource) {
	m.sessions = src
}

// cacheTTL reads the live window, falling back to the static one when the
// source is missing or answers nonsense.
func (m *Monitor) cacheTTL() time.Duration {
	if m.ttlSource != nil {
		if d := m.ttlSource(); d > 0 {
			return d
		}
	}
	return m.ttl
}

// Invalidate drops every cached fact about one machine: the sample and the
// "no SFTP subsystem" mark. The API calls it after an edit, a re-pin or a
// successful test, so the next poll reflects the reconnected host.
func (m *Monitor) Invalidate(id string) {
	m.mu.Lock()
	delete(m.cache, id)
	delete(m.noSFTP, id)
	m.mu.Unlock()
}

// Peek returns a fresh cached sample without touching credentials or the
// network. The metrics handler uses it so a cache hit does not re-read and
// unmarshal the whole secrets file (GetSecret) before Sample can answer.
func (m *Monitor) Peek(id string) (Metrics, bool) {
	ttl := m.cacheTTL()
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cache[id]
	if !ok || time.Since(c.at) >= ttl {
		return Metrics{}, false
	}
	return c.metrics, true
}

// sftpMissing reports whether the machine recently refused an SFTP subsystem.
func (m *Monitor) sftpMissing(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.noSFTP[id]
	return ok && time.Since(at) < noSFTPTTL
}

func (m *Monitor) markSFTPMissing(id string) {
	m.mu.Lock()
	m.noSFTP[id] = time.Now()
	m.mu.Unlock()
}

// Sample returns the machine's resources, joining an in-flight sample or the
// cached one when it is younger than the TTL.
func (m *Monitor) Sample(ctx context.Context, machine *Machine, sec MachineSecret) (Metrics, error) {
	if machine == nil {
		return Metrics{}, errors.New("no machine")
	}
	if machine.Protocol != ProtocolSSH || machine.Builtin {
		return Metrics{}, ErrMetricsUnsupported
	}
	id := machine.ID

	ttl := m.cacheTTL()
	m.mu.Lock()
	if c, ok := m.cache[id]; ok && time.Since(c.at) < ttl {
		m.mu.Unlock()
		return c.metrics, nil
	}
	if call, ok := m.inflight[id]; ok {
		m.mu.Unlock()
		select {
		case <-call.done:
			return call.metrics, call.err
		case <-ctx.Done():
			return Metrics{}, ctx.Err()
		}
	}
	call := &sampleCall{done: make(chan struct{})}
	m.inflight[id] = call
	m.mu.Unlock()

	// The leader's request must not own shared work: if that tab navigates
	// away, every caller that joined the in-flight sample would receive a
	// cancellation for a machine that is perfectly healthy. Run it on a
	// detached context with its own deadline, and always clear the in-flight
	// slot (a panic must not leave every future poll blocking on it).
	sampleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sampleTimeout)
	defer cancel()

	var metrics Metrics
	var err error
	completed := false
	defer func() {
		m.mu.Lock()
		if !completed {
			err = errors.New("sample interrupted")
		}
		call.metrics, call.err = metrics, err
		delete(m.inflight, id)
		if call.err == nil {
			m.cache[id] = cachedSample{metrics: metrics, at: time.Now()}
		}
		m.mu.Unlock()
		close(call.done)
	}()

	metrics, err = m.collect(sampleCtx, machine, sec)
	completed = true
	return metrics, err
}

func (m *Monitor) collect(ctx context.Context, machine *Machine, sec MachineSecret) (Metrics, error) {
	out, err := m.exec(ctx, machine, sec, sampleScript)
	if err != nil {
		return Metrics{}, err
	}
	return parseMetrics(out)
}

// exec runs the sample script. Tests replace the whole step through SetRunner;
// production prefers the pooled transport, which is what the Files tab keeps
// alive, and only dials when there is no pool or the pooled connection died.
func (m *Monitor) exec(ctx context.Context, machine *Machine, sec MachineSecret, script string) (string, error) {
	if m.run != nil {
		return m.run(ctx, machine, sec, script)
	}
	if m.sessions != nil && !m.sftpMissing(machine.ID) {
		if client, release, err := m.sessions.AcquireSSH(machine.ID, 10*time.Second); err == nil {
			// release is idempotent: the defer covers a panic, the explicit
			// call frees the lease before DropIdle decides whether the pooled
			// transport may be closed.
			defer release()
			out, runErr := runOnClient(ctx, client, script)
			release()
			if runErr == nil {
				return out, nil
			}
			var exitErr *ssh.ExitError
			if errors.As(runErr, &exitErr) {
				// The transport answered; the script itself failed. Retrying
				// on a new connection would just fail again.
				return "", fmt.Errorf("sample: %w", runErr)
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				// Our own deadline closed the channel. The pooled transport
				// is healthy and may be carrying someone else's transfer.
				return "", ctxErr
			}
			// A refused channel (server-side MaxSessions, typically because a
			// transfer is using them) does not mean the transport is dead:
			// dropping it would cut that transfer. Try a fresh connection
			// below without evicting the shared one.
			var openErr *sessionOpenError
			if !errors.As(runErr, &openErr) {
				// The pooled transport died since it was dialed (host reboot,
				// network flap, idle reaper), or the command failed for a
				// reason we cannot tell apart. Drop it only if nobody leases
				// it: a cosmetic sample must never cut a running transfer.
				m.sessions.DropIdle(machine.ID)
			}
		} else {
			// A host can speak SSH without an SFTP subsystem. AcquireSSH needs
			// SFTP to pool; metrics do not, so fall through to a plain dial —
			// and remember the refusal so every later poll does not pay two
			// handshakes. Any other error (unreachable, key changed, auth
			// refused) is the real answer: re-dialing would only double the
			// wait before the UI sees it.
			var sftpErr *SFTPSubsystemError
			if errors.As(err, &sftpErr) {
				m.markSFTPMissing(machine.ID)
			} else if !errors.Is(err, errSessionClosed) && !errors.Is(err, ErrNoSSHSession) {
				return "", err
			}
		}
	}
	return dialAndRun(ctx, machine, sec, script)
}

// dialAndRun dials the machine (strict pinned host key) and runs the script in
// one session. Cancelling the context closes the connection, which is the only
// way to unblock a read on a wedged peer.
func dialAndRun(ctx context.Context, machine *Machine, sec MachineSecret, script string) (string, error) {
	client, err := Dial(machine, sec, 10*time.Second)
	if err != nil {
		return "", err
	}
	defer client.Close()

	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			_ = client.Close()
		case <-stopped:
		}
	}()

	return runOnClient(ctx, client, script)
}

// sessionOpenError marks a channel that was never opened (MaxSessions, a
// shutting-down server). The transport itself may still be healthy, so the
// monitor must not evict it on this error.
type sessionOpenError struct{ err error }

func (e *sessionOpenError) Error() string { return "ssh session: " + e.err.Error() }
func (e *sessionOpenError) Unwrap() error { return e.err }

// runOnClient runs the script in a new channel on an existing transport.
// Cancelling the context closes only this session: a pooled connection is
// shared with the Files tab and must survive an abandoned sample.
func runOnClient(ctx context.Context, client *ssh.Client, script string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", &sessionOpenError{err: err}
	}
	defer sess.Close()
	if err := ctx.Err(); err != nil {
		return "", err
	}

	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			_ = sess.Close()
		case <-stopped:
		}
	}()

	out, err := sess.CombinedOutput(script)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// parseMetrics turns the marker-delimited script output into a Metrics value.
// Every section is optional in the sense that a missing one leaves its field
// zero instead of failing the whole sample: a stripped container may lack
// /proc/loadavg while still reporting memory and disk.
func parseMetrics(raw string) (Metrics, error) {
	sections := splitSections(raw)
	if len(sections) == 0 {
		return Metrics{}, errors.New("empty sample")
	}

	metrics := Metrics{SampledAt: time.Now()}

	if line := firstLine(sections["load"]); line != "" {
		f := strings.Fields(line)
		if len(f) >= 3 {
			metrics.Load1, _ = strconv.ParseFloat(f[0], 64)
			metrics.Load5, _ = strconv.ParseFloat(f[1], 64)
			metrics.Load15, _ = strconv.ParseFloat(f[2], 64)
		}
	}

	if line := firstLine(sections["ncpu"]); line != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && n > 0 {
			metrics.CPUs = n
		}
	}

	prev, prevOK := parseCPULine(firstLine(sections["cpu1"]))
	cur, curOK := parseCPULine(firstLine(sections["cpu2"]))
	if prevOK && curOK {
		if pct, ok := cpuPercent(prev, cur); ok {
			metrics.CPUPercent = pct
		}
	}

	var memTotal, memAvail, memFree uint64
	for _, line := range sections["mem"] {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSuffix(fields[0], ":") {
		case "MemTotal":
			memTotal = v
		case "MemAvailable":
			memAvail = v
		case "MemFree":
			memFree = v
		}
	}
	if memAvail == 0 {
		memAvail = memFree
	}
	if memTotal > 0 {
		metrics.MemTotalKB = memTotal
		metrics.MemAvailKB = memAvail
		if memAvail <= memTotal {
			metrics.MemUsedPct = round1(float64(memTotal-memAvail) / float64(memTotal) * 100)
		}
	}

	if disks := parseDisks(sections["disk"]); len(disks) > 0 {
		metrics.Disks = disks
		// Headline: the root filesystem when present, else the fullest real
		// mount (a chroot/container may not mount anything at "/").
		root := disks[0]
		for _, d := range disks {
			if d.Mount == "/" {
				root = d
				break
			}
		}
		metrics.DiskTotalBytes = root.TotalBytes
		metrics.DiskUsedBytes = root.UsedBytes
		metrics.DiskUsedPct = root.UsedPct
	}

	if line := firstLine(sections["up"]); line != "" {
		f := strings.Fields(line)
		if len(f) > 0 {
			if up, err := strconv.ParseFloat(f[0], 64); err == nil {
				metrics.UptimeSeconds = int64(up)
			}
		}
	}

	return metrics, nil
}

// splitSections groups output lines by the "@@name" markers the script prints.
func splitSections(raw string) map[string][]string {
	out := map[string][]string{}
	current := ""
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "@@") {
			current = strings.TrimSpace(strings.TrimPrefix(line, "@@"))
			continue
		}
		if current == "" || strings.TrimSpace(line) == "" {
			continue
		}
		out[current] = append(out[current], line)
	}
	return out
}

// maxDisks bounds the payload: a host with hundreds of bind mounts (containers,
// snaps) would otherwise turn every sample into a large document.
const maxDisks = 24

// pseudoFS prefixes/sources that are not real storage. tmpfs and devtmpfs
// report a memory limit as their size; squashfs is a snap package; the rest are
// kernel interfaces.
var pseudoFS = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "devpts": true, "proc": true, "sysfs": true,
	"cgroup": true, "cgroup2": true, "pstore": true, "bpf": true, "debugfs": true,
	"tracefs": true, "securityfs": true, "configfs": true, "fusectl": true,
	"mqueue": true, "hugetlbfs": true, "ramfs": true, "squashfs": true, "nsfs": true,
	"autofs": true, "binfmt_misc": true, "none": true, "udev": true, "shm": true,
}

// minDiskPct hides mounts that are effectively empty from the panel: a host
// with a dozen bind mounts spends the whole list on 0 % noise and the volume
// that is actually filling up scrolls away. "/" is never hidden — it is the
// headline number.
const minDiskPct = 1.0

// parseDisks turns `df -P -k` output into one row per real mount, sorted by
// used percentage (fullest first) and capped. Mounts under minDiskPct are
// dropped unless they are "/", and "/" is force-kept even when the cap would
// otherwise evict it (which is why the last row can look out of order). The
// header line is skipped by name, so a locale that translates it only costs
// the first row (which then fails the numeric parse).
func parseDisks(lines []string) []DiskUsage {
	seen := map[string]bool{}
	all := make([]DiskUsage, 0, len(lines))
	for _, line := range lines {
		f := strings.Fields(line)
		// Filesystem 1024-blocks Used Available Capacity Mounted-on
		if len(f) < 6 || f[0] == "Filesystem" {
			continue
		}
		if pseudoFS[strings.ToLower(f[0])] {
			continue
		}
		totalKB, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil || totalKB == 0 {
			continue
		}
		usedKB, err := strconv.ParseUint(f[2], 10, 64)
		if err != nil {
			continue
		}
		// A mount point may contain spaces; `df -P` keeps them raw, and the
		// first five fields are fixed.
		mount := strings.Join(f[5:], " ")
		if seen[mount] {
			continue
		}
		seen[mount] = true
		d := DiskUsage{
			Filesystem: f[0],
			Mount:      mount,
			TotalBytes: totalKB * 1024,
			UsedBytes:  usedKB * 1024,
		}
		// df can report Used > 1024-blocks on btrfs and overprovisioned thin
		// volumes. Leaving 0 would filter a full filesystem out of the list,
		// so clamp to 100 instead.
		d.UsedPct = round1(float64(usedKB) / float64(totalKB) * 100)
		if d.UsedPct > 100 {
			d.UsedPct = 100
		}
		all = append(all, d)
	}

	out := make([]DiskUsage, 0, len(all))
	for _, d := range all {
		if d.UsedPct >= minDiskPct || d.Mount == "/" {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		// A rootless chroot whose only mount is nearly empty: reporting
		// nothing is worse than reporting the one real filesystem.
		out = all
	}

	// Fullest first: the mount that needs attention belongs at the top of a
	// 24-row list, not after every /snap entry. Ties stay stable by path.
	fullestFirst := func(i, j int) bool {
		if out[i].UsedPct != out[j].UsedPct {
			return out[i].UsedPct > out[j].UsedPct
		}
		return out[i].Mount < out[j].Mount
	}
	sort.Slice(out, fullestFirst)
	if len(out) > maxDisks {
		// The cap must not evict "/": the headline numbers and the disk card
		// read the root mount, and hiding it behind 24 fuller volumes would
		// make the panel contradict itself.
		root := -1
		for i, d := range out {
			if d.Mount == "/" {
				root = i
				break
			}
		}
		var rootDisk DiskUsage
		keepRoot := root >= maxDisks
		if keepRoot {
			rootDisk = out[root]
		}
		out = out[:maxDisks]
		if keepRoot {
			out[maxDisks-1] = rootDisk
			sort.Slice(out, fullestFirst)
		}
	}
	return out
}

func firstLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}

// cpuTimes is the aggregate /proc/stat line: total jiffies and the idle part
// (idle + iowait).
type cpuTimes struct {
	total uint64
	idle  uint64
}

func parseCPULine(line string) (cpuTimes, bool) {
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return cpuTimes{}, false
	}
	var total uint64
	values := make([]uint64, 0, 8)
	for _, tok := range f[1:] {
		v, err := strconv.ParseUint(tok, 10, 64)
		if err != nil {
			break
		}
		values = append(values, v)
	}
	if len(values) < 4 {
		return cpuTimes{}, false
	}
	if len(values) > 8 {
		// guest/guest_nice are already accounted in user/nice.
		values = values[:8]
	}
	for _, v := range values {
		total += v
	}
	idle := values[3]
	if len(values) > 4 {
		idle += values[4] // iowait
	}
	if total == 0 {
		return cpuTimes{}, false
	}
	return cpuTimes{total: total, idle: idle}, true
}

func cpuPercent(prev, cur cpuTimes) (float64, bool) {
	if cur.total <= prev.total {
		return 0, false
	}
	total := cur.total - prev.total
	idle := uint64(0)
	if cur.idle >= prev.idle {
		idle = cur.idle - prev.idle
	}
	if idle > total {
		idle = total
	}
	return round1(float64(total-idle) / float64(total) * 100), true
}

func round1(v float64) float64 {
	if v < 0 {
		return 0
	}
	return float64(int64(v*10+0.5)) / 10
}
