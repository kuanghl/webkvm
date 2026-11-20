/**
 * hostKey.js — the shared parser for host-key challenges.
 *
 * A dial (test endpoint, SFTP dial) that meets an unfamiliar key
 * answers with the presented fingerprint and the one currently pinned —
 * a 200 body on the test endpoint, a 409 body on the SFTP dial. Every
 * surface that renders the trust dialog (list test, detail test, file
 * pane) parses the same body through here, so a renamed field fails in
 * one place instead of blanking a dialog in three.
 */
export const HOSTKEY_CHALLENGED = ['hostkey_untrusted', 'hostkey_changed'];

/**
 * The host-key fields out of a test/SFTP result, or null.
 *
 * `source` is either the response body itself (test endpoint) or the
 * thrown ApiError whose `data` holds it (409). The body carries the
 * status under `status`, and the SFTP dial repeats it under `error`;
 * both spellings are read. `fallbackPinned` is the machine record's own
 * host_key for bodies that omit the pinned value.
 */
export function hostKeyOf(source, fallbackPinned = '') {
  const d = source?.data ?? source;
  const status = d?.status ?? d?.error;
  if (!HOSTKEY_CHALLENGED.includes(status)) return null;
  return {
    kind: status,
    changed: status === 'hostkey_changed',
    presented: d.fingerprint || '',
    pinned: d.pinned || fallbackPinned,
  };
}
