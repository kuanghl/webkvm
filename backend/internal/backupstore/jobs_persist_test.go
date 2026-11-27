package backupstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// diskJob reads the persisted copy so the test asserts what a restart would
// see, not the in-memory map.
func diskJob(t *testing.T, s *Store, id string) (Job, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dataDir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fileJobs
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	for _, j := range f.Jobs {
		if j.ID == id {
			return *j, true
		}
	}
	return Job{}, false
}

// Progress used to rewrite jobs.json on every percent of every VM. It is now
// coalesced, but a terminal state must hit the disk immediately: that is what
// keeps a restart from resurrecting a finished job as "running".
func TestUpdateJobCoalescesProgressButFlushesTerminal(t *testing.T) {
	old := jobsSaveInterval
	jobsSaveInterval = time.Hour // nothing flushes unless it is terminal
	t.Cleanup(func() { jobsSaveInterval = old })

	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	job, err := s.RecordJob(Job{TargetID: "t1", Status: "running", Progress: 0})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := diskJob(t, s, job.ID); !ok || got.Progress != 0 {
		t.Fatalf("creation must persist: %+v", got)
	}

	job.Progress = 10
	if err := s.UpdateJob(job); err != nil {
		t.Fatal(err)
	}
	if got, _ := diskJob(t, s, job.ID); got.Progress != 0 {
		t.Fatalf("progress inside the window must not rewrite the file, got %d", got.Progress)
	}
	if mem, ok := s.GetJob(job.ID); !ok || mem.Progress != 10 {
		t.Fatalf("in-memory progress must still advance: %+v", mem)
	}

	job.Progress = 100
	job.Status = "success"
	if err := s.UpdateJob(job); err != nil {
		t.Fatal(err)
	}
	if got, _ := diskJob(t, s, job.ID); got.Status != "success" || got.Progress != 100 {
		t.Fatalf("terminal state must be flushed immediately, got %+v", got)
	}
}

// After the interval elapses, the next progress tick persists again (so a long
// job never loses more than one interval of progress).
func TestUpdateJobFlushesAfterInterval(t *testing.T) {
	old := jobsSaveInterval
	jobsSaveInterval = 20 * time.Millisecond
	t.Cleanup(func() { jobsSaveInterval = old })

	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.RecordJob(Job{TargetID: "t1", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * jobsSaveInterval)
	job.Progress = 42
	if err := s.UpdateJob(job); err != nil {
		t.Fatal(err)
	}
	if got, _ := diskJob(t, s, job.ID); got.Progress != 42 {
		t.Fatalf("progress after the window must persist, got %d", got.Progress)
	}
}
