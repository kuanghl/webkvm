import { describe, it, expect, beforeEach, vi } from 'vitest';

vi.mock('$lib/stores/auth.svelte.js', () => ({ api: {} }));
vi.mock('$lib/stores/events.svelte.js', () => ({
  events: { onJob: vi.fn(), onBackupJob: vi.fn(), onOpen: vi.fn() },
}));

import { applyJobEvent, applyBackupJobEvent } from './jobs.svelte.js';
import { tasks } from './tasks.svelte.js';

const find = (id) => tasks.find((t) => t.id === id);

describe('jobs store: SSE job frames -> task rows', () => {
  beforeEach(() => {
    tasks.splice(0, tasks.length);
  });

  it('turns a running async job into a live task row', () => {
    applyJobEvent({ id: 'j1', name: 'clone:web01', status: 'running', progress: 42.6 });
    const t = find('async:j1');
    expect(t).toBeTruthy();
    expect(t.kind).toBe('clone');
    expect(t.pct).toBe(43);
    expect(t.status).toBe('running');
  });

  it('keeps one row per job id across progress frames', () => {
    applyJobEvent({ id: 'j2', name: 'snapshot:db', status: 'running', progress: 10 });
    applyJobEvent({ id: 'j2', name: 'snapshot:db', status: 'running', progress: 70 });
    const rows = tasks.filter((t) => t.id === 'async:j2');
    expect(rows).toHaveLength(1);
    expect(rows[0].pct).toBe(70);
    expect(rows[0].kind).toBe('snapshot');
  });

  it('finishes the row when the job completes', () => {
    applyJobEvent({ id: 'j3', name: 'clone:web01', status: 'running', progress: 5 });
    applyJobEvent({ id: 'j3', name: 'clone:web01', status: 'done', progress: 100 });
    const t = find('async:j3');
    expect(t.status).toBe('success');
    expect(t.pct).toBe(100);
  });

  it('marks the row as failed with the job error', () => {
    applyJobEvent({ id: 'j4', name: 'clone:web01', status: 'running', progress: 5 });
    applyJobEvent({
      id: 'j4',
      name: 'clone:web01',
      status: 'error',
      error: 'pool is full',
      progress: 5,
    });
    const t = find('async:j4');
    expect(t.status).toBe('error');
    expect(t.message).toContain('pool is full');
  });

  it('maps a backup job and a restore job to different kinds', () => {
    applyBackupJobEvent({
      id: 'b1',
      status: 'running',
      progress: 30,
      target_id: 'nas',
    });
    applyBackupJobEvent({
      id: 'r1',
      status: 'running',
      progress: 10,
      vm_id: 'vm-1',
      vm_name: 'web01',
    });
    expect(find('job:b1').kind).toBe('backup');
    expect(find('job:b1').title).toBe('nas');
    expect(find('job:r1').kind).toBe('restore');
    expect(find('job:r1').title).toBe('web01');
  });

  it('finishes a backup row on success', () => {
    applyBackupJobEvent({ id: 'b2', status: 'running', progress: 90, target_id: 'nas' });
    applyBackupJobEvent({ id: 'b2', status: 'success', progress: 100, target_id: 'nas' });
    expect(find('job:b2').status).toBe('success');
  });

  it('ignores malformed frames instead of throwing', () => {
    expect(() => applyJobEvent(null)).not.toThrow();
    expect(() => applyBackupJobEvent({})).not.toThrow();
  });
});
