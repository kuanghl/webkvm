package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"webkvm/internal/backupstore"
	"webkvm/internal/compute"
	"webkvm/internal/config"
	"webkvm/internal/configstore"
	"webkvm/internal/libvirtbackup"
	"webkvm/internal/models"
)

// backupStack is the multi-target backup system: the store and the runner.
type backupStack struct {
	store  *backupstore.Store
	runner *backupstore.Runner
}

type backupDeps struct {
	cfg      *config.Config
	settings *configstore.Store
	eventCtx context.Context
	logger   *slog.Logger
	// compute is read through a getter: the combined (KVM + Incus) backend is
	// assigned AFTER this runs, and the runner's closures must see that final
	// value, not a snapshot of it.
	compute func() compute.Backend
}

// wireBackup loads the backup targets and starts the runner and the retention
// janitor. A store that cannot be opened is fatal: running without one would
// silently skip every scheduled backup.
func wireBackup(d backupDeps) *backupStack {
	cfg := d.cfg
	settingsStore := d.settings
	eventCtx := d.eventCtx
	logger := d.logger

	//
	// The compute backend is read through d.compute() so these closures see
	// the FINAL combined (KVM + LXD) backend, which is assigned after this
	// stage runs: containers are backed up via their native export stream.
	backupStore, err := backupstore.New(cfg.DataDir)
	if err != nil {
		logger.Error("backupstore_init_failed", "err", err)
		os.Exit(1)
	}
	backupRunner := backupstore.NewRunnerWithIncremental(
		backupStore,
		cfg.DataDir,
		func() backupstore.BackupConfig {
			return backupstore.BackupConfig{
				MaxFileSizeMB: settingsStore.GetInt("backup.max_file_size_mb"),
				VerifyOnWrite: settingsStore.GetBool("backup.verify_on_write"),
			}
		},
		// VMSource lets the runner honour per-target VMFilter
		// (all / include / exclude) and per-target VMIDs at
		// backup time. A failure here aborts the run rather
		// than silently writing an empty archive. The combined
		// backend merges KVM VMs and LXD containers (v1.4).
		func() ([]models.VM, error) {
			be := d.compute()
			if inventory, ok := any(be).(interface{ ListBackupDomains() ([]models.VM, error) }); ok {
				return inventory.ListBackupDomains()
			}
			return be.ListDomains()
		},
		// VMXMLSource returns the libvirt <domain> XML for
		// each in-scope VM, used to populate domain.xml in
		// the per-VM archive. Without this the per-VM tars
		// would be missing the XML and a restore would be
		// incomplete. main.go is the only production caller;
		// tests can pass nil.
		func(id string) (string, error) { return d.compute().GetDomainXML(id) },
		// VMSnapshotSource returns snapshot metadata and
		// overlay volumes for each in-scope VM, used to
		// populate the snapshots/ entries in the per-VM
		// archive. Optional; nil skips snapshot data.
		func(id string) ([]backupstore.SnapshotBackup, error) {
			return d.compute().ExportSnapshots(id)
		},
		// VMExportSource streams the native LXD export for
		// containers straight into the per-VM archive
		// (io.Copy from /1.0/instances/<name>/export — no
		// double buffering). KVM VMs never take this path.
		func(ctx context.Context, vm models.VM, w io.Writer) (int64, error) {
			if vm.Hypervisor != "incus" {
				return 0, fmt.Errorf("instance %q is not an LXD container", vm.ID)
			}
			res, xerr := d.compute().ExportDomain(ctx, vm.ID, compute.ExportBackupOptions{Compress: "gzip"}, w)
			return res.TotalBytes, xerr
		},
		// VMBeginBackup starts a push-mode libvirt backup
		// (incremental). Wired to libvirtbackup.BeginBackup.
		libvirtbackup.BeginBackup,
		// VMListCheckpoints returns checkpoint names for a domain.
		libvirtbackup.ListCheckpoints,
		// VMDeleteCheckpoint removes a checkpoint and its bitmap.
		libvirtbackup.DeleteCheckpoint,
		logger,
	)
	go backupRunner.Start(eventCtx)
	logger.Info("backupstore_loaded", "targets", len(backupStore.ListTargets()), "schedules", len(backupStore.ListSchedules()))
	// V13-BCK-03: retention janitor — a dedicated 6h goroutine, decoupled
	// from the cron ticker that fires backup jobs. A failing target is
	// logged and skipped; it never aborts the cycle.
	backupstore.StartRetentionJanitor(eventCtx, 6*time.Hour, backupStore, logger)
	logger.Info("retention_janitor_started", "interval", "6h")

	return &backupStack{store: backupStore, runner: backupRunner}
}
