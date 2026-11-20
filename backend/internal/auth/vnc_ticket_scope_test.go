package auth

import "testing"

// TestVNCTicketAllowedPath locks the endpoint scope of the reusable
// ?vt= console ticket: it may only open a console for the very VM it
// names, and power-action routes (which are deliberately NOT listed)
// must keep requiring the session JWT.
func TestVNCTicketAllowedPath(t *testing.T) {
	allowed := map[string]string{
		"/console/abc-123":          "abc-123",
		"/api/vms/abc-123/vnc":      "abc-123",
		"/api/vms/abc-123/spice-ws": "abc-123",
	}
	for path, wantVM := range allowed {
		gotVM, ok := vncTicketAllowedPath(path)
		if !ok || gotVM != wantVM {
			t.Errorf("vncTicketAllowedPath(%q) = (%q, %v), want (%q, true)", path, gotVM, ok, wantVM)
		}
	}

	refused := []string{
		"/console/",               // no id
		"/console/abc-123/extra",  // deeper than one segment
		"/api/vms/abc-123",        // the VM route itself is not a console
		"/api/vms/abc-123/vnc/x",  // trailing segment
		"/api/vms/abc-123/serial", // single-use ticket scope, not vt
		"/api/vms/abc-123/reboot", // power action: session JWT only
		"/api/host/terminal",
		"",
	}
	for _, p := range refused {
		if vm, ok := vncTicketAllowedPath(p); ok {
			t.Errorf("vncTicketAllowedPath(%q) = (%q, true), want refused", p, vm)
		}
	}
}
