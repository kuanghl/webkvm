package api

// terminal_pump.go — the skeleton shared by every WebSocket ↔ terminal
// pump in the backend.
//
// HostTerminal and the machine terminal used to each carry a private
// copy of the same four pieces — the 20-second WebSocket ping, the
// terminal.idle_timeout_min watcher, the mutex-guarded writer and the
// close-once teardown — and the copies had already started to drift in
// the details that matter (the watcher's message, the write deadline).
// This type owns the four pieces; a pump is now "the skeleton plus the
// two protocol-specific loops", and the loops keep their quirks (pty
// EIO retries, the ZMODEM tap, the resize frames) where they belong.
//
// SerialProxy is deliberately not built on this: it re-acquires its
// libvirt stream across guest reboots and has no protocol frames, so
// forcing it through the same shape would add indirection without
// removing a line.

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"webkvm/internal/safego"
)

type terminalPump struct {
	ws         *websocket.Conn
	wsMu       sync.Mutex
	writeWait  time.Duration
	pingPeriod time.Duration
	idleMin    int
	// name prefixes the safego recover labels of the started goroutines.
	name string

	lastActivity atomic.Int64
	done         chan struct{}
	closeOnce    sync.Once
	// closeRemote releases the protocol end (pty, ssh session, port).
	closeRemote func()
	// onDead runs after the first loop dies but BEFORE the teardown,
	// while the socket is still open (a pump that owes the browser a
	// final message uses this).
	onDead func()
}

// newTerminalPump wires the skeleton. idleMin is the operator's
// terminal.idle_timeout_min (0 = never die), read once at connect.
func (h *Handler) newTerminalPump(ws *websocket.Conn, name string, closeRemote func(), onDead func()) *terminalPump {
	idleMin := 0
	if h.settings != nil {
		idleMin = h.settings.GetInt("terminal.idle_timeout_min")
	}
	p := &terminalPump{
		ws:          ws,
		writeWait:   10 * time.Second,
		pingPeriod:  20 * time.Second,
		idleMin:     idleMin,
		name:        name,
		done:        make(chan struct{}),
		closeRemote: closeRemote,
		onDead:      onDead,
	}
	p.lastActivity.Store(time.Now().Unix())
	return p
}

// cleanup tears the session down exactly once: the done channel, the
// protocol end, then the socket.
func (p *terminalPump) cleanup() {
	p.closeOnce.Do(func() {
		close(p.done)
		if p.closeRemote != nil {
			p.closeRemote()
		}
		_ = p.ws.Close()
	})
}

// writeWS is the mutex-guarded writer: the remote output, the idle
// watcher's message and the ZMODEM receiver all share one socket and
// must not interleave mid-frame.
func (p *terminalPump) writeWS(msgType int, data []byte) error {
	p.wsMu.Lock()
	defer p.wsMu.Unlock()
	_ = p.ws.SetWriteDeadline(time.Now().Add(p.writeWait))
	return p.ws.WriteMessage(msgType, data)
}

// touch records activity for the idle watcher.
func (p *terminalPump) touch() {
	p.lastActivity.Store(time.Now().Unix())
}

// stopped is the teardown channel: loops that must notice the session
// died (the pty EIO retry) select on it without reaching into the pump.
func (p *terminalPump) stopped() <-chan struct{} { return p.done }

// start launches the ping ticker and, when the operator configured an
// idle timeout, the watcher. errc is where the started goroutines — and
// the caller's read/write loops — report the first error.
func (p *terminalPump) start(errc chan error) {
	if p.idleMin > 0 {
		go func() {
			defer safego.Recover(p.name + "_idle_checker")
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			maxIdle := time.Duration(p.idleMin) * time.Minute
			for {
				select {
				case <-ticker.C:
					if time.Since(time.Unix(p.lastActivity.Load(), 0)) > maxIdle {
						_ = p.writeWS(websocket.TextMessage, []byte("\r\n[Session closed due to inactivity timeout]\r\n"))
						p.cleanup()
						return
					}
				case <-p.done:
					return
				}
			}
		}()
	}
	// Ping ticker keeps the WebSocket alive through proxies.
	go func() {
		defer safego.Recover(p.name + "_ping")
		ticker := time.NewTicker(p.pingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				p.wsMu.Lock()
				_ = p.ws.SetWriteDeadline(time.Now().Add(p.writeWait))
				err := p.ws.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(p.writeWait))
				p.wsMu.Unlock()
				if err != nil {
					p.cleanup()
					return
				}
			case <-p.done:
				return
			}
		}
	}()
}

// finish is the common tail: wait for the first loop to die, run the
// on-dead hook (final message, while the socket is still open), then
// tear down.
func (p *terminalPump) finish(errc <-chan error) {
	<-errc
	if p.onDead != nil {
		p.onDead()
	}
	p.cleanup()
}
