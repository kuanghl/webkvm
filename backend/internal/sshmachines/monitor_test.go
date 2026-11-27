package sshmachines

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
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
