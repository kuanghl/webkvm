package backupstore

import (
	"context"
	"testing"

	"webkvm/internal/sysutil"
)

// mountUnitName used to fork systemd-escape directly, so the name derivation
// (the key the mount unit is created under) could not be tested without the
// systemd binary.
func TestMountUnitNameUsesRunner(t *testing.T) {
	old := hostRunner
	t.Cleanup(func() { SetRunner(old) })

	var argv []string
	SetRunner(&sysutil.MockCommandRunner{
		OutputHandler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			argv = append([]string{name}, args...)
			return []byte("mnt-nas\\x2dbackup.mount\n"), nil
		},
	})

	name, err := mountUnitName("/mnt/nas-backup")
	if err != nil {
		t.Fatalf("mountUnitName: %v", err)
	}
	if name != "mnt-nas\\x2dbackup.mount" {
		t.Fatalf("name = %q", name)
	}
	if len(argv) == 0 || argv[0] != "systemd-escape" {
		t.Fatalf("unexpected argv: %v", argv)
	}
}
