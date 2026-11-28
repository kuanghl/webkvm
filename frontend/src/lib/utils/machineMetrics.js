// Formatting helpers for the SSH-machine resource monitor. Pure, so the
// numbers the panel renders are unit-tested instead of eyeballed.

/**
 * formatUptime renders seconds as a short human string: "3d 4h", "5h 12m",
 * "7m", "<1m". Days and hours are dropped once they are zero so the tile does
 * not read "0d 0h 7m".
 *
 * @param {number} seconds
 * @returns {string}
 */
export function formatUptime(seconds) {
  const s = Math.max(0, Math.floor(Number(seconds) || 0));
  if (s < 60) return '<1m';
  const days = Math.floor(s / 86400);
  const hours = Math.floor((s % 86400) / 3600);
  const minutes = Math.floor((s % 3600) / 60);
  if (days > 0) return hours > 0 ? `${days}d ${hours}h` : `${days}d`;
  if (hours > 0) return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
  return `${minutes}m`;
}

/**
 * seriesPoints maps a sample history to the shape Chart.svelte draws.
 *
 * @param {Array<Record<string, number>>} history
 * @param {string} key
 * @returns {Array<{v: number}>}
 */
export function seriesPoints(history, key) {
  if (!Array.isArray(history)) return [];
  return history
    .map((s) => Number(s?.[key]))
    .filter((v) => Number.isFinite(v))
    .map((v) => ({ v }));
}

/**
 * pctLabel clamps a percentage into [0,100] and rounds it for display.
 * A negative or missing value reads as 0 rather than "-12%".
 *
 * @param {number} value
 * @returns {number}
 */
export function pctLabel(value) {
  const v = Number(value);
  if (!Number.isFinite(v)) return 0;
  return Math.min(100, Math.max(0, Math.round(v)));
}

/** Refresh choices offered by the Resources tab, in milliseconds. */
export const POLL_OPTIONS = [2000, 5000, 10000, 30000];

export const DEFAULT_POLL_MS = 5000;

/**
 * parsePollMs turns a stored preference into one of POLL_OPTIONS. A missing
 * key (Number(null) is 0), garbage ('abc') or a value this build no longer
 * offers all fall back to 5 s instead of polling at zero or wildly often.
 *
 * @param {unknown} raw
 * @returns {number}
 */
export function parsePollMs(raw) {
  const ms = Number(raw);
  return POLL_OPTIONS.includes(ms) ? ms : DEFAULT_POLL_MS;
}
