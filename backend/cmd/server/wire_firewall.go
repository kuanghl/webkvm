package main

import (
	"log/slog"
	"time"

	"webkvm/internal/config"
	"webkvm/internal/configstore"
	"webkvm/internal/firewall"
	"webkvm/internal/libvirt"
	"webkvm/internal/netstore"
)

// firewallStack is the nftables side of the app: the per-VM rules, the host
// ruleset with its Safe-Apply window, and the bridge-kind records the NAT
// rendering depends on.
type firewallStack struct {
	store     *firewall.Store
	manager   *firewall.Manager
	hostStore *firewall.HostStore
	netStore  *netstore.Store
}

type firewallDeps struct {
	cfg      *config.Config
	settings *configstore.Store
	logger   *slog.Logger
	lv       *libvirt.Connector
	// jailBans is installed later (the jail is created after the firewall);
	// main() wires it once both exist.
}

// wireFirewall loads the persisted rules, wires the libvirt network hooks and
// applies the ruleset once so it survives a restart. Failures are logged, never
// fatal: the backend still serves and the operator sees the error in the UI.
func wireFirewall(d firewallDeps) *firewallStack {
	cfg := d.cfg
	settingsStore := d.settings
	logger := d.logger
	lv := d.lv

	// Firewall subsystem: per-VM rules + port forwards via nftables.
	// Rules are rebuilt and applied at startup so they survive service
	// restarts. Failures are logged but never fatal — the backend still
	// serves; the operator sees the error via the UI.
	fwStore := firewall.NewStore(cfg.DataDir)
	if ferr := fwStore.Load(); ferr != nil {
		logger.Warn("firewall_load_failed", "err", ferr)
	}
	var ipResolver firewall.IPResolver
	if lv != nil {
		ipResolver = lv.GetDomainIP
	}
	fwMgr := firewall.NewManager(fwStore, ipResolver, cfg.Port, logger)
	// The reverse proxy lives in server.trusted_cidrs; merge it into the
	// management networks so 22/8080 stay reachable through NPM.
	fwMgr.SetManagementCIDRs(settingsStore.GetList("server.trusted_cidrs"))
	// SSH and the web UI stay open to every source unless the operator
	// names the allowed networks in firewall.management_cidrs. It used to
	// be derived from the host's own interfaces, which silently restricted
	// both ports to the machine's L2 segment.
	fwMgr.SetManagementRestriction(settingsStore.GetList("firewall.management_cidrs"))
	// V13-C-01: host firewall store + Safe Apply. The confirmed host
	// ruleset is loaded and applied at startup so it survives restarts
	// and never drifts.
	fwHostStore := firewall.NewHostStore(cfg.DataDir)
	if ferr := fwHostStore.Load(); ferr != nil {
		logger.Warn("firewall_host_load_failed", "err", ferr)
	}
	fwMgr.SetHostStore(fwHostStore)
	// Safe-Apply window follows the firewall.confirm_window_secs
	// setting live (clamped server-side even though the schema
	// validates the range too).
	fwMgr.SetConfirmWindowProvider(func() time.Duration {
		secs := settingsStore.GetInt("firewall.confirm_window_secs")
		if secs < 10 || secs > 300 {
			secs = 30
		}
		return time.Duration(secs) * time.Second
	})

	// Networking (nat/isolated/direct): persisted record of which kind
	// each WebKVM-created bridge is, and the wiring so a "nat" bridge's
	// masquerade rule is rendered by the firewall package from that
	// store (kernel state alone can't tell "isolated" apart from "nat
	// with the rule removed by hand").
	netStore, nerr := netstore.Open(cfg.DataDir)
	if nerr != nil {
		logger.Warn("netstore_load_failed", "err", nerr)
		netStore = nil
	}
	libvirt.SetNetStore(netStore)
	libvirt.SetNATChecker(firewall.HasNATRuleForBridge)
	libvirt.SetFirewallReapply(func() error {
		_, err := fwMgr.Apply()
		return err
	})
	if netStore != nil {
		fwMgr.SetNATProvider(func() []firewall.NATBridge {
			var out []firewall.NATBridge
			for _, rec := range netStore.All() {
				if rec.Kind == "nat" && rec.CIDR != "" {
					out = append(out, firewall.NATBridge{Name: rec.Name, CIDR: rec.CIDR})
				}
			}
			return out
		})
	}

	if _, ferr := fwMgr.Apply(); ferr != nil {
		logger.Warn("firewall_apply_failed", "err", ferr)
	} else {
		logger.Info("firewall_ready")
	}

	return &firewallStack{store: fwStore, manager: fwMgr, hostStore: fwHostStore, netStore: netStore}
}
