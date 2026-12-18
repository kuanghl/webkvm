package main

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"webkvm/internal/compute"
	"webkvm/internal/config"
	"webkvm/internal/configstore"
	"webkvm/internal/firewall"
	"webkvm/internal/ha"
	"webkvm/internal/hostsched"
	"webkvm/internal/libvirt"
	"webkvm/internal/models"
	"webkvm/internal/netguard"
	"webkvm/internal/nodes"
	"webkvm/internal/notify"
	"webkvm/internal/vmsched"
)

// schedulerStack is every periodic actor the app owns: VM power/snapshot
// schedules, host update schedules and the SSH/login jail.
type schedulerStack struct {
	vmSchedStore   *vmsched.Store
	vmScheduler    *vmsched.Scheduler
	hostSchedStore *hostsched.Store
	hostScheduler  *hostsched.Scheduler
	jail           *netguard.Jail
}

type schedulerDeps struct {
	cfg      *config.Config
	settings *configstore.Store
	logger   *slog.Logger
	eventCtx context.Context
	nodes    *nodes.Registry
	pool     *libvirt.Pool
	// compute is a getter for the same reason as in wireBackup: the combined
	// backend is assigned by an earlier stage but read lazily here.
	compute  func() compute.Backend
	notifier *notify.Notifier
	fw       *firewall.Manager
}

// wireSchedulers starts the cron schedulers and the jail, and installs the jail
// ban provider on the firewall so a ruleset rebuild keeps them enforced.
func wireSchedulers(d schedulerDeps) *schedulerStack {
	cfg := d.cfg
	settingsStore := d.settings
	logger := d.logger
	eventCtx := d.eventCtx
	nodesReg := d.nodes
	libvirtPool := d.pool
	notifier := d.notifier
	fwMgr := d.fw

	// VM power scheduler: automatic start/stop via cron and automatic
	// snapshot retention. Operates through d.compute() so both KVM VMs
	// and Incus containers benefit identically.
	vmSchedStore := vmsched.NewStore(cfg.DataDir)
	if serr := vmSchedStore.Load(); serr != nil {
		logger.Warn("vmsched_load_failed", "err", serr)
	}
	// Node-scoped schedules: the local node's VMs run on the local
	// compute backend; a remote node's schedule resolves through the
	// libvirt pool (see schedCompute). Legacy bare keys are re-keyed to
	// the local node.
	var localNodeID string
	for _, n := range nodesReg.List() {
		if n.IsLocal() {
			localNodeID = n.ID
		}
	}
	vmSchedStore.MigrateLegacy(localNodeID)
	schedCompute := func(nodeID string) (compute.Backend, error) {
		if nodeID == localNodeID || nodeID == "" {
			if d.compute() == nil {
				return nil, fmt.Errorf("compute backend not connected")
			}
			return d.compute(), nil
		}
		node, ok := nodesReg.Get(nodeID)
		if !ok || !node.Enabled {
			return nil, fmt.Errorf("scheduled node %q is not registered or disabled", nodeID)
		}
		if node.Driver() != nodes.BackendLibvirt {
			return nil, fmt.Errorf("scheduled actions are only supported for libvirt nodes, not %q", nodeID)
		}
		conn, err := libvirtPool.Connector(context.Background(), node)
		if err != nil {
			return nil, err
		}
		return compute.NewKVMBackend(conn), nil
	}
	vmScheduler := vmsched.NewScheduler(vmSchedStore, func(nodeID, vmID, action string) error {
		be, err := schedCompute(nodeID)
		if err != nil {
			return err
		}
		switch action {
		case "start":
			return be.StartDomain(vmID)
		case "stop":
			return be.ShutdownDomain(vmID)
		}
		return fmt.Errorf("unknown action %q", action)
	}, func(nodeID, vmID string, maxKeep int) error {
		be, err := schedCompute(nodeID)
		if err != nil {
			return err
		}
		snapName := "auto-" + time.Now().Format("20060102-150405")
		_, err = be.CreateSnapshot(vmID, models.CreateSnapshotRequest{
			Name:        snapName,
			Description: "Automated snapshot by scheduler",
		})
		if err != nil {
			return err
		}
		if maxKeep > 0 {
			snaps, err := be.ListSnapshots(vmID)
			if err == nil {
				var autoSnaps []models.Snapshot
				for _, s := range snaps {
					if strings.HasPrefix(s.Name, "auto-") {
						autoSnaps = append(autoSnaps, s)
					}
				}
				sort.Slice(autoSnaps, func(i, j int) bool {
					return autoSnaps[i].CreationTime < autoSnaps[j].CreationTime
				})
				if len(autoSnaps) > maxKeep {
					toDelete := len(autoSnaps) - maxKeep
					for i := 0; i < toDelete; i++ {
						targetID := autoSnaps[i].ID
						if targetID == "" {
							targetID = autoSnaps[i].Name
						}
						_, _ = be.DeleteSnapshot(vmID, targetID)
					}
				}
			}
		}
		return nil
	}, logger)
	vmScheduler.Start()
	logger.Info("vmsched_ready")

	// Host package-update scheduler: automatic upgrades via cron. The run
	// callback is wired in NewRouter once the Handler exists.
	hostSchedStore := hostsched.NewStore(cfg.DataDir)
	if herr := hostSchedStore.Load(); herr != nil {
		logger.Warn("hostsched_load_failed", "err", herr)
	}
	hostScheduler := hostsched.NewScheduler(hostSchedStore, nil, logger)
	hostScheduler.Start()
	logger.Info("hostsched_ready")

	jail, err := netguard.New(cfg.DataDir, logger)
	if err != nil {
		logger.Warn("jail_init_failed", "err", err)
	}
	// The ban list came from the shared volume; the nft set is node-local,
	// so this node must rebuild it after a failover.
	if err == nil && jail != nil {
		// Every firewall Apply recreates `ip webkvm`, so the renderer must
		// re-emit the live bans or the jail_blacklist set would come back
		// empty while the jail still lists those IPs as banned.
		fwMgr.SetJailBans(jail.ActiveBans)
		fwMgr.SetJailWebBans(jail.ActiveWebBans)
		if err := ha.ProtectClusterJail(eventCtx, "/etc/corosync/corosync.conf", jail); err != nil {
			logger.Warn("jail_cluster_sync_failed", "err", err)
		}
		if n := jail.ReapplyBans(); n > 0 {
			logger.Info("jail_bans_restored", "count", n)
		}
		go ha.WatchClusterJail(eventCtx, "/etc/corosync/corosync.conf", jail, func(err error) {
			logger.Warn("jail_cluster_sync_failed", "err", err)
		})
	}
	// The nftables table belongs to the firewall: route ban add/remove through
	// it instead of having netguard fork nft against a table it does not own.
	if jail != nil && fwMgr != nil {
		jail.SetBanSink(fwMgr)
	}
	if notifier != nil {
		jail.SetAlertFunc(func(level, subject, msg string) {
			notifier.Record(level, subject, msg)
		})
	}
	// Background feed of the HA fencing evidence ledger (only probes while
	// modules.cluster_ha is on).
	(&ha.FencingCollector{DataDir: cfg.DataDir, Logger: logger,
		Enabled: func() bool { return settingsStore.GetBool("modules.cluster_ha") }}).Start(eventCtx)

	go jail.Janitor(eventCtx)
	go jail.StartSSHWatcher(eventCtx)

	return &schedulerStack{
		vmSchedStore:   vmSchedStore,
		vmScheduler:    vmScheduler,
		hostSchedStore: hostSchedStore,
		hostScheduler:  hostScheduler,
		jail:           jail,
	}
}
