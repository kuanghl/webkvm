package netguard

import (
	"errors"
	"testing"
	"time"
)

type fakeSink struct {
	added   []string
	removed []string
	failAdd bool
}

func (f *fakeSink) AddJailBan(ip string, ttl time.Duration) error {
	if f.failAdd {
		return errors.New("nft unavailable")
	}
	f.added = append(f.added, ip)
	return nil
}

func (f *fakeSink) RemoveJailBan(ip string) error {
	f.removed = append(f.removed, ip)
	return nil
}

// The firewall owns the nftables table, so netguard must route kernel changes
// through it instead of forking nft against a table it does not own.
func TestJailRoutesBansThroughSink(t *testing.T) {
	j, err := New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	sink := &fakeSink{}
	j.SetBanSink(sink)

	// installBan is what the ban paths call; it must not touch the CLI writer.
	j.installBan("198.51.100.7", 5*time.Minute)
	if len(sink.added) != 1 || sink.added[0] != "198.51.100.7" {
		t.Fatalf("sink did not receive the ban: %v", sink.added)
	}
	if err := j.liftBan("198.51.100.7"); err != nil {
		t.Fatalf("liftBan: %v", err)
	}
	if len(sink.removed) != 1 || sink.removed[0] != "198.51.100.7" {
		t.Fatalf("sink did not receive the unban: %v", sink.removed)
	}
}
