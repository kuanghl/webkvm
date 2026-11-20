import { describe, it, expect, vi, afterEach } from 'vitest';
import {
  JOB_STATUS,
  isTerminalStatus,
  jobFileCount,
  parseTransferRow,
} from './jobContract.js';

describe('isTerminalStatus', () => {
  it('recognises finished statuses', () => {
    expect(['done', 'error', 'canceled'].map(isTerminalStatus)).toEqual([true, true, true]);
    expect(isTerminalStatus('running')).toBe(false);
    // A paused job still holds its lease: it is not finished.
    expect(isTerminalStatus('paused')).toBe(false);
    expect(isTerminalStatus(undefined)).toBe(false);
  });
});

describe('JOB_STATUS', () => {
  it('is the complete wire vocabulary', () => {
    expect(Object.values(JOB_STATUS).sort()).toEqual(
      ['canceled', 'done', 'error', 'paused', 'running'].sort()
    );
  });
});

describe('parseTransferRow', () => {
  it('keys a progress frame under its job_id', () => {
    const row = parseTransferRow({ job_id: 'j1', status: 'running' });
    expect(row.id).toBe('j1');
    expect(row.status).toBe('running');
  });

  it('keeps a snapshot id and its extra keys', () => {
    const row = parseTransferRow({ id: 'j2', status: 'done', error: '' });
    expect(row.id).toBe('j2');
    expect(row.error).toBe('');
  });

  it('drops a row that carries neither id nor job_id', () => {
    expect(parseTransferRow({ status: 'running' })).toBeNull();
    expect(parseTransferRow(null)).toBeNull();
    expect(parseTransferRow(undefined)).toBeNull();
  });
});

describe('status drift signal', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('warns once per unknown status value, not once per frame', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    // Two distinct values: one error each, even though the second value
    // arrives in three frames.
    parseTransferRow({ id: 'a', status: 'frozen' });
    parseTransferRow({ id: 'b', status: 'stale' });
    parseTransferRow({ id: 'c', status: 'stale' });
    parseTransferRow({ id: 'd', status: 'stale' });
    expect(spy).toHaveBeenCalledTimes(2);
    expect(spy.mock.calls[0][0]).toContain('frozen');
    expect(spy.mock.calls[1][0]).toContain('stale');
  });

  it('stays silent for every known status and for frames without one', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    for (const status of Object.values(JOB_STATUS)) {
      parseTransferRow({ id: 'x', status });
    }
    parseTransferRow({ id: 'y' });
    expect(spy).not.toHaveBeenCalled();
  });
});

describe('jobFileCount', () => {
  it('treats a single-file job as one file', () => {
    expect(jobFileCount({ files_done: 4, files_total: 20 })).toEqual({ done: 4, total: 20 });
    expect(jobFileCount({ files_done: 0 })).toEqual({ done: 0, total: 1 });
  });
});
