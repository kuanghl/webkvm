package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"webkvm/internal/models"
	"webkvm/internal/sshmachines"
)

// metricsFixture builds a Handler whose machine module samples through a fake
// runner, so the endpoint is exercised without an SSH server.
func metricsFixture(t *testing.T, sample string) (*Handler, *sshmachines.Store, *int) {
	t.Helper()
	dir := t.TempDir()
	store := sshmachines.NewStore(dir+"/machines.json", dir+"/secrets.json")
	mod := sshmachines.NewModule(store, nil, dir)
	// The module starts the SFTP session GC; the package's goleak check would
	// flag it as a leak in this test.
	t.Cleanup(mod.Close)
	calls := 0
	mod.Monitor.SetRunner(func(ctx context.Context, m *sshmachines.Machine, sec sshmachines.MachineSecret, script string) (string, error) {
		calls++
		return sample, nil
	})
	return &Handler{machines: store, machineModule: mod, sftpSessions: mod.Sessions, transfers: mod.Transfers}, store, &calls
}

func metricsReq(h *Handler, id, user, role string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/ssh-machines/"+id+"/metrics", nil)
	req.Header.Set("X-User", user)
	req.Header.Set("X-Role", role)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	h.MachineMetrics(rec, req)
	return rec
}

const metricsSample = `@@load
0.10 0.20 0.30 1/10 20
@@cpu1
cpu  10 0 10 80 0 0 0 0 0 0
@@mem
MemTotal:       2000 kB
MemAvailable:    500 kB
@@disk
Filesystem 1024-blocks Used Available Capacity Mounted on
/dev/vda1 10000 2500 7500 25% /
/dev/vdb1 1000 900 100 90% /data
@@up
3600.00 7200.00
@@ncpu
2
@@cpu2
cpu  15 0 15 90 0 0 0 0 0 0
`

func TestMachineMetricsReturnsSample(t *testing.T) {
	h, store, calls := metricsFixture(t, metricsSample)
	m, err := store.Create(sshmachines.CreateRequest{
		Name: "box", Protocol: sshmachines.ProtocolSSH, Host: "10.0.0.5", Port: 22, User: "root",
		AuthType: "password", Secret: &sshmachines.SecretInput{Password: "x"},
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := metricsReq(h, m.ID, "alice", models.RoleOperator)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d: %s", rec.Code, rec.Body.String())
	}
	var got sshmachines.Metrics
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.CPUPercent != 50 || got.MemUsedPct != 75 || got.DiskUsedPct != 25 || got.CPUs != 2 {
		t.Fatalf("unexpected metrics: %+v", got)
	}
	// The disks array is the public contract the Resources tab renders
	// (mount/used_percent/used_bytes/total_bytes). Assert the wire keys, not
	// the same Go struct the handler encoded.
	if len(got.Disks) != 2 || got.Disks[0].Mount != "/data" {
		t.Fatalf("disks = %+v, want /data first then /", got.Disks)
	}
	var wire struct {
		Disks []map[string]any `json:"disks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Disks) != 2 {
		t.Fatalf("wire disks = %+v", wire.Disks)
	}
	for _, key := range []string{"filesystem", "mount", "total_bytes", "used_bytes", "used_percent"} {
		if _, ok := wire.Disks[0][key]; !ok {
			t.Errorf("disk JSON is missing %q: %+v", key, wire.Disks[0])
		}
	}
	if *calls != 1 {
		t.Fatalf("runner calls = %d, want 1", *calls)
	}

	// Cached: a second poll inside the window must not dial again.
	if rec := metricsReq(h, m.ID, "alice", models.RoleOperator); rec.Code != http.StatusOK {
		t.Fatalf("second poll: %d", rec.Code)
	}
	if *calls != 1 {
		t.Fatalf("runner calls after cache hit = %d, want 1", *calls)
	}
}

func TestMachineMetricsRefusesNonSSH(t *testing.T) {
	h, store, _ := metricsFixture(t, metricsSample)
	m, err := store.Create(sshmachines.CreateRequest{
		Name: "console", Protocol: sshmachines.ProtocolTelnet, Host: "10.0.0.9", Port: 23,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := metricsReq(h, m.ID, "alice", models.RoleOperator)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("code = %d, want 501", rec.Code)
	}
}

func TestMachineMetricsUnknownMachineIs404(t *testing.T) {
	h, _, _ := metricsFixture(t, metricsSample)
	rec := metricsReq(h, "nope", "alice", models.RoleOperator)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
}

// The host card is admin-only on every machine surface; a non-admin must get
// the same answer as for an id that does not exist (no confirmation).
func TestMachineMetricsHostCardIsAdminOnly(t *testing.T) {
	h, _, _ := metricsFixture(t, metricsSample)
	rec := metricsReq(h, sshmachines.HostMachineID, "bob", models.RoleOperator)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("non-admin host card: code = %d, want 404", rec.Code)
	}
}
