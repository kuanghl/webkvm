// vms.svelte.js — one fleet cache for the SPA.
//
// `api.listVMs()` is not cheap: it is a federated listing (local libvirt plus
// every enabled remote node, with per-node timeouts and an ACL filter). It used
// to be issued independently by eight places — CommandPalette alone refetched
// it on every Ctrl+K burst, alongside pools and networks — and nothing patched
// an already-loaded list when a `vm.state` event arrived, so every consumer
// re-fetched to change one word.
//
// This store keeps the last list, dedupes concurrent loads (single-flight) and
// patches it from the event stream. Consumers that just need the fleet read
// `fleet.vms`; consumers that need a guaranteed-fresh array await
// `fleet.load({ force: true })`.
import { events } from './events.svelte.js';
import { api, auth } from './auth.svelte.js';

// A listing younger than this is good enough for a picker or a palette: the
// event stream keeps the state fields current, and the only thing a fetch adds
// is objects created by *another* session (covered by the 3 s window and the
// onOpen resync).
const FRESH_MS = 3000;

let vms = $state([]);
let loaded = $state(false);
let lastAt = 0;
// The cached list is ACL-filtered for one user: a logout/login (or a session
// switch in another tab) must not serve the previous account's fleet.
let cachedFor = '';
/** @type {Promise<any[]|null> | null} */
let inflight = null;
let wired = false;

function patchState(e) {
  if (!e || !e.vm_id) return;
  const i = vms.findIndex((v) => v.id === e.vm_id);
  if (i < 0) return; // created after our last listing: a load will pick it up
  const cur = vms[i];
  const nextName = e.name || cur.name;
  if (cur.state === e.state && cur.name === nextName) return;
  vms[i] = { ...cur, state: e.state, name: nextName };
}

function dropOne(e) {
  if (!e || !e.vm_id) return;
  if (!vms.some((v) => v.id === e.vm_id)) return;
  vms = vms.filter((v) => v.id !== e.vm_id);
}

function wire() {
  if (wired) return;
  wired = true;
  events.onVmState(patchState);
  events.onVmRemoved(dropOne);
  // The hub never replays what the socket missed; the (re)open is the resync
  // point for every view that builds state from it.
  events.onOpen(() => {
    if (loaded) void fleet.load({ force: true });
  });
}

export const fleet = {
  /** The cached fleet (reactive). */
  get vms() {
    return vms;
  },
  get loaded() {
    return loaded;
  },

  /**
   * Returns the fleet, reusing the cached listing when it is younger than
   * FRESH_MS and joining an in-flight fetch instead of starting another one.
   * Pass `{ force: true }` after a mutation that changes membership.
   */
  async load({ force = false } = {}) {
    wire();
    const me = auth.user || '';
    if (me !== cachedFor) {
      vms = [];
      loaded = false;
      lastAt = 0;
      cachedFor = me;
    }
    if (!force && loaded && Date.now() - lastAt < FRESH_MS) return vms;
    if (inflight) return inflight;
    inflight = api
      .listVMs()
      .then((list) => {
        // The session can change while the request is in flight (logout in
        // another tab, token refresh to a different account). That listing is
        // ACL-filtered for the OLD user; writing it here would briefly show one
        // account's fleet to the next.
        if ((auth.user || '') !== me) return vms;
        vms = Array.isArray(list) ? list : Array.isArray(list?.vms) ? list.vms : [];
        loaded = true;
        lastAt = Date.now();
        return vms;
      })
      .finally(() => {
        inflight = null;
      });
    return inflight;
  },

  /**
   * Publishes a listing a view fetched itself (VmList, which owns the
   * local-first/pending merge and therefore keeps its own request). The cache
   * is refreshed instead of invalidated, so every other reader gets this
   * listing without asking again.
   */
  set(list) {
    vms = Array.isArray(list) ? list : Array.isArray(list?.vms) ? list.vms : [];
    loaded = true;
    lastAt = Date.now();
    cachedFor = auth.user || '';
  },

  /** Forces the next load() to hit the API (create, delete, import, clone). */
  invalidate() {
    lastAt = 0;
  },

  /** Drops the cached fleet (logout, or a test that swaps the mocked API). */
  reset() {
    vms = [];
    loaded = false;
    lastAt = 0;
    inflight = null;
    cachedFor = '';
  },
};
