package api

// terminal_transport.go — the one table that knows how to reach a
// machine protocol.
//
// The terminal handler and the test endpoint used to each switch on
// machine.Protocol by hand, and the "mosh is not in this build" refusal
// lived in a copy of the list. The table is now the only place
// protocol→dial lives: one entry per transport, both halves (the
// terminal's dial and the test endpoint's probe), and a new transport is
// one entry plus its two functions — no switch to hunt down.
//
// Field-shape validation (port range vs baud rate, per-protocol auth
// rules) stays in the store: that is data validation, not dialing.

import (
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"webkvm/internal/sshmachines"
)

type machineTransport struct {
	// dial opens the protocol end of the terminal bridge; the shared
	// pump (terminalPump) does the rest. It holds the request because
	// the pump (and its audit line) need it; a transport that dials
	// with a timeout takes it from r.Context().
	dial func(h *Handler, ws *websocket.Conn, machine *sshmachines.Machine, secret sshmachines.MachineSecret, r *http.Request, cols, rows int)
	// probe reaches the machine without opening a terminal and writes
	// the test endpoint's answer itself (status codes included). It
	// holds the request because audit lines carry user/role/IP, which
	// auditFor reads from it.
	probe func(h *Handler, r *http.Request, w http.ResponseWriter, res *testResult, machine *sshmachines.Machine, secret sshmachines.MachineSecret, start time.Time)
	// refuseTicket is set when this build does not ship the transport:
	// the ticket endpoint answers with it (501) instead of issuing a
	// ticket that could never be redeemed. Empty for real entries.
	refuseTicket string
}

// machineTransports is the protocol table. The mosh entry is a refusal:
// the protocol stays selectable (a record may pre-date this build) so a
// machine saved with it can still be listed and tested, but both halves
// answer "not part of this build" instead of vanishing.
var machineTransports = map[string]machineTransport{
	sshmachines.ProtocolSSH: {
		dial:  (*Handler).dialMachineSSH,
		probe: (*Handler).probeMachineSSH,
	},
	sshmachines.ProtocolTelnet: {
		dial:  (*Handler).dialMachineTelnet,
		probe: (*Handler).probeMachineTelnet,
	},
	sshmachines.ProtocolSerial: {
		dial:  (*Handler).dialMachineSerial,
		probe: (*Handler).probeMachineSerial,
	},
	sshmachines.ProtocolMosh: {
		dial:         (*Handler).dialMachineMosh,
		probe:        (*Handler).probeMachineMosh,
		refuseTicket: "mosh transport is not available in this build",
	},
}
