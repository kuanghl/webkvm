package main

import (
	"fmt"
	"os"

	"webkvm/internal/config"
	"webkvm/internal/libvirt"
)

// handleEarlyFlags runs the CLI-only entry points before any config, libvirt or
// listener setup, and reports whether the process is done.
//
// It lives outside main() because these are commands, not wiring: `webkvm
// version` is what the updater calls to learn what it is upgrading from, and
// `webkvm --fix-perms` is a one-shot repair tool. Both must exit before a
// second server instance tries to bind a port the running one already holds.
func handleEarlyFlags() bool {
	// version / --version: print the build-time -ldflags version (the binary is
	// distributed pre-built, not compiled by the installer — see install.sh) and
	// exit immediately. update.sh relies on this to report what it's upgrading
	// from/to; without it, "webkvm version" would fall through to a full second
	// server instance that just fails to bind the port already held by the
	// running one.
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version" || os.Args[1] == "-v") {
		version, buildTime := Version, BuildTime
		if version == "dev" {
			if v := os.Getenv("WEBKVM_VERSION"); v != "" {
				version = v
			}
		}
		if buildTime == "unknown" {
			if v := os.Getenv("WEBKVM_BUILD_TIME"); v != "" {
				buildTime = v
			}
		}
		fmt.Printf("webkvm %s (built %s)\n", version, buildTime)
		return true
	}

	// --fix-perms: one-shot CLI helper that chmod 0644 every disk file in every
	// active storage pool so a non-root backend can read them. Requires root
	// (the binary is invoked via sudo). Exits 0 on success, 1 if any file
	// couldn't be changed.
	if len(os.Args) > 1 && os.Args[1] == "--fix-perms" {
		if os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "webkvm --fix-perms must be run as root (try: sudo webkvm --fix-perms)")
			os.Exit(1)
		}
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintln(os.Stderr, "config:", err)
			os.Exit(1)
		}
		lv := libvirt.NewConnector("qemu:///system", cfg)
		if err := lv.Open(); err != nil {
			fmt.Fprintln(os.Stderr, "connect to libvirt:", err)
			os.Exit(1)
		}
		defer lv.Close()
		if err := lv.FixDiskPermissions(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return true
	}

	return false
}
