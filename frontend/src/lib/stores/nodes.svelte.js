// nodes.svelte.js — shared cache for the node registry.
//
// `api.listNodes()` answers with the registry snapshot and is read by five
// places (VM list, VM detail, VM create, the Nodes page, the cluster wizard),
// each with its own copy. The registry changes only when an operator adds,
// edits or drains a node, so a short TTL plus single-flight removes the
// duplicate calls without risking stale placement data.
import { api } from './auth.svelte.js';

const FRESH_MS = 15000;

let nodes = $state([]);
let loaded = $state(false);
let lastAt = 0;
/** @type {Promise<any[]|null> | null} */
let inflight = null;

export const fleetNodes = {
  /** The cached node list (reactive). */
  get nodes() {
    return nodes;
  },
  get loaded() {
    return loaded;
  },

  /** Returns the node list, reusing a recent one or joining an in-flight call. */
  async load({ force = false } = {}) {
    if (!force && loaded && Date.now() - lastAt < FRESH_MS) return nodes;
    if (inflight) return inflight;
    inflight = api
      .listNodes()
      .then((res) => {
        nodes = Array.isArray(res) ? res : Array.isArray(res?.nodes) ? res.nodes : [];
        loaded = true;
        lastAt = Date.now();
        return nodes;
      })
      .finally(() => {
        inflight = null;
      });
    return inflight;
  },

  invalidate() {
    lastAt = 0;
  },

  /** Drops the cached list (logout, or a test that swaps the mocked API). */
  reset() {
    nodes = [];
    loaded = false;
    lastAt = 0;
    inflight = null;
  },
};
