/**
 * Station selection for the MultiView video wall.
 *
 * The wall used to cap its default selection at 8 running VMs, or at the first
 * 4 when nothing was running, so a host with 7 VMs opened on 4 tiles and any
 * manual pick was lost on reload. Both decisions live here so they can be
 * tested without mounting the component.
 */

/**
 * pickDefaultSelection returns the stations to show when the operator has not
 * chosen any: every running instance, or the whole fleet when nothing runs.
 * Deliberately uncapped — a stopped station renders a placeholder card, not a
 * live console, so it costs nothing until the VM is started.
 *
 * @param {Array<{id: string, state?: string}>} vms
 * @returns {string[]}
 */
export function pickDefaultSelection(vms) {
  if (!Array.isArray(vms) || vms.length === 0) return [];
  const running = vms.filter((v) => v.state === 'running').map((v) => v.id);
  return running.length > 0 ? running : vms.map((v) => v.id);
}

/**
 * pruneSelection keeps only the ids that still exist (a deleted VM, or a
 * cluster failover that re-created it), preserving the operator's order.
 *
 * @param {string[]} ids
 * @param {Array<{id: string}>} vms
 * @returns {string[]}
 */
export function pruneSelection(ids, vms) {
  if (!Array.isArray(ids) || ids.length === 0) return [];
  const known = new Set((vms || []).map((v) => v.id));
  return ids.filter((id) => known.has(id));
}

/**
 * parseStoredSelection decodes the persisted selection. Anything that is not
 * an array of strings (corrupt storage, an older shape) yields an empty list
 * so the default selection can take over instead of throwing on boot.
 *
 * @param {string | null | undefined} raw
 * @returns {string[]}
 */
export function parseStoredSelection(raw) {
  if (!raw) return [];
  try {
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((id) => typeof id === 'string') : [];
  } catch {
    return [];
  }
}
