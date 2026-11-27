// imageJobs.svelte.js — Image Hub download jobs in the task drawer.
//
// The Hub starts async backend jobs (container image pull, base cloud disk
// download, ISO download). The backend publishes every job mutation on the SSE
// stream, so progress arrives as events; the 1 s poll this used to run is now a
// slow (10 s) safety net for the gap when the socket was disconnected while a
// job finished. Both paths feed the same rendering.
import { SvelteMap, SvelteSet } from 'svelte/reactivity';
import { api } from './auth.svelte.js';
import { events } from './events.svelte.js';
import { upsertTask, updateTask, finishTask } from './tasks.svelte.js';
import { t } from '../i18n.svelte.js';
import { formatRate, formatBytes, formatETA } from '$lib/utils/format.js';

/** @type {SvelteMap<string, {timer: ReturnType<typeof setInterval>, off: () => void}>} */
const timers = new SvelteMap();
/** @type {SvelteSet<() => void>} */
const doneListeners = new SvelteSet();

// Register a callback fired whenever any tracked job completes successfully
// (the Hub uses it to refresh its lists). Returns an unsubscribe function.
export function onImageJobDone(fn) {
  doneListeners.add(fn);
  return () => doneListeners.delete(fn);
}

function stopTimer(taskId) {
  const entry = timers.get(taskId);
  if (entry) {
    clearInterval(entry.timer);
    entry.off();
  }
  timers.delete(taskId);
}

// Track a backend image download job in the task drawer. `taskId` is stable so
// re-triggering the same download replaces the previous entry instead of
// stacking duplicates.
export function trackImageJob({ jobId, taskId, title, kind = 'download' }) {
  upsertTask({
    id: taskId,
    kind,
    title,
    pct: 0,
    message: t('imagehub.taskQueued'),
    status: 'running',
  });
  stopTimer(taskId);

  const settle = (job) => {
    const pct = Math.min(100, Math.max(0, Math.round(job.progress || 0)));
    if (job.status === 'completed') {
      stopTimer(taskId);
      finishTask(taskId, 'success', t('imagehub.taskComplete'), 100);
      for (const fn of doneListeners) fn();
      return true;
    }
    if (job.status === 'error') {
      stopTimer(taskId);
      finishTask(taskId, 'error', job.error || t('imagehub.taskFailed'), pct);
      for (const fn of doneListeners) fn();
      return true;
    }
    if (job.status === 'queued') {
      updateTask(taskId, { message: t('imagehub.taskQueued') });
      return false;
    }
    let msg = t('imagehub.taskRunning', { pct });
    if (job.speed_bps > 0 || job.bytes_done > 0) {
      const parts = [];
      if (job.speed_bps > 0) {
        parts.push(formatRate(job.speed_bps));
      }
      if (job.bytes_done > 0 && job.bytes_total > 0) {
        parts.push(`${formatBytes(job.bytes_done)} / ${formatBytes(job.bytes_total)}`);
      } else if (job.bytes_done > 0) {
        parts.push(formatBytes(job.bytes_done));
      }
      if (job.eta_seconds > 0) {
        parts.push(`ETA ${formatETA(job.eta_seconds)}`);
      }
      if (parts.length > 0) {
        msg = `${parts.join(' · ')} (${pct}%)`;
      }
    } else if (job.message) {
      // Steps with no byte counter of their own (decompressing, converting,
      // finalizing) only have their narration to show, and without it the task
      // appears stuck at one percentage for minutes.
      msg = `${job.message} (${pct}%)`;
    }
    updateTask(taskId, {
      pct,
      message: msg,
      speed_bps: job.speed_bps,
      bytes_done: job.bytes_done,
      bytes_total: job.bytes_total,
      eta_seconds: job.eta_seconds,
    });
    return false;
  };

  // Primary path: the job's own frames (throttled server-side, terminal always
  // sent).
  const off = events.onJob((job) => {
    if (!job || job.id !== jobId) return;
    settle(job);
  });

  // Safety net for a job that finished while the socket was down: one GET every
  // 10 s instead of the old 1 s poll, and it stops as soon as the job settles.
  const timer = setInterval(async () => {
    try {
      const job = await api.getDownloadJob(jobId);
      if (job) settle(job);
    } catch {
      // Transient; the stream keeps the row alive and the next tick retries.
    }
  }, 10000);

  timers.set(taskId, { timer, off });
}
