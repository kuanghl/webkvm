package main

import (
	"context"
	"log/slog"
	"time"

	"webkvm/internal/compute"
	"webkvm/internal/compute/incus"
	"webkvm/internal/config"
	"webkvm/internal/configstore"
	"webkvm/internal/events"
	"webkvm/internal/libvirt"
	metrics2 "webkvm/internal/metrics"
	"webkvm/internal/models"
)

// computeStack is the instance backend seam plus the optional container
// metrics collector (only present when Incus is enabled and reachable).
type computeStack struct {
	backend      compute.Backend
	incusMetrics *incus.MetricsCollector
}

type computeDeps struct {
	cfg        *config.Config
	settings   *configstore.Store
	logger     *slog.Logger
	lv         *libvirt.Connector
	hub        *events.Hub
	eventCtx   context.Context
	metricHist *metrics2.TimeSeriesStore
	alerter    *metrics2.AlertEngine
}

// wireCompute builds the KVM backend, binds the hypervisor-agnostic predicates
// and, when configured, attaches the LXD backend and its metrics collector.
// A failed Incus connection degrades to KVM-only instead of failing the boot.
func wireCompute(d computeDeps) *computeStack {
	cfg := d.cfg
	settingsStore := d.settings
	logger := d.logger
	lv := d.lv
	hub := d.hub
	eventCtx := d.eventCtx
	metricHist := d.metricHist
	alerter := d.alerter

	// V1.4-Fase 0: the ComputeBackend seam. KVM is the only backend; the
	// adapter wraps the existing connector so api handlers never touch
	// libvirt types. Bind the managed-bridge/network predicates too.
	var be compute.Backend = compute.NewKVMBackend(lv)
	compute.BindHelpers(libvirt.IsManagedBridge, libvirt.IsManagedNetwork)
	compute.BindInferPoolPurpose(libvirt.InferPoolPurpose)

	// V1.4-Fase 1: optional LXD container backend. Fail-safe: when
	// disabled or when the daemon socket is unreachable, the backend
	// degrades to KVM-only with zero regression.
	// v2.4: the backend uses ONE network model — real OS-level Linux
	// bridges (vmbr0, vmbr1, …). No libvirt network-name resolver is
	// needed: the network IS the bridge. A per-container metrics collector
	// shares the KVM sink.
	var incusMetrics *incus.MetricsCollector
	if cfg.IncusEnabled {
		incusSocket := cfg.IncusSocket
		if incusBackend, lerr := incus.NewIncusBackend(incusSocket, incus.WithAllowedProfiles(func() []string {
			return settingsStore.GetList("incus.allowed_profiles")
		})); lerr != nil {
			logger.Warn("incus_disabled", "err", lerr, "socket", incusSocket)
		} else {
			be = compute.NewCombined(be, incusBackend)
			logger.Info("incus_connected", "socket", incusSocket, "server_version", mustContainerVersion(incusBackend))
			// Container metrics feed the same history store + alert
			// engine as KVM, so charts and alerts just work for LXC.
			incusMetrics = incusBackend.NewMetricsCollector(hub)
			go incusMetrics.Run(eventCtx)
			incusMetrics.SetSink(func(vmID string, at time.Time, m models.VMMetrics) {
				metricHist.Record(vmID, at, m)
				alerter.Evaluate(vmID, at, m)
			})
			// Ensure dedicated Incus container pool exists.
			if err := incusBackend.EnsureIncusPool(context.Background(), cfg); err != nil {
				logger.Warn("incus_pool_ensure_failed", "err", err)
			}
		}
	}

	return &computeStack{backend: be, incusMetrics: incusMetrics}
}
