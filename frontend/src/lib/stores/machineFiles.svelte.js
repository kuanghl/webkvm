// machineFiles.svelte.js — one Files workspace per machine, shared by every
// view that shows it.
//
// The machine detail page can render the workspace twice: as the Files tab and
// beside the terminal ("Show files"). Each mount used to create its own two
// panes, so both views polled the same listing, asked for the same folder
// sizes and kept separate selections — the same directory, twice.
//
// Panes live here, keyed by machine id, and the two booleans that shape the
// view (split on/off, focused side) live with them so both views always agree.
// A small LRU keeps browsing many machines from growing the map forever: the
// pane model holds no server-side lease (sessions are idle-reaped by the
// backend), only paths and listings.
import { Pane } from '$lib/components/machine/files/paneModel.svelte.js';

const MAX_WORKSPACES = 8;

/** @type {Map<string, Workspace>} */
// eslint-disable-next-line svelte/prefer-svelte-reactivity -- plain cache, mutated outside render
const workspaces = new Map();

/**
 * @typedef {object} Workspace
 * @property {string} machineId
 * @property {Pane} left
 * @property {Pane} right
 * @property {boolean} transfer second pane visible
 * @property {'left'|'right'} focus
 * @property {boolean} ready first load already ran
 */

/** @returns {Workspace} */
function makeWorkspace(machineId) {
  const ws = $state({
    machineId,
    left: new Pane({ side: 'left' }),
    right: new Pane({ side: 'right' }),
    transfer: false,
    focus: 'left',
    ready: false,
  });
  return ws;
}

/**
 * workspaceFor returns the machine's workspace, creating it on first use and
 * touching it in the LRU.
 *
 * @param {string} machineId
 * @returns {Workspace}
 */
export function workspaceFor(machineId) {
  const existing = workspaces.get(machineId);
  if (existing) {
    // Touch: Map keeps insertion order, so re-inserting moves it to the end.
    workspaces.delete(machineId);
    workspaces.set(machineId, existing);
    return existing;
  }
  const ws = makeWorkspace(machineId);
  workspaces.set(machineId, ws);
  if (workspaces.size > MAX_WORKSPACES) {
    const oldestId = workspaces.keys().next().value;
    releaseWorkspace(oldestId);
  }
  return ws;
}

/**
 * releaseWorkspace drops a machine's panes (machine deleted, or evicted).
 *
 * @param {string} machineId
 */
export function releaseWorkspace(machineId) {
  const ws = workspaces.get(machineId);
  if (!ws) return;
  workspaces.delete(machineId);
  ws.left.dispose();
  ws.right.dispose();
}

/** Test seam: how many workspaces the cache holds. */
export function workspaceCount() {
  return workspaces.size;
}

/** Test seam: drop every workspace. */
export function resetWorkspaces() {
  for (const id of [...workspaces.keys()]) releaseWorkspace(id);
}
