package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"webkvm/internal/models"
)

// TestPruneExpiredJobs_OnlyTerminalOlderThanTTL: el sweeper solo purga
// jobs en estado terminal y con antigüedad > TTL. queued/running NUNCA se
// tocan, aunque lleven más tiempo que el TTL.
func TestPruneExpiredJobs_OnlyTerminalOlderThanTTL(t *testing.T) {
	r := newJobRegistry("")

	now := time.Now()
	old := now.Add(-25 * time.Hour).Unix() // más viejo que el TTL de 24h

	r.store(&models.DownloadJob{ID: "j-completed-old", Status: "completed"})
	r.store(&models.DownloadJob{ID: "j-error-old", Status: "error"})
	r.store(&models.DownloadJob{ID: "j-completed-fresh", Status: "completed"})
	r.store(&models.DownloadJob{ID: "j-queued-old", Status: "queued"})
	r.store(&models.DownloadJob{ID: "j-running-old", Status: "running"})

	// Envejecer a propósito (store les puso UpdatedAt=now).
	func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.jobs["j-completed-old"].UpdatedAt = old
		r.jobs["j-error-old"].UpdatedAt = old
		r.jobs["j-queued-old"].UpdatedAt = old
		r.jobs["j-running-old"].UpdatedAt = old
	}()

	n := r.prune(now, 24*time.Hour)
	if n != 2 {
		t.Fatalf("pruned = %d, want 2 (only old terminal jobs)", n)
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.jobs["j-completed-old"]; ok {
		t.Error("old completed job should have been purged")
	}
	if _, ok := r.jobs["j-error-old"]; ok {
		t.Error("old error job should have been purged")
	}
	for _, keep := range []string{"j-completed-fresh", "j-queued-old", "j-running-old"} {
		if _, ok := r.jobs[keep]; !ok {
			t.Errorf("%s should NOT be purged", keep)
		}
	}
}

// TestPruneExpiredJobs_NoUpdatedAt: un job sin UpdatedAt (0) nunca se
// purga — seguridad ante datos antiguos que no tienen marca de tiempo.
func TestPruneExpiredJobs_NoUpdatedAt(t *testing.T) {
	r := newJobRegistry("")

	r.store(&models.DownloadJob{ID: "j-no-ts", Status: "completed"})
	func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.jobs["j-no-ts"].UpdatedAt = 0
	}()

	if n := r.prune(time.Now(), 24*time.Hour); n != 0 {
		t.Fatalf("pruned = %d, want 0 (no-timestamp jobs are never purged)", n)
	}
}

// TestStartJobSweeper_ConcurrentAndStoppable: el sweeper corre en su
// propia goroutine, purga bajo contienda y se detiene al cancelar el
// contexto (thread-safety).
func TestStartJobSweeper_ConcurrentAndStoppable(t *testing.T) {
	r := newJobRegistry("")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var purged int
	var mu sync.Mutex
	logFn := func(msg string, args ...any) {
		mu.Lock()
		purged++
		mu.Unlock()
	}

	// Un job terminal y viejo que debe purgarse.
	r.store(&models.DownloadJob{ID: "sweep-old", Status: "error"})
	func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.jobs["sweep-old"].UpdatedAt = time.Now().Add(-25 * time.Hour).Unix()
	}()

	// Contienda: escrituras/lecturas concurrentes mientras el sweeper corre.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			r.store(&models.DownloadJob{ID: "live", Status: "running"})
			_, _ = r.get("live")
			r.update("live", float64(i), "running", "")
			select {
			case <-stop:
				return
			default:
			}
		}
	}()

	r.startSweeper(ctx, 5*time.Millisecond, time.Nanosecond, logFn)
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	gotPurged := purged
	mu.Unlock()
	if gotPurged == 0 {
		t.Error("sweeper did not run/purge before cancellation")
	}
	// El job "live" (running) debe seguir vivo pese a la contienda.
	if _, ok := r.get("live"); !ok {
		t.Error("running job was purged — sweeper must never touch non-terminal jobs")
	}
	if _, ok := r.get("sweep-old"); ok {
		t.Error("old terminal job not purged")
	}

	close(stop)
	cancel()
	wg.Wait()
	// Tras la cancelación, ya no debe purgar más (goroutine detenida).
	before := r.count()
	time.Sleep(50 * time.Millisecond)
	after := r.count()
	if before != after {
		t.Error("sweeper still running after context cancellation")
	}
}
