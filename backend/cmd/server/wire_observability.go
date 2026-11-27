package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"syscall"
	"time"

	"webkvm/internal/backupstore"
	"webkvm/internal/config"
	"webkvm/internal/events"
	"webkvm/internal/libvirt"
	metrics2 "webkvm/internal/metrics"
	"webkvm/internal/models"
	"webkvm/internal/notify"
	"webkvm/internal/smart"
	"webkvm/internal/zvol"
)

// observability is everything the telemetry side of the app owns: the VM and
// host samplers, the metric history, the alert state machine and the
// notification channels. Kept out of main() so the composition root reads as a
// sequence of subsystems instead of 200 lines of notifier closures.
type observability struct {
	metrics     *libvirt.MetricsCollector
	hostMetrics *libvirt.HostMetricsCollector
	metricHist  *metrics2.TimeSeriesStore
	alerter     *metrics2.AlertEngine
	notifier    *notify.Notifier
}

type observabilityDeps struct {
	cfg         *config.Config
	hub         *events.Hub
	eventCtx    context.Context
	logger      *slog.Logger
	lv          *libvirt.Connector
	backupStore *backupstore.Store
}

// wireObservability starts the samplers and builds the notification/alert
// pipeline. A failed notifier init only disables alerts; the samplers are
// independent and keep the UI charts alive.
func wireObservability(d observabilityDeps) *observability {
	// Local aliases keep the extracted body byte-identical to what main used
	// to run inline, which is what makes this move reviewable.
	cfg := d.cfg
	hub := d.hub
	eventCtx := d.eventCtx
	logger := d.logger
	lv := d.lv
	backupStore := d.backupStore

	metrics := libvirt.NewMetricsCollector(lv, hub)
	go metrics.Run(eventCtx)

	// V13-C-03/04: metric history (bucketed time series -> JSONL files)
	// and the alert state machine. The collector feeds both via its sink;
	// the history store flushes completed buckets to disk every minute.
	metricHist := metrics2.NewTimeSeriesStore(cfg.DataDir)
	if mErr := metricHist.Load(); mErr != nil {
		logger.Warn("metrics_history_load_failed", "err", mErr)
	}
	go metricHist.Run(eventCtx)

	// Host metrics collector: 5s sampling, in-memory ring buffer.
	hostMetrics := libvirt.NewHostMetricsCollector(hub)
	go hostMetrics.Run(eventCtx)

	// Notification/alert subsystem. The notifier stores its secrets
	// in {dataDir}/notify-secrets.json (0600), kept separate from the
	// config backup. Defaults: alerts disabled until the operator
	// enables a channel.
	notifier, nerr := notify.New(cfg.DataDir, notify.Config{
		Enabled:          false,
		CheckIntervalSec: 60,
	}, logger)
	if nerr != nil {
		logger.Warn("notify_init_failed", "err", nerr)
	} else {
		// Alert engine: evaluates VM downtime, low disk and backup
		// failures on an interval. Sources wired to live runtime
		// state; a nil notifier or failed init just disables alerts.
		sources := notify.Sources{
			VMState: func() (map[string]bool, error) {
				out := map[string]bool{}
				if lv == nil {
					return out, nil
				}
				vms, err := lv.ListDomains()
				if err != nil {
					return nil, err
				}
				for _, vm := range vms {
					// Only VMs flagged to autostart count as
					// "unexpectedly down" — reporting every stopped VM
					// meant a machine deliberately shut off fired a
					// warning on every evaluation tick, which is noise
					// that trains operators to ignore the channel.
					// A VM the admin asked to come up on boot but that
					// isn't running is a genuine incident.
					autostart, aerr := lv.GetDomainAutostart(vm.ID)
					if aerr != nil || !autostart {
						continue
					}
					out[vm.Name] = vm.State == models.VMStateRunning
				}
				return out, nil
			},
			DiskFreePercent: func() (int, error) {
				var st syscall.Statfs_t
				if err := syscall.Statfs(cfg.DataDir, &st); err != nil {
					return 0, err
				}
				total := st.Blocks * uint64(st.Bsize)
				if total == 0 {
					return 100, nil
				}
				free := st.Bavail * uint64(st.Bsize)
				return int(free * 100 / total), nil
			},
			LastBackupResult: func() map[string]string {
				out := map[string]string{}
				for _, j := range backupStore.ListJobs(5) {
					if _, ok := out[j.TargetID]; ok {
						continue
					}
					out[j.TargetID] = j.Status
				}
				return out
			},
			StorageHealth: func() []notify.StorageAlert {
				var alerts []notify.StorageAlert
				// 1. Check SMART status of physical block devices
				if smart.IsAvailable() {
					for _, dev := range smart.ListPhysicalDisks() {
						info, err := smart.Probe(eventCtx, dev)
						if err == nil && info.Available {
							if info.Status == "FAILED" {
								alerts = append(alerts, notify.StorageAlert{
									Level:   "critical",
									Subject: "SMART Failure on " + dev,
									Message: fmt.Sprintf("Disk %s (%s) reported SMART status FAILED. Imminent hardware failure!", dev, info.Model),
								})
							} else if info.CriticalWarning > 0 {
								alerts = append(alerts, notify.StorageAlert{
									Level:   "critical",
									Subject: "NVMe Critical Warning on " + dev,
									Message: fmt.Sprintf("NVMe drive %s reported critical hardware warning flags (0x%x).", dev, info.CriticalWarning),
								})
							} else if info.TemperatureC >= 60 {
								alerts = append(alerts, notify.StorageAlert{
									Level:   "warning",
									Subject: "High Temperature on " + dev,
									Message: fmt.Sprintf("Disk %s (%s) temperature reached %d°C.", dev, info.Model, info.TemperatureC),
								})
							} else if info.ReallocatedSectors > 50 {
								alerts = append(alerts, notify.StorageAlert{
									Level:   "warning",
									Subject: "Reallocated Sectors on " + dev,
									Message: fmt.Sprintf("Disk %s has %d reallocated sectors.", dev, info.ReallocatedSectors),
								})
							} else if info.PendingSectors > 0 {
								alerts = append(alerts, notify.StorageAlert{
									Level:   "warning",
									Subject: "Pending Sectors on " + dev,
									Message: fmt.Sprintf("Disk %s has %d uncorrectable pending sectors waiting for reallocation.", dev, info.PendingSectors),
								})
							}
						}
					}
				}

				// 2. Check ZFS pool health (DEGRADED, FAULTED)
				if zvol.IsPoolAvailable() {
					if pools, err := zvol.ListPools(eventCtx); err == nil {
						for _, p := range pools {
							h := strings.ToUpper(strings.TrimSpace(p.Health))
							if h == "DEGRADED" || h == "FAULTED" || h == "UNAVAIL" {
								alerts = append(alerts, notify.StorageAlert{
									Level:   "critical",
									Subject: fmt.Sprintf("ZFS Pool %s is %s", p.Name, h),
									Message: fmt.Sprintf("ZFS Pool %q is in %s state! One or more vdev devices have failed or degraded.", p.Name, h),
								})
							}
						}
					}
				}

				// 3. Check MDADM software RAID degradation via /proc/mdstat
				if mdstatBytes, err := os.ReadFile("/proc/mdstat"); err == nil {
					mdstatStr := string(mdstatBytes)
					if strings.Contains(mdstatStr, "[U_") || strings.Contains(mdstatStr, "_U]") || strings.Contains(mdstatStr, "degraded") {
						alerts = append(alerts, notify.StorageAlert{
							Level:   "critical",
							Subject: "Software RAID Array Degraded",
							Message: "One or more mdadm software RAID arrays are running in a degraded state with missing member disks.",
						})
					}
				}

				return alerts
			},
		}
		engine := notify.NewEngine(notifier, sources, time.Duration(60)*time.Second, time.Hour, logger)
		go engine.Run(eventCtx)
		logger.Info("notify_ready")
	}

	// V13-C-04: metric alert state machine (PENDING -> FIRING with
	// cooldown). Fed by the collector sink, evaluates every sample.
	alerter := metrics2.NewAlertEngine(cfg.DataDir, notifier, hub)
	if aErr := alerter.Load(); aErr != nil {
		logger.Warn("alerts_load_failed", "err", aErr)
	}
	metrics.SetSink(func(vmID string, at time.Time, m models.VMMetrics) {
		metricHist.Record(vmID, at, m)
		alerter.Evaluate(vmID, at, m)
	})

	return &observability{
		metrics:     metrics,
		hostMetrics: hostMetrics,
		metricHist:  metricHist,
		alerter:     alerter,
		notifier:    notifier,
	}
}
