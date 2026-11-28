package sshmachines

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const sampleOutput = `@@load
0.52 0.58 0.59 1/234 5678
@@cpu1
cpu  100 0 100 800 0 0 0 0 0 0
@@mem
MemTotal:       16384000 kB
MemAvailable:    4096000 kB
MemFree:         1000000 kB
@@disk
Filesystem     1024-blocks     Used Available Capacity Mounted on
udev               8000000        0   8000000       0% /dev
tmpfs              1600000     1200   1598800       1% /run
/dev/sda1        102400000 51200000 51200000      50% /
/dev/sdb1        204800000 102400000 102400000     50% /data
tmpfs             16000000        0  16000000       0% /dev/shm
/dev/sda2         10240000  1024000   9216000      10% /boot
@@up
12345.67 23456.78
@@ncpu
4
@@cpu2
cpu  150 0 150 900 0 0 0 0 0 0
`

func TestParseMetrics(t *testing.T) {
	m, err := parseMetrics(sampleOutput)
	if err != nil {
		t.Fatal(err)
	}
	if m.CPUs != 4 {
		t.Errorf("CPUs = %d, want 4", m.CPUs)
	}
	if m.Load1 != 0.52 || m.Load5 != 0.58 || m.Load15 != 0.59 {
		t.Errorf("load = %v/%v/%v", m.Load1, m.Load5, m.Load15)
	}
	// delta: total 200, idle 100 -> 50% busy
	if m.CPUPercent != 50 {
		t.Errorf("CPUPercent = %v, want 50", m.CPUPercent)
	}
	if m.MemTotalKB != 16384000 || m.MemAvailKB != 4096000 {
		t.Errorf("mem = %d/%d", m.MemTotalKB, m.MemAvailKB)
	}
	if m.MemUsedPct != 75 {
		t.Errorf("MemUsedPct = %v, want 75", m.MemUsedPct)
	}
	if m.DiskTotalBytes != 102400000*1024 || m.DiskUsedBytes != 51200000*1024 {
		t.Errorf("disk = %d/%d", m.DiskTotalBytes, m.DiskUsedBytes)
	}
	if m.DiskUsedPct != 50 {
		t.Errorf("DiskUsedPct = %v, want 50", m.DiskUsedPct)
	}
	if m.UptimeSeconds != 12345 {
		t.Errorf("Uptime = %d", m.UptimeSeconds)
	}

	// Every real mount is reported, pseudo filesystems are not, and the
	// headline numbers still come from "/".
	if len(m.Disks) != 3 {
		t.Fatalf("Disks = %+v, want the three real mounts", m.Disks)
	}
	byMount := map[string]DiskUsage{}
	for _, d := range m.Disks {
		byMount[d.Mount] = d
	}
	for _, mount := range []string{"/", "/boot", "/data"} {
		if _, ok := byMount[mount]; !ok {
			t.Errorf("missing mount %s in %+v", mount, m.Disks)
		}
	}
	for _, mount := range []string{"/dev", "/run", "/dev/shm"} {
		if _, ok := byMount[mount]; ok {
			t.Errorf("pseudo filesystem %s must be filtered out", mount)
		}
	}
	if byMount["/data"].UsedBytes != 102400000*1024 {
		t.Errorf("/data used = %d", byMount["/data"].UsedBytes)
	}
	if m.DiskUsedBytes != byMount["/"].UsedBytes {
		t.Errorf("headline disk must come from /, got %d", m.DiskUsedBytes)
	}
}

// A stripped host (container without /proc/loadavg, no df) must still return
// whatever it did answer instead of failing the whole sample.
func TestParseMetricsToleratesMissingSections(t *testing.T) {
	m, err := parseMetrics("@@mem\nMemTotal: 1000 kB\nMemAvailable: 250 kB\n")
	if err != nil {
		t.Fatal(err)
	}
	if m.MemUsedPct != 75 || m.CPUs != 0 || m.CPUPercent != 0 {
		t.Fatalf("unexpected: %+v", m)
	}

	if _, err := parseMetrics(""); err == nil {
		t.Fatal("an empty sample must be an error")
	}
}

// MemAvailable is missing on ancient kernels; MemFree is the documented
// fallback, and it must be used as such (not as zero available = 100% used).
func TestParseMetricsFallsBackToMemFree(t *testing.T) {
	m, err := parseMetrics("@@mem\nMemTotal: 1000 kB\nMemFree: 400 kB\n")
	if err != nil {
		t.Fatal(err)
	}
	if m.MemAvailKB != 400 || m.MemUsedPct != 60 {
		t.Fatalf("mem = %+v", m)
	}
}

func TestParseMetricsRejectsGarbageCPULine(t *testing.T) {
	m, err := parseMetrics("@@cpu1\nnot a cpu line\n@@cpu2\ncpu 1 2 3 4\n")
	if err != nil {
		t.Fatal(err)
	}
	if m.CPUPercent != 0 {
		t.Fatalf("CPUPercent = %v, want 0 when the line cannot be parsed", m.CPUPercent)
	}
}

func mkMachine(id, protocol string) *Machine {
	return &Machine{ID: id, Name: id, Protocol: protocol, Host: "h", Port: 22, User: "u"}
}

func TestMonitorCachesAndSingleFlights(t *testing.T) {
	mon := NewMonitor()
	mon.SetTTL(time.Hour)

	var calls int
	var mu sync.Mutex
	release := make(chan struct{})
	mon.SetRunner(func(ctx context.Context, m *Machine, sec MachineSecret, script string) (string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		return sampleOutput, nil
	})

	var wg sync.WaitGroup
	results := make([]Metrics, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			got, err := mon.Sample(context.Background(), mkMachine("m1", ProtocolSSH), MachineSecret{})
			if err != nil {
				t.Errorf("sample: %v", err)
				return
			}
			results[i] = got
		}(i)
	}
	// Both goroutines join the same in-flight sample.
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	mu.Lock()
	n := calls
	mu.Unlock()
	if n != 1 {
		t.Fatalf("runner calls = %d, want 1 (single-flight)", n)
	}
	if results[0].CPUPercent != results[1].CPUPercent {
		t.Fatalf("concurrent callers saw different samples: %+v / %+v", results[0], results[1])
	}

	// Cached within the TTL: no second call.
	if _, err := mon.Sample(context.Background(), mkMachine("m1", ProtocolSSH), MachineSecret{}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("runner calls after cache hit = %d, want 1", calls)
	}
}

func TestMonitorDoesNotCacheFailures(t *testing.T) {
	mon := NewMonitor()
	mon.SetTTL(time.Hour)
	var calls int
	mon.SetRunner(func(ctx context.Context, m *Machine, sec MachineSecret, script string) (string, error) {
		calls++
		return "", errors.New("connection refused")
	})
	m := mkMachine("m1", ProtocolSSH)
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err == nil {
		t.Fatal("expected the runner error")
	}
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err == nil {
		t.Fatal("expected the runner error again")
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (a failure must not be cached)", calls)
	}
}

func TestMonitorRejectsUnsupportedProtocols(t *testing.T) {
	mon := NewMonitor()
	for _, proto := range []string{ProtocolTelnet, ProtocolSerial, ProtocolMosh, ProtocolLocal} {
		if _, err := mon.Sample(context.Background(), mkMachine("x", proto), MachineSecret{}); !errors.Is(err, ErrMetricsUnsupported) {
			t.Fatalf("%s: err = %v, want ErrMetricsUnsupported", proto, err)
		}
	}
	// The built-in host card has its own monitor even when labelled ssh.
	host := mkMachine("host", ProtocolSSH)
	host.Builtin = true
	if _, err := mon.Sample(context.Background(), host, MachineSecret{}); !errors.Is(err, ErrMetricsUnsupported) {
		t.Fatalf("builtin: err = %v", err)
	}
}

func TestMonitorInvalidateRefreshes(t *testing.T) {
	mon := NewMonitor()
	mon.SetTTL(time.Hour)
	var calls int
	mon.SetRunner(func(ctx context.Context, m *Machine, sec MachineSecret, script string) (string, error) {
		calls++
		return sampleOutput, nil
	})
	m := mkMachine("m1", ProtocolSSH)
	_, _ = mon.Sample(context.Background(), m, MachineSecret{})
	mon.Invalidate("m1")
	_, _ = mon.Sample(context.Background(), m, MachineSecret{})
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 after Invalidate", calls)
	}
}

// The sampling script must stay POSIX: markers, /proc, df -P -k and a portable
// nproc fallback. This pins the contract the parser relies on.
func TestSampleScriptShape(t *testing.T) {
	for _, marker := range []string{"@@load", "@@cpu1", "@@cpu2", "@@mem", "@@disk", "@@up", "@@ncpu"} {
		if !strings.Contains(sampleScript, marker) {
			t.Errorf("script missing %s", marker)
		}
	}
	if strings.Contains(sampleScript, "bash") {
		t.Error("script must not require bash")
	}
}

// A mount point with spaces must survive parsing (df -P keeps them raw), and a
// host with hundreds of binds is capped so one sample cannot become huge.
func TestParseDisksHandlesSpacesAndCap(t *testing.T) {
	lines := []string{
		"Filesystem 1024-blocks Used Available Capacity Mounted on",
		"/dev/sdc1 1000 500 500 50% /mnt/my data",
	}
	for i := 0; i < maxDisks+5; i++ {
		lines = append(lines, "/dev/loop"+strconv.Itoa(i)+" 1000 100 900 10% /snap/app"+strconv.Itoa(i))
	}
	disks := parseDisks(lines)
	if len(disks) != maxDisks {
		t.Fatalf("disks = %d, want the cap %d", len(disks), maxDisks)
	}
	found := false
	for _, d := range disks {
		if d.Mount == "/mnt/my data" {
			found = true
			if d.UsedBytes != 500*1024 {
				t.Errorf("used = %d", d.UsedBytes)
			}
		}
	}
	if !found {
		t.Fatalf("mount with spaces missing: %+v", disks)
	}
}

// The headline falls back to the first real mount when nothing is mounted at
// "/" (a chroot or a container with a relocated root).
func TestParseMetricsDiskFallbackWithoutRoot(t *testing.T) {
	m, err := parseMetrics("@@disk\n/dev/vdb1 2000 500 1500 25% /srv\n")
	if err != nil {
		t.Fatal(err)
	}
	if m.DiskUsedPct != 25 || len(m.Disks) != 1 || m.Disks[0].Mount != "/srv" {
		t.Fatalf("unexpected: %+v", m)
	}
}

// The panel lists the mount that needs attention first and drops the mostly
// empty ones; "/" stays even when it is nearly empty because it is the
// headline number.
func TestParseDisksSortsByUsageAndHidesEmpty(t *testing.T) {
	disks := parseDisks([]string{
		"Filesystem 1024-blocks Used Available Capacity Mounted on",
		"/dev/sda1 1000 400 600 40% /",
		"/dev/sdb1 1000 900 100 90% /data",
		"/dev/sdc1 1000 4 996 0% /boot",
		"tmpfs 1000 10 990 1% /run",
	})
	if len(disks) != 2 {
		t.Fatalf("disks = %+v, want /data and / only", disks)
	}
	if disks[0].Mount != "/data" || disks[0].UsedPct != 90 {
		t.Errorf("first disk = %+v, want the fullest mount", disks[0])
	}
	if disks[1].Mount != "/" {
		t.Errorf("second disk = %+v, want /", disks[1])
	}
}

// A host with more full mounts than the cap must still report "/": the disk
// card reads it, and dropping it would make the panel contradict itself.
func TestParseDisksKeepsRootUnderCap(t *testing.T) {
	lines := []string{"Filesystem 1024-blocks Used Available Capacity Mounted on"}
	lines = append(lines, "/dev/root 1000 2 998 0% /")
	for i := 0; i < maxDisks+5; i++ {
		lines = append(lines, "/dev/data"+strconv.Itoa(i)+" 1000 900 100 90% /data"+strconv.Itoa(i))
	}
	disks := parseDisks(lines)
	if len(disks) != maxDisks {
		t.Fatalf("disks = %d, want %d", len(disks), maxDisks)
	}
	found := false
	for _, d := range disks {
		if d.Mount == "/" {
			found = true
		}
	}
	if !found {
		t.Fatalf("root dropped by the cap: %+v", disks)
	}
}

// The live TTL source is read per sample, so a Settings change applies without
// a restart.
func TestMonitorTTLSource(t *testing.T) {
	mon := NewMonitor()
	var calls int
	mon.SetRunner(func(ctx context.Context, m *Machine, sec MachineSecret, script string) (string, error) {
		calls++
		return sampleOutput, nil
	})
	ttl := time.Hour
	mon.SetTTLSource(func() time.Duration { return ttl })
	m := mkMachine("m1", ProtocolSSH)
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 inside the TTL", calls)
	}
	ttl = time.Nanosecond
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 after the TTL source shortened to zero", calls)
	}

	// A source that answers zero/negative (a hand-edited settings file or a
	// wiring bug) must fall back to the static window, not disable the cache.
	mon.SetTTL(time.Hour)
	for _, bad := range []time.Duration{0, -time.Second} {
		ttl = bad
		if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err != nil {
			t.Fatal(err)
		}
	}
	before := calls
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err != nil {
		t.Fatal(err)
	}
	if calls != before {
		t.Fatalf("calls = %d after %d, want cached", calls, before)
	}
}

// Used > total (btrfs, thin volumes) used to leave UsedPct at 0, which the
// under-1% filter then hid: a full filesystem disappeared from the panel.
func TestParseDisksClampsOverfullFilesystem(t *testing.T) {
	disks := parseDisks([]string{
		"Filesystem 1024-blocks Used Available Capacity Mounted on",
		"/dev/sdb1 1000 1200 0 120% /data",
	})
	if len(disks) != 1 || disks[0].Mount != "/data" {
		t.Fatalf("disks = %+v, want /data", disks)
	}
	if disks[0].UsedPct != 100 {
		t.Fatalf("UsedPct = %v, want 100", disks[0].UsedPct)
	}
}

// stubSessions drives the monitor/pool classification without an sshd.
type stubSessions struct {
	acquireErr error
	dropped    []string
}

func (s *stubSessions) AcquireSSH(string, time.Duration) (*ssh.Client, func(), error) {
	return nil, nil, s.acquireErr
}

func (s *stubSessions) DropIdle(id string) { s.dropped = append(s.dropped, id) }

// A dial/full-connection failure is the real answer: it must not fall through
// to a second dial that doubles the wait before the UI sees the error.
func TestMonitorReturnsPoolErrorWithoutFallback(t *testing.T) {
	mon := NewMonitor()
	sentinel := errors.New("no route to host")
	stub := &stubSessions{acquireErr: sentinel}
	mon.SetSessions(stub)
	m := &Machine{ID: "m1", Protocol: ProtocolSSH, Host: "127.0.0.1", Port: 1, User: "u"}
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want the pool error", err)
	}
	if len(stub.dropped) != 0 {
		t.Fatalf("dropped = %v, want no eviction", stub.dropped)
	}
}

// A host without an SFTP subsystem falls back to a plain dial and remembers
// the refusal, so later polls do not pay two handshakes each time.
func TestMonitorMarksMissingSFTPAndFallsBack(t *testing.T) {
	mon := NewMonitor()
	stub := &stubSessions{acquireErr: &SFTPSubsystemError{Err: errors.New("subsystem disabled"), Machine: "m1"}}
	mon.SetSessions(stub)
	m := &Machine{ID: "m1", Protocol: ProtocolSSH, Host: "127.0.0.1", Port: 1, User: "u"}
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err == nil {
		t.Fatal("expected the fallback dial to fail")
	}
	if !mon.sftpMissing("m1") {
		t.Fatal("the missing-SFTP mark was not recorded")
	}
	// The next sample skips the pool entirely: the stub would still answer
	// with the same error, and the mark makes it irrelevant.
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); err == nil {
		t.Fatal("expected the fallback dial to fail again")
	}
}

// A reaped entry between Get and the lease is not "no SSH transport": it is a
// race to retry with a fresh dial.
func TestMonitorRetriesReapedPoolEntry(t *testing.T) {
	mon := NewMonitor()
	mon.SetSessions(&stubSessions{acquireErr: errSessionClosed})
	m := &Machine{ID: "m1", Protocol: ProtocolSSH, Host: "127.0.0.1", Port: 1, User: "u"}
	if _, err := mon.Sample(context.Background(), m, MachineSecret{}); errors.Is(err, errSessionClosed) {
		t.Fatal("the reaped-entry error leaked instead of falling back to a dial")
	}
}

// A rootless chroot whose only filesystem is nearly empty still reports it:
// filtering every row would leave the panel blank.
func TestParseDisksKeepsOnlyMountWhenAllAreSmall(t *testing.T) {
	disks := parseDisks([]string{
		"Filesystem 1024-blocks Used Available Capacity Mounted on",
		"/dev/vdb1 1000 2 998 0% /srv",
	})
	if len(disks) != 1 || disks[0].Mount != "/srv" {
		t.Fatalf("disks = %+v, want /srv", disks)
	}
}
