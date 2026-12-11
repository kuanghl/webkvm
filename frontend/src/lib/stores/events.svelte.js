/**
 * Frontend SSE event store.
 *
 * Connects to the backend's /api/events endpoint via EventSource and
 * dispatches incoming events to registered listeners.
 *
 * Auth (V13-SEC-01): the session rides an HttpOnly cookie, so a
 * same-origin EventSource authenticates automatically — no ticket
 * exchange, no token in a URL. (The backend still supports single-use
 * ?ticket= for non-browser clients; the SPA no longer needs it.)
 *
 * Reconnect policy: exponential backoff starting at 1s, doubling up to
 * 30s, reset on successful open. A `reconnecting` state is exposed so
 * the UI can show a "reconnecting…" pill.
 *
 * Usage:
 *   import { events } from '$lib/stores/events.svelte.js';
 *
 *   // In a component:
 *   $effect(() => {
 *     const off = events.onVmState((e) => { ... });
 *     return off;
 *   });
 */

import { auth } from './auth.svelte.js';
import { browser } from '$lib/utils/browser.js';

const MIN_RECONNECT_MS = 1000;
const MAX_RECONNECT_MS = 30000;
const MAX_RECONNECT_ATTEMPTS = 0; // 0 = unlimited

class EventsStore {
  connected = $state(false);
  reconnecting = $state(false);
  reconnectAttempts = $state(0);
  lastError = $state(null);
  reconnectVersion = $state(0);

  constructor() {
    this._es = null;
    this._vmStateListeners = new Set();
    this._removedListeners = new Set();
    this._metricsListeners = new Set();
    this._hostMetricsListeners = new Set();
    this._transferListeners = new Set();
    this._jobListeners = new Set();
    this._backupJobListeners = new Set();
    this._openListeners = new Set();
    this._reconnectTimer = null;
  }

  connect() {
    if (!browser) return;
    // No EventSource in SSR/headless test environments.
    if (typeof EventSource === 'undefined') return;
    if (!auth.isLoggedIn) return;
    // /api/events answers 403 until the forced password change is done;
    // connecting anyway left a "Reconnecting…" pill and a retry loop.
    if (auth.mustChangePassword) return;
    if (this._es || this._reconnectTimer) return;
    this._open();
  }

  _open() {
    // Close whatever handle we already hold before creating a new one.
    // _open used to assign this._es unconditionally, so every
    // error -> _scheduleReconnect -> _open cycle abandoned a still-open
    // EventSource: the old connection kept its TCP/TLS socket and its
    // server-side handler alive. Browsers cap concurrent connections
    // per origin (6 in Chrome), so after a few network blips or one
    // backend restart, NEW requests to the API stop being sent entirely
    // — the whole UI appears frozen, and reloading is the only cure.
    if (this._es) {
      this._es.close();
      this._es = null;
    }
    const es = new EventSource('/api/events');
    this._es = es;

    es.addEventListener('open', () => {
      if (this._es !== es) return;
      const recovered = this.reconnecting;
      // The socket is up again: a manual reconnect queued while it was
      // down is now redundant (the browser auto-reconnects on its own,
      // and this open proves it worked). Leaving the timer armed would
      // tear this fresh, healthy connection down one second later.
      if (this._reconnectTimer) {
        clearTimeout(this._reconnectTimer);
        this._reconnectTimer = null;
      }
      this.connected = true;
      this.reconnecting = false;
      this.reconnectAttempts = 0;
      this.lastError = null;
      if (recovered) this.reconnectVersion += 1;
      // Everything the socket missed while it was down is gone for good:
      // anyone who derives state from these events has to resync now.
      for (const fn of this._openListeners) {
        try {
          fn();
        } catch (err) {
          console.error('open listener error:', err);
        }
      }
    });

    es.addEventListener('connected', () => {
      if (this._es !== es) return;
      this.connected = true;
    });

    es.addEventListener('vm.state', (e) => {
      this._dispatch('vmState', e, this._vmStateListeners);
    });

    es.addEventListener('vm.removed', (e) => {
      this._dispatch('vmRemoved', e, this._removedListeners);
    });

    es.addEventListener('vm.metrics', (e) => {
      this._dispatch('vmMetrics', e, this._metricsListeners);
    });

    es.addEventListener('host.metrics', (e) => {
      this._dispatch('hostMetrics', e, this._hostMetricsListeners);
    });

    es.addEventListener('transfer.progress', (e) => {
      this._dispatch('transferProgress', e, this._transferListeners);
    });

    // Async backend jobs (clone/snapshot/migrate/deploy/download/upload) and
    // backup-runner jobs. The server drops frames the caller may not see.
    es.addEventListener('job', (e) => {
      this._dispatch('job', e, this._jobListeners);
    });

    es.addEventListener('backup.job', (e) => {
      this._dispatch('backupJob', e, this._backupJobListeners);
    });

    es.addEventListener('error', () => {
      // close() fires an 'error' event on the source it killed. By the
      // time that ghost event runs, this._es points at the replacement
      // (or is null after a deliberate disconnect), so a source that is
      // no longer current must stay silent: reacting to its ghost error
      // scheduled a reconnect that closed the healthy replacement one
      // second later, whose ghost scheduled the next one — after the
      // first blip the client settled into a permanent ~1s tear-down /
      // reconnect cycle, dropping every event sent in between.
      if (this._es !== es) return;
      this.connected = false;
      // If the session is gone, stop reconnecting entirely.
      if (!auth.isLoggedIn) {
        this._disconnect();
        return;
      }
      this._scheduleReconnect();
    });
  }

  _dispatch(name, e, set) {
    try {
      const data = JSON.parse(e.data);
      for (const fn of set) {
        try {
          fn(data);
        } catch (err) {
          console.error(`${name} listener error:`, err);
        }
      }
    } catch (err) {
      console.error(`Failed to parse ${name} event:`, err);
    }
  }

  _scheduleReconnect() {
    if (this._reconnectTimer) return;
    if (MAX_RECONNECT_ATTEMPTS > 0 && this.reconnectAttempts >= MAX_RECONNECT_ATTEMPTS) {
      this.lastError = 'giving up after ' + MAX_RECONNECT_ATTEMPTS + ' attempts';
      this.reconnecting = false;
      return;
    }
    this.reconnecting = true;
    this.reconnectAttempts += 1;
    // Exponential backoff: 1s, 2s, 4s, 8s, 16s, 30s, 30s, ...
    const delay = Math.min(
      MIN_RECONNECT_MS * Math.pow(2, Math.max(0, this.reconnectAttempts - 1)),
      MAX_RECONNECT_MS
    );
    this._reconnectTimer = setTimeout(() => {
      this._reconnectTimer = null;
      if (auth.isLoggedIn) this._open();
    }, delay);
  }

  _disconnect() {
    if (this._reconnectTimer) {
      clearTimeout(this._reconnectTimer);
      this._reconnectTimer = null;
    }
    if (this._es) {
      this._es.close();
      this._es = null;
    }
    this.connected = false;
    this.reconnecting = false;
  }

  disconnect() {
    this._disconnect();
    this.reconnectAttempts = 0;
  }

  onVmState(fn) {
    this._vmStateListeners.add(fn);
    this.connect();
    return () => {
      this._vmStateListeners.delete(fn);
    };
  }

  onVmRemoved(fn) {
    this._removedListeners.add(fn);
    this.connect();
    return () => {
      this._removedListeners.delete(fn);
    };
  }

  onVmMetrics(fn) {
    this._metricsListeners.add(fn);
    this.connect();
    return () => {
      this._metricsListeners.delete(fn);
    };
  }

  onHostMetrics(fn) {
    this._hostMetricsListeners.add(fn);
    this.connect();
    return () => {
      this._hostMetricsListeners.delete(fn);
    };
  }

  // Async job progress (SSE "job" events). The listener receives the job row
  // the REST endpoints serve: { id, name, status, progress, stage, message,
  // error, owner, ... }.
  onJob(fn) {
    this._jobListeners.add(fn);
    this.connect();
    return () => {
      this._jobListeners.delete(fn);
    };
  }

  // Backup/restore progress (SSE "backup.job" events), admin-only server-side.
  onBackupJob(fn) {
    this._backupJobListeners.add(fn);
    this.connect();
    return () => {
      this._backupJobListeners.delete(fn);
    };
  }

  // Machine-transfer progress (SSE "transfer.progress" events). The
  // listener receives the full event object: { job_id, machine_id,
  // machine, kind, remote_path, done, total, status } (the inner
  // `data` field of the envelope).
  onTransferProgress(fn) {
    this._transferListeners.add(fn);
    this.connect();
    return () => {
      this._transferListeners.delete(fn);
    };
  }

  // Fired on every successful open, first connect included. A dropped
  // socket loses the events sent while it was down, so a store that
  // builds state from them needs this hook to heal itself.
  onOpen(fn) {
    this._openListeners.add(fn);
    this.connect();
    return () => {
      this._openListeners.delete(fn);
    };
  }
}

export const events = new EventsStore();
