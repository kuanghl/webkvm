package backupstore

import (
	"testing"
	"time"
)

// The runner reports progress once per percent per VM. Streaming every one of
// those frames re-rendered the task drawer dozens of times per backup, so the
// observer is throttled — except for terminal states, which must always arrive
// (they are what closes the row).
func TestJobObserverIsThrottledButTerminalAlwaysPasses(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	old := jobNotifyInterval
	jobNotifyInterval = 10 * time.Millisecond
	t.Cleanup(func() { jobNotifyInterval = old })

	var frames []Job
	s.SetJobObserver(func(j Job) { frames = append(frames, j) })

	job, err := s.RecordJob(Job{TargetID: "t1", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 {
		t.Fatalf("creation should notify once, got %d", len(frames))
	}

	// Creation stamps the throttle, so a burst of progress updates right after
	// it is coalesced (at most one frame per interval) ...
	job.Progress = 10
	_ = s.UpdateJob(job)
	job.Progress = 20
	_ = s.UpdateJob(job)
	job.Progress = 30
	_ = s.UpdateJob(job)
	if len(frames) != 1 {
		t.Fatalf("frames during the window = %d, want 1 (creation only)", len(frames))
	}
	// ... and the next one after the interval passes.
	time.Sleep(2 * jobNotifyInterval)
	job.Progress = 40
	_ = s.UpdateJob(job)
	if len(frames) != 2 {
		t.Fatalf("frames after the window = %d, want 2", len(frames))
	}

	job.Progress = 100
	job.Status = "success"
	_ = s.UpdateJob(job)
	if len(frames) != 3 || frames[len(frames)-1].Status != "success" {
		t.Fatalf("terminal frame missing: %+v", frames)
	}

}
