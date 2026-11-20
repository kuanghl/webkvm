/**
 * jobContract.js — the transfer-job wire contract, in one place.
 *
 * The same job travels three routes: the POST/GET snapshot (id, status,
 * error, ...), the SSE "transfer.progress" frame (job_id, status, ...)
 * and the queue row that reconciles both. Every reader goes through
 * here, so a field rename or a new status value on the server lands as
 * one visible console.error instead of a row that silently stops aging.
 */

export const JOB_STATUS = Object.freeze({
  RUNNING: 'running',
  PAUSED: 'paused',
  DONE: 'done',
  ERROR: 'error',
  CANCELED: 'canceled',
});

const KNOWN = new Set(Object.values(JOB_STATUS));
const TERMINAL = new Set([JOB_STATUS.DONE, JOB_STATUS.ERROR, JOB_STATUS.CANCELED]);
const warned = new Set();

/** One console.error per unknown value, not one per frame. */
function warnStatus(status) {
  if (KNOWN.has(status) || warned.has(status)) return;
  warned.add(status);
  console.error(
    `[files] unknown transfer job status ${JSON.stringify(status)} — the job contract drifted`
  );
}

/** A finished job must never be walked back to "running" by a late event. */
export function isTerminalStatus(status) {
  return TERMINAL.has(status);
}

/**
 * Normalise a wire row — snapshot or progress frame — into the shape
 * the queue stores under: a single key, `id`. Snapshots already carry
 * it; frames key the record under `job_id`. Returns null for a row with
 * neither, which the caller drops.
 */
export function parseTransferRow(row) {
  if (!row) return null;
  const out = { ...row, id: row.id ?? row.job_id };
  if (!out.id) return null;
  if (row.status !== undefined) warnStatus(row.status);
  return out;
}

/** Rows for a tree job: `files_done / files_total`, single file = 1. */
export function jobFileCount(job) {
  const total = job?.files_total ?? 1;
  return { done: job?.files_done ?? 0, total };
}
