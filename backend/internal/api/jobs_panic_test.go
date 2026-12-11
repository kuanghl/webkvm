package api

import (
	"testing"
	"time"
)

func TestSubmitJobPanicMarksError(t *testing.T) {
	reg := newJobRegistry(t.TempDir())
	job := reg.submitJob("test", "panic", func() (any, error) {
		panic("test panic")
	})
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		j, ok := reg.get(job.ID)
		status := ""
		if ok {
			status = j.Status
		}
		if status == "error" {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("job remains %q", status)
		case <-tick.C:
		}
	}
}
