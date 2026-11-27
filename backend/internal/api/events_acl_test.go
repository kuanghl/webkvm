package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"webkvm/internal/compute"
	"webkvm/internal/events"
	"webkvm/internal/models"
	"webkvm/internal/sshmachines"
)

type eventsBackend struct {
	compute.Backend
	mu    sync.Mutex
	metas map[string]models.VMMeta
}

func (b *eventsBackend) ListDomains() ([]models.VM, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]models.VM, 0, len(b.metas))
	for id := range b.metas {
		out = append(out, models.VM{ID: id})
	}
	return out, nil
}

func (b *eventsBackend) GetVMMeta(id string) (models.VMMeta, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m, ok := b.metas[id]; ok {
		return m, nil
	}
	return models.VMMeta{}, nil
}

// A-3: El stream SSE /api/events no debe filtrar eventos de VMs de otros usuarios
// a operadores o viewers que no tienen acceso a esas maquinas.
func TestEventsSSE_FiltraEventosDeOtrasVMs(t *testing.T) {
	hub := events.NewHub()
	defer hub.Close()

	be := &eventsBackend{
		metas: map[string]models.VMMeta{
			"vm-alice": {OwnerID: "alice"},
			"vm-bob":   {OwnerID: "bob"},
		},
	}
	h := &Handler{
		hub:     hub,
		compute: be,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
	req.Header.Set("X-User", "alice")
	req.Header.Set("X-Role", models.RoleOperator)

	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		h.EventsSSE(rec, req)
		close(done)
	}()

	// Esperar que conecte y se registre en el hub
	time.Sleep(50 * time.Millisecond)

	// Emitir un evento de la VM de Bob (ajena) y luego de Alice (propia)
	hub.Broadcast(events.Event{
		Type:  "vm.state",
		VmID:  "vm-bob",
		Name:  "vm-bob-privada",
		State: "running",
	})
	hub.Broadcast(events.Event{
		Type:  "vm.state",
		VmID:  "vm-alice",
		Name:  "vm-alice-propia",
		State: "running",
	})

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	output := rec.Body.String()
	if strings.Contains(output, "vm-bob") {
		t.Fatalf("fuga de eventos en SSE: alice recibio el evento de la VM de bob:\n%s", output)
	}
	if !strings.Contains(output, "vm-alice") {
		t.Fatalf("alice deberia haber recibido el evento de su propia VM:\n%s", output)
	}
}

// Control: El administrador si debe recibir eventos de todas las VMs de la flota.
func TestEventsSSE_AdminRecibeTodasLasVMs(t *testing.T) {
	hub := events.NewHub()
	defer hub.Close()

	be := &eventsBackend{
		metas: map[string]models.VMMeta{
			"vm-alice": {OwnerID: "alice"},
			"vm-bob":   {OwnerID: "bob"},
		},
	}
	h := &Handler{
		hub:     hub,
		compute: be,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
	req.Header.Set("X-User", "root")
	req.Header.Set("X-Role", models.RoleAdmin)

	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		h.EventsSSE(rec, req)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)

	hub.Broadcast(events.Event{
		Type:  "vm.state",
		VmID:  "vm-bob",
		Name:  "vm-bob-privada",
		State: "running",
	})
	hub.Broadcast(events.Event{
		Type:  "vm.state",
		VmID:  "vm-alice",
		Name:  "vm-alice-propia",
		State: "running",
	})

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	output := rec.Body.String()
	if !strings.Contains(output, "vm-bob") || !strings.Contains(output, "vm-alice") {
		t.Fatalf("el admin debe recibir eventos de ambas VMs; got:\n%s", output)
	}
}

// Bug 8: vm.removed arrives after the domain and its metadata are gone,
// so the owner lookup fails. The owner must still receive the removal of
// a VM they could see, while other users' removals stay hidden.
func TestEventsSSE_VMRemovedLlegaAlPropietario(t *testing.T) {
	hub := events.NewHub()
	defer hub.Close()

	be := &eventsBackend{
		metas: map[string]models.VMMeta{
			"vm-alice": {OwnerID: "alice"},
			"vm-bob":   {OwnerID: "bob"},
		},
	}
	h := &Handler{hub: hub, compute: be}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
	req.Header.Set("X-User", "alice")
	req.Header.Set("X-Role", models.RoleOperator)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.EventsSSE(rec, req)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)

	// Both domains are deleted: metadata disappears before the event.
	be.mu.Lock()
	be.metas = map[string]models.VMMeta{}
	be.mu.Unlock()
	hub.Broadcast(events.Event{Type: "vm.removed", VmID: "vm-bob"})
	hub.Broadcast(events.Event{Type: "vm.removed", VmID: "vm-alice"})

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	output := rec.Body.String()
	if strings.Contains(output, "vm-bob") {
		t.Fatalf("alice recibio la baja de la VM de bob:\n%s", output)
	}
	if !strings.Contains(output, `"vm-alice"`) || !strings.Contains(output, "vm.removed") {
		t.Fatalf("alice deberia recibir vm.removed de su VM:\n%s", output)
	}
}

// A VM the caller could see at connect time and then lost access to
// (ownership moved) must be forgotten: its later vm.removed must not be
// delivered on the strength of the stale `seen` entry.
func TestEventsSSE_AccesoRevocadoOlvidaVM(t *testing.T) {
	hub := events.NewHub()
	defer hub.Close()

	be := &eventsBackend{
		metas: map[string]models.VMMeta{
			"vm-alice": {OwnerID: "alice"},
		},
	}
	h := &Handler{hub: hub, compute: be}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
	req.Header.Set("X-User", "alice")
	req.Header.Set("X-Role", models.RoleOperator)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.EventsSSE(rec, req)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)

	// Ownership moves to bob: the next state event is dropped for alice.
	be.mu.Lock()
	be.metas["vm-alice"] = models.VMMeta{OwnerID: "bob"}
	be.mu.Unlock()
	hub.Broadcast(events.Event{Type: "vm.state", VmID: "vm-alice", State: "running"})
	time.Sleep(50 * time.Millisecond)

	// Then the VM is deleted.
	be.mu.Lock()
	be.metas = map[string]models.VMMeta{}
	be.mu.Unlock()
	hub.Broadcast(events.Event{Type: "vm.removed", VmID: "vm-alice"})

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	if out := rec.Body.String(); strings.Contains(out, "vm-alice") {
		t.Fatalf("alice perdió el acceso y aun así recibió eventos de vm-alice:\n%s", out)
	}
}

// A transfer.progress frame for the built-in host card must not reach a
// non-admin: the REST plane drops those job rows (machine_transfers.go),
// and the SSE stream is the other half of the same contract — the frame
// carries host-disk paths, not a foreign VM's state.
func TestEventsSSE_HostCardJobsHiddenFromNonAdmins(t *testing.T) {
	hub := events.NewHub()
	defer hub.Close()
	h := &Handler{hub: hub}

	receive := func(role string) string {
		ctx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
		req.Header.Set("X-User", "carol")
		req.Header.Set("X-Role", role)

		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			h.EventsSSE(rec, req)
			close(done)
		}()

		time.Sleep(50 * time.Millisecond)
		// Both halves of the contract: a job running ON the host card and
		// a copy aimed AT it.
		hub.Broadcast(events.Event{
			Type: "transfer.progress",
			Data: map[string]any{
				"job_id":      "job-hostcard-1",
				"machine_id":  sshmachines.HostMachineID,
				"machine":     "webkvm host",
				"kind":        "download",
				"remote_path": "/etc/shadow",
				"status":      "running",
			},
		})
		hub.Broadcast(events.Event{
			Type: "transfer.progress",
			Data: map[string]any{
				"job_id":         "job-tohost-1",
				"machine_id":     "machine-9",
				"dst_machine_id": sshmachines.HostMachineID,
				"dst_machine":    "webkvm host",
				"kind":           "copy",
				"status":         "running",
			},
		})
		time.Sleep(50 * time.Millisecond)

		cancel()
		<-done
		return rec.Body.String()
	}

	for _, role := range []string{models.RoleViewer, models.RoleOperator} {
		if out := receive(role); strings.Contains(out, "job-hostcard-1") || strings.Contains(out, "job-tohost-1") {
			t.Fatalf("host-card job frame leaked to a %s:\n%s", role, out)
		}
	}
	if out := receive(models.RoleAdmin); !strings.Contains(out, "job-hostcard-1") || !strings.Contains(out, "job-tohost-1") {
		t.Fatalf("admin must receive host-card job frames:\n%s", out)
	}
}

// Job frames now travel over the same stream as VM events. They carry no VmID,
// so the VM gate does not reach them: without an explicit rule every connected
// user would receive every other user's clone/deploy/download names.
func TestEventsSSE_JobsAreOwnerScoped(t *testing.T) {
	cases := []struct {
		name        string
		user        string
		role        string
		jobOwner    string
		kind        string
		wantVisible bool
	}{
		{"own job", "alice", models.RoleOperator, "alice", "job", true},
		{"other user's job", "alice", models.RoleOperator, "bob", "job", false},
		{"admin sees any job", "root", models.RoleAdmin, "bob", "job", true},
		{"backup job is admin-only", "alice", models.RoleOperator, "", "backup.job", false},
		{"admin sees backup jobs", "root", models.RoleAdmin, "", "backup.job", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := events.NewHub()
			defer hub.Close()
			h := &Handler{hub: hub}

			ctx, cancel := context.WithCancel(context.Background())
			req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
			req.Header.Set("X-User", tc.user)
			req.Header.Set("X-Role", tc.role)
			rec := httptest.NewRecorder()

			done := make(chan struct{})
			go func() {
				h.EventsSSE(rec, req)
				close(done)
			}()
			time.Sleep(50 * time.Millisecond)

			hub.Broadcast(events.Event{
				Type: tc.kind,
				Data: models.DownloadJob{ID: "job_1", Name: "clone-payload", Owner: tc.jobOwner},
			})
			time.Sleep(50 * time.Millisecond)
			cancel()
			<-done

			out := rec.Body.String()
			if got := strings.Contains(out, "clone-payload"); got != tc.wantVisible {
				t.Fatalf("visible=%v, want %v. stream:\n%s", got, tc.wantVisible, out)
			}
		})
	}
}
