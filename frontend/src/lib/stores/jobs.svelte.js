// jobs.svelte.js — the one subscriber that turns backend job events into
// task-drawer rows.
//
// Before this, every page that cared (Backup, Storage → ISOs, Image Hub, and
// VmList's appliance deploy) ran its own 1-2 s poller, and the only "global"
// poller lived in TaskCenter.svelte — a component that was never mounted
// anywhere. The visible effect was that a clone, snapshot or appliance deploy
// disappeared from the drawer as soon as the page that started it unmounted,
// while the backend job kept running.
//
// The backend now publishes `job` (the shared DownloadJob table) and
// `backup.job` (the backup runner's store) frames on the existing SSE stream,
// owner-filtered server-side. One subscription here replaces all of it.
import { events } from './events.svelte.js';
import { api } from './auth.svelte.js';
import { t } from '../i18n.svelte.js';
import { localizedApiErrorMessage } from '../apiErrors.js';
import { upsertTask, finishTask } from './tasks.svelte.js';

const isTerminal = (status) =>
  status === 'done' || status === 'completed' || status === 'success' || status === 'error';

/** Title/kind for an async backend job, from its `name` prefix. */
function describeAsyncJob(job) {
  let title = job.name || t('taskCenter.backgroundDefault');
  let kind = 'general';
  if (title.startsWith('clone:')) {
    kind = 'clone';
    title = t('taskCenter.cloningVM', { name: title.slice(6) });
  } else if (title.startsWith('batch-clone:')) {
    kind = 'clone';
    title = t('taskCenter.batchCloning', { name: title.slice(12) });
  } else if (title.startsWith('snapshot:')) {
    kind = 'snapshot';
    title = t('taskCenter.creatingSnapshot', { name: title.slice(9) });
  } else if (title.startsWith('move ')) {
    kind = 'storage';
    title = t('taskCenter.movingDisk', { name: title.slice(5) });
  }
  return { title, kind };
}

/** Maps one DownloadJob frame (REST shape) onto the task store. */
export function applyJobEvent(job) {
  if (!job || !job.id) return;
  const id = 'async:' + job.id;
  const pct = Math.min(100, Math.max(0, Math.round(job.progress || 0)));

  if (job.status === 'error') {
    finishTask(
      id,
      'error',
      localizedApiErrorMessage(
        { code: job.error_code, error: job.error || job.message },
        t('taskCenter.errorDefault')
      ),
      pct
    );
    return;
  }
  if (isTerminal(job.status)) {
    finishTask(id, 'success', job.message || t('taskCenter.successDefault'), 100);
    return;
  }
  const { title, kind } = describeAsyncJob(job);
  upsertTask({
    id,
    kind,
    title,
    pct,
    stage: job.stage || '',
    message:
      job.message || (job.status === 'queued' ? t('taskCenter.queuedMessage') : `${pct}%`),
    status: 'running',
  });
}

/** Maps one backupstore.Job frame onto the task store. */
export function applyBackupJobEvent(job) {
  if (!job || !job.id) return;
  const id = 'job:' + job.id;
  const pct = Math.min(100, Math.max(0, Math.round(job.progress || 0)));

  if (job.status === 'error') {
    finishTask(id, 'error', job.error || job.message || t('taskCenter.errorDefault'), pct);
    return;
  }
  if (isTerminal(job.status)) {
    finishTask(
      id,
      'success',
      job.destination
        ? t('taskCenter.extractedTo', { dest: job.destination })
        : job.message || t('taskCenter.successDefault'),
      100
    );
    return;
  }
  upsertTask({
    id,
    kind: job.vm_id ? 'restore' : 'backup',
    title: job.vm_name || job.target_id || t('taskCenter.backupDefault'),
    pct,
    stage: job.stage || '',
    stage_vars: job.stage_vars || {},
    message: job.message || `${pct}%`,
    status: 'running',
    target_id: job.target_id || '',
  });
}

/**
 * Re-reads the in-flight jobs. The hub never replays what the socket missed, so
 * this runs on every (re)open: a job started while the page was disconnected
 * still shows up. Finished jobs are not replayed — the drawer is about live
 * work, and re-seeding history on every reconnect would be noise.
 */
async function resync() {
  const [jobs, backups] = await Promise.allSettled([api.listJobs(), api.listBackupJobs()]);
  if (jobs.status === 'fulfilled' && Array.isArray(jobs.value?.jobs)) {
    for (const j of jobs.value.jobs) if (!isTerminal(j.status)) applyJobEvent(j);
  }
  if (backups.status === 'fulfilled' && Array.isArray(backups.value?.jobs)) {
    for (const j of backups.value.jobs) if (!isTerminal(j.status)) applyBackupJobEvent(j);
  }
}

let started = false;

/**
 * Starts the single job→task bridge. Called once from App.svelte; idempotent so
 * a hot reload or a second call cannot duplicate subscriptions.
 */
export function initJobSync() {
  if (started) return;
  started = true;
  events.onJob(applyJobEvent);
  events.onBackupJob(applyBackupJobEvent);
  events.onOpen(resync);
}
