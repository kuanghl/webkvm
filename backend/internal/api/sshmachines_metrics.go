package api

// Resource monitoring for SSH machines: CPU, load, memory, disk and uptime as
// one JSON sample, collected over the SSH transport the module already owns.
//
// GET /api/ssh-machines/{id}/metrics   (console capability)
//
// The response is one sample (cpu_percent, load1/5/15, mem_*, disk_* for the
// root filesystem, uptime_seconds) plus `disks`: every real mount worth
// showing, fullest first, under 1 % hidden except "/", capped at 24.
//
// Scope rules mirror the rest of the machine plane:
//   - the built-in host card is admin-only (gateHostCard answers 404 to anyone
//     else, exactly like an id that does not exist);
//   - telnet / serial / mosh machines answer 501: their only channel is an
//     interactive shell, and the host card has the host monitor instead;
//   - a machine whose host key is not pinned (or changed) answers the same 409
//     the SFTP and terminal endpoints use, so the UI can open the re-pin
//     dialog instead of showing a generic failure.

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"webkvm/internal/sshmachines"
)

// MachineMetrics returns one cached resource sample for an SSH machine.
func (h *Handler) MachineMetrics(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	machine, ok := h.machineOrHostCard(w, r, id)
	if !ok {
		return
	}
	if machine.Protocol != sshmachines.ProtocolSSH || machine.Builtin {
		jsonErr(w, http.StatusNotImplemented, "resource metrics need an ssh machine (this machine is "+machine.Protocol+")")
		return
	}
	if h.machineModule == nil || h.machineModule.Monitor == nil {
		jsonErr(w, http.StatusServiceUnavailable, "machine monitor not initialized")
		return
	}
	// A cache hit needs neither credentials nor the network. Reading the
	// secrets file here would unmarshal every machine's blob on every poll
	// (once per tab and interval), which is exactly what the cache exists to
	// avoid.
	if metrics, ok := h.machineModule.Monitor.Peek(id); ok {
		jsonResp(w, http.StatusOK, metrics)
		return
	}
	secret, _, err := h.machines.GetSecret(id)
	if err != nil {
		slog.Warn("ssh_machine_credentials_unreadable", "machine", id, "err", err)
		jsonErr(w, http.StatusBadRequest, "machine has no usable credentials")
		return
	}
	metrics, err := h.machineModule.Monitor.Sample(r.Context(), machine, secret)
	if err != nil {
		var hke *sshmachines.HostKeyError
		if errors.As(err, &hke) {
			h.sftpErr(w, err)
			return
		}
		if errors.Is(err, sshmachines.ErrMetricsUnsupported) {
			jsonErr(w, http.StatusNotImplemented, err.Error())
			return
		}
		// The remote host is the failing side (unreachable, auth refused,
		// /proc missing): 502, not 500, so the UI can say "the machine did
		// not answer" instead of "WebKVM is broken".
		jsonErr(w, http.StatusBadGateway, err.Error())
		return
	}
	jsonResp(w, http.StatusOK, metrics)
}
