// Persisted split layout for the machine Terminal tab: Files on the left,
// Resources below the shell. Pure so the stored shape is unit-tested instead
// of only exercised through a mounted component.

export const TERMINAL_LAYOUT_KEY = 'webkvm.machines.terminalLayout.v1';

export const FILES_MIN = 18;
export const FILES_MAX = 60;
export const RES_MIN = 15;
export const RES_MAX = 65;
export const DEFAULT_PCT = 32;

/**
 * @param {number} n
 * @param {number} lo
 * @param {number} hi
 */
export function clamp(n, lo, hi) {
  return Math.min(hi, Math.max(lo, n));
}

/**
 * normalizeTerminalLayout accepts whatever a previous build (or a hand edit)
 * left in localStorage and returns the shape this build renders. Panes are
 * open unless explicitly closed; percentages are numbers inside their range.
 *
 * @param {unknown} raw
 */
export function normalizeTerminalLayout(raw) {
  const v = raw && typeof raw === 'object' ? raw : {};
  return {
    filesOpen: v.filesOpen !== false,
    resourcesOpen: v.resourcesOpen !== false,
    filesPct: Number.isFinite(v.filesPct) ? clamp(v.filesPct, FILES_MIN, FILES_MAX) : DEFAULT_PCT,
    resourcesPct: Number.isFinite(v.resourcesPct)
      ? clamp(v.resourcesPct, RES_MIN, RES_MAX)
      : DEFAULT_PCT,
  };
}

/**
 * parseTerminalLayout turns the stored JSON into a layout, falling back to
 * the defaults on a missing or corrupt entry.
 *
 * @param {string | null | undefined} text
 */
export function parseTerminalLayout(text) {
  try {
    return normalizeTerminalLayout(JSON.parse(text || 'null'));
  } catch {
    return normalizeTerminalLayout(null);
  }
}

/**
 * serializeTerminalLayout is the write half of parseTerminalLayout.
 *
 * @param {{filesOpen: boolean, resourcesOpen: boolean, filesPct: number, resourcesPct: number}} layout
 */
export function serializeTerminalLayout(layout) {
  return JSON.stringify({
    filesOpen: layout.filesOpen !== false,
    resourcesOpen: layout.resourcesOpen !== false,
    filesPct: Math.round(clamp(Number(layout.filesPct), FILES_MIN, FILES_MAX)),
    resourcesPct: Math.round(clamp(Number(layout.resourcesPct), RES_MIN, RES_MAX)),
  });
}
