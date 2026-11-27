import { describe, it, expect, vi, beforeEach } from 'vitest';

// The store only needs pane identity and dispose; the real model pulls the API
// client and the host-key helpers, which are irrelevant here.
vi.mock('$lib/components/machine/files/paneModel.svelte.js', () => ({
  Pane: class {
    constructor(opts = {}) {
      this.side = opts.side;
      this.disposed = false;
    }
    dispose() {
      this.disposed = true;
    }
  },
}));

import {
  workspaceFor,
  releaseWorkspace,
  workspaceCount,
  resetWorkspaces,
} from './machineFiles.svelte.js';

describe('machine files workspace store', () => {
  beforeEach(() => resetWorkspaces());

  it('returns the same panes for the same machine', () => {
    const a = workspaceFor('m1');
    const b = workspaceFor('m1');
    expect(b).toBe(a);
    expect(b.left).toBe(a.left);
    expect(b.right).toBe(a.right);
  });

  it('keeps the split/focus state with the workspace', () => {
    const a = workspaceFor('m1');
    a.transfer = true;
    a.focus = 'right';
    expect(workspaceFor('m1').transfer).toBe(true);
    expect(workspaceFor('m1').focus).toBe('right');
  });

  it('gives each machine its own panes', () => {
    const a = workspaceFor('m1');
    const b = workspaceFor('m2');
    expect(b.left).not.toBe(a.left);
  });

  it('evicts the least recently used workspace beyond the cap', () => {
    const oldest = workspaceFor('m1'); // becomes the LRU entry
    for (let i = 2; i <= 8; i++) workspaceFor(`m${i}`); // 8 total
    expect(workspaceCount()).toBe(8);

    workspaceFor('m9'); // pushes past the cap
    expect(workspaceCount()).toBe(8);
    expect(oldest.left.disposed).toBe(true);
    // Asking for it again starts a fresh workspace.
    expect(workspaceFor('m1')).not.toBe(oldest);
  });

  it('release drops the panes and a later call starts clean', () => {
    const a = workspaceFor('m1');
    a.ready = true;
    releaseWorkspace('m1');
    expect(workspaceCount()).toBe(0);
    expect(a.left.disposed).toBe(true);
    const b = workspaceFor('m1');
    expect(b).not.toBe(a);
    expect(b.ready).toBe(false);
  });
});
