package api

import (
	"sync"
	"testing"

	"webkvm/internal/models"
)

// Job frames are throttled so a chatty progress loop cannot flood the SSE
// stream, but a terminal status must always go out: it is the frame that
// closes the task row. Finishing also clears the throttle entry, or a later
// retry of the same id would inherit the previous job's timestamp.
func TestPublishJobThrottlesProgressAndAlwaysSendsTerminal(t *testing.T) {
	var mu sync.Mutex
	var got []models.DownloadJob

	SetJobEventSink(func(j models.DownloadJob) {
		mu.Lock()
		got = append(got, j)
		mu.Unlock()
	})
	t.Cleanup(func() {
		SetJobEventSink(nil)
		lastJobPublish.Delete("job_throttle")
	})

	const id = "job_throttle"
	publishJob(models.DownloadJob{ID: id, Status: "running"}) // sent
	publishJob(models.DownloadJob{ID: id, Status: "running"}) // throttled
	publishJob(models.DownloadJob{ID: id, Status: "done"})    // sent (terminal)
	publishJob(models.DownloadJob{ID: id, Status: "running"}) // sent (entry cleared)

	mu.Lock()
	n := len(got)
	mu.Unlock()
	if n != 3 {
		t.Fatalf("want 3 published frames (progress, terminal, post-terminal), got %d: %+v", n, got)
	}
	if got[1].Status != "done" {
		t.Fatalf("the second frame must be the terminal one, got %q", got[1].Status)
	}
}

// A nil sink (unit tests, or a build without the hub) must be a no-op rather
// than a nil-pointer panic from a background job.
func TestPublishJobWithoutSinkIsNoop(t *testing.T) {
	SetJobEventSink(nil)
	publishJob(models.DownloadJob{ID: "job_nosink", Status: "done"})
}
