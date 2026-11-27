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
// UI may poll it from several tabs, and each sample costs a full SSH handshake
// plus ~300 ms of wall clock (the CPU delta needs two /proc/stat reads).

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
	// Disks carries every real mount so a data volume filling up does not go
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

// Monitor samples and caches remote resource usage.
type Monitor struct {
	ttl time.Duration
	run execRunner

	mu       sync.Mutex
	cache    map[string]cachedSample
	inflight map[string]*sampleCall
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
		run:      defaultExecRunner,
		cache:    map[string]cachedSample{},
		inflight: map[string]*sampleCall{},
	}
}

// SetRunner replaces the exec seam (tests).
func (m *Monitor) SetRunner(fn execRunner) {
	if fn != nil {
		m.run = fn
	}
}

// SetTTL changes the cache window (tests).
func (m *Monitor) SetTTL(d time.Duration) {
	if d > 0 {
		m.ttl = d
	}
}

// Invalidate drops the cached sample of one machine (the UI uses it after a
// successful "test" run, so the next poll reflects the re-connected host).
func (m *Monitor) Invalidate(id string) {
	m.mu.Lock()
	delete(m.cache, id)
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

	m.mu.Lock()
	if c, ok := m.cache[id]; ok && time.Since(c.at) < m.ttl {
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

	metrics, err := m.collect(ctx, machine, sec)

	m.mu.Lock()
	call.metrics, call.err = metrics, err
	delete(m.inflight, id)
	if err == nil {
		m.cache[id] = cachedSample{metrics: metrics, at: time.Now()}
	}
	m.mu.Unlock()
	close(call.done)
	return metrics, err
}

func (m *Monitor) collect(ctx context.Context, machine *Machine, sec MachineSecret) (Metrics, error) {
	out, err := m.run(ctx, machine, sec, sampleScript)
	if err != nil {
		return Metrics{}, err
	}
	return parseMetrics(out)
}

// defaultExecRunner dials the machine (strict pinned host key) and runs the
// script in one session. Cancelling the context closes the connection, which
// is the only way to unblock a read on a wedged peer.
func defaultExecRunner(ctx context.Context, machine *Machine, sec MachineSecret, script string) (string, error) {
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

	sess, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("ssh session: %w", err)
	}
	defer sess.Close()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	out, err := sess.CombinedOutput(script)
	if err != nil {
		return "", fmt.Errorf("sample: %w", err)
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
		// Headline: the root filesystem when present, else the first real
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

// parseDisks turns `df -P -k` output into one row per real mount, sorted by
// mount point and capped. The header line is skipped by name, so a locale that
// translates it only costs the first row (which then fails the numeric parse).
func parseDisks(lines []string) []DiskUsage {
	seen := map[string]bool{}
	out := make([]DiskUsage, 0, len(lines))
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
		if usedKB <= totalKB {
			d.UsedPct = round1(float64(usedKB) / float64(totalKB) * 100)
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	if len(out) > maxDisks {
		out = out[:maxDisks]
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
