package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerHostRoutes owns the /api/host routes.
func registerHostRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/host", func(r chi.Router) {
		r.Get("/", h.GetHostInfo)
		r.Get("/stats", h.GetHostStats)
		r.Get("/metrics", h.GetHostMetrics)
		r.Get("/interfaces", h.listNodeLocalOnly(h.ListHostInterfaces))
		r.Get("/disks", h.ListHostDisks)
		r.Get("/disks/filesystems", h.ListFilesystems)
		// Broken systemd automount units shadowing a directory. Read-only
		// diagnostics, so it sits with the other disk queries.
		r.Get("/disks/orphan-mounts", h.ListOrphanMounts)
		// Host capabilities (supported video/network/audio models, CPU
		// modes) read-only for authenticated users: the VM create/edit
		// pickers need it and it exposes no host secrets.
		r.Get("/capabilities", h.GetCapabilities)
		// Host monitoring and process list expose detailed system metrics
		// (CPU, memory, network, disk, GPU, Docker, logged-in users) that
		// go beyond basic host info. Restricted to operator+ to match the
		// frontend RBAC for the Host Monitoring page.
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Get("/monitor", h.GetHostMonitor)
			r.Get("/monitor/extended", h.GetHostMonitorExtended)
			r.Get("/processes", h.GetHostProcesses)
		})
		// Read-only device enumeration for the VM-create passthrough
		// pickers (operator+): lsusb/lspci-equivalent data, no mutation.
		// Anything host-mutating stays admin-only.
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Get("/usb-devices", h.ListHostUSBDevices)
			r.Get("/pci-devices", h.ListHostPCIDevices)
			r.Get("/pci-preflight", h.GetHostPCIPreflight)
		})
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Get("/zvols", h.ListHostZVols)
			r.Post("/zvols", h.CreateHostZVol)
			r.Get("/zpools", h.ListHostZPools)
			r.Post("/zpools", h.CreateHostZPool)
			r.Delete("/zpools/{name}", h.DestroyHostZPool)
			r.Get("/raid", h.ListHostRAID)
			r.Post("/raid", h.CreateHostRAID)
			r.Post("/raid/{device}/sync", h.SyncHostRAID)
			r.Delete("/raid/{device}", h.StopHostRAID)
			r.Post("/disks/wipe", h.WipeHostDisk)
			r.Post("/disks/unmount", h.UnmountHostDisk)
			r.Post("/disks/initialize-directory", h.InitHostDiskDirectory)
			r.Get("/disks/smart", h.ProbeHostDiskSMART)
			r.Post("/disks/selftest", h.RunHostDiskSelfTest)
			r.Post("/zpools/{name}/scrub", h.ScrubHostZPool)
			r.Post("/interfaces/{name}/configure", h.ConfigureHostInterface)
			r.Post("/bonds", h.CreateHostBond)
			r.Delete("/bonds/{name}", h.DeleteHostBond)
			r.Post("/pci-devices/{address}/bind-vfio", h.BindHostPCIDeviceVFIO)
			r.Post("/pci-devices/{address}/unbind-vfio", h.UnbindHostPCIDeviceVFIO)
			r.Get("/updates", h.GetHostUpdates)
			r.Post("/updates/refresh", h.RefreshHostUpdates)
			r.Post("/updates/upgrade", h.UpgradeHostUpdates)
			// Docker container/image management (admin-only, mutating operations)
			r.Post("/docker/containers/{id}/{action}", h.DockerContainerAction)
			r.Delete("/docker/containers/{id}", h.DeleteDockerContainer)
			r.Delete("/docker/images/{id}", h.DeleteDockerImage)
			r.Post("/docker/images/prune", h.PruneDockerImages)
			r.Get("/updates/schedule", h.GetHostUpdateSchedule)
			r.Put("/updates/schedule", h.SetHostUpdateSchedule)
			r.Post("/reboot", h.RebootHost)
		})
	})
}
