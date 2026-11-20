package remotebrowse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"webkvm/internal/sysutil"
)

func TestDirsOnly(t *testing.T) {
	dir := t.TempDir()

	if err := os.Mkdir(filepath.Join(dir, "real_dir1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "real_dir2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "regular_file.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink to external directory
	targetDir := t.TempDir()
	if err := os.Symlink(targetDir, filepath.Join(dir, "symlink_dir")); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	got := dirsOnly(entries)
	want := []Entry{
		{Name: "real_dir1"},
		{Name: "real_dir2"},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dirsOnly failed:\ngot  %+v\nwant %+v", got, want)
	}
}

func TestResolveSubpathSafely(t *testing.T) {
	mountDir := t.TempDir()
	subDir := filepath.Join(mountDir, "subfolder")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// External target
	outsideDir := t.TempDir()
	symlinkEscape := filepath.Join(mountDir, "escape_link")
	if err := os.Symlink(outsideDir, symlinkEscape); err != nil {
		t.Fatal(err)
	}

	// 1. Valid subpath
	resolved, err := safeNFSListDir(mountDir, "subfolder")
	if err != nil {
		t.Fatalf("expected subfolder to be valid, got err: %v", err)
	}
	if resolved != subDir {
		t.Fatalf("got %q, want %q", resolved, subDir)
	}

	// 2. Traversal attempt via ..
	resolved, err = safeNFSListDir(mountDir, "../../")
	if err != nil {
		t.Fatalf("expected root of mountDir for clean root, got err: %v", err)
	}
	if resolved != mountDir {
		t.Fatalf("got %q, want %q", resolved, mountDir)
	}

	// 3. Symlink escape attempt
	_, err = safeNFSListDir(mountDir, "escape_link")
	if err == nil {
		t.Fatalf("expected error for symlink escaping mountDir, but got nil")
	}
}

// TestBrowseNFSRunsMountThroughTheRunner pins the seam: both the mount
// and the umount go through the injected CommandRunner (no raw exec left
// in the package), and a failing mount surfaces as an error.
func TestBrowseNFSRunsMountThroughTheRunner(t *testing.T) {
	t.Cleanup(func() { SetRunner(nil) })
	runDir = t.TempDir()
	t.Cleanup(func() { runDir = "/run/webkvm" })

	var mountArgs []string
	var umountCalls [][]string
	SetRunner(&sysutil.MockCommandRunner{
		Handler: func(_ context.Context, name string, args ...string) ([]byte, error) {
			switch name {
			case "mount":
				mountArgs = args
				return nil, nil
			case "umount":
				umountCalls = append(umountCalls, args)
				return nil, nil
			}
			return nil, fmt.Errorf("unexpected command %q", name)
		},
	})

	// The mock mount is a no-op, so the (real, empty) mountpoint lists
	// as an empty export: zero entries, no error.
	entries, err := Browse(context.Background(), Request{
		Format:    "nfs",
		Host:      "10.0.0.5",
		SourceDir: "/srv/export",
	})
	if err != nil {
		t.Fatalf("browse: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %+v, want none from the unmounted mountpoint", entries)
	}
	// The trailing arg is the throwaway mountpoint; everything before it
	// is fixed and must match exactly.
	if len(mountArgs) < 2 || mountArgs[len(mountArgs)-1] == "" {
		t.Fatalf("mount args = %v, want a non-empty mountpoint last", mountArgs)
	}
	wantPrefix := []string{"-t", "nfs", "-o", "ro,soft,timeo=50,retrans=1", "10.0.0.5:/srv/export"}
	if !reflect.DeepEqual(mountArgs[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("mount args = %v, want prefix %v", mountArgs, wantPrefix)
	}
	// The explicit umount <mountpoint> and the deferred lazy-unmount
	// safety net (umount -l <mountpoint>) must both have gone through the
	// runner — that is the whole point of the seam.
	sawPlain, sawLazy := false, false
	for _, call := range umountCalls {
		switch {
		case len(call) == 1:
			sawPlain = true
		case len(call) == 2 && call[0] == "-l":
			sawLazy = true
		}
	}
	if !sawPlain || !sawLazy {
		t.Fatalf("umount calls = %v, want both a plain umount and the -l safety net", umountCalls)
	}
}

func TestBrowseNFSMountFailureIsAnError(t *testing.T) {
	t.Cleanup(func() { SetRunner(nil) })
	runDir = t.TempDir()
	t.Cleanup(func() { runDir = "/run/webkvm" })
	SetRunner(&sysutil.MockCommandRunner{
		Handler: func(context.Context, string, ...string) ([]byte, error) {
			return []byte("mount.nfs: access denied by server"), errors.New("exit status 32")
		},
	})
	if _, err := Browse(context.Background(), Request{
		Format:    "nfs",
		Host:      "10.0.0.5",
		SourceDir: "/srv/export",
	}); err == nil {
		t.Fatal("browse succeeded against a failed mount")
	}
}
