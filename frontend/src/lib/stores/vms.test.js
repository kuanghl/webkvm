import { describe, it, expect, vi, beforeEach } from 'vitest';

// The store reads the signed-in user to key its cache, so the mock has to
// expose a mutable `auth.user`.
const h = vi.hoisted(() => {
  const state = { user: 'alice', calls: 0, pending: null, payload: [] };
  return {
    state,
    api: {
      listVMs: () => {
        state.calls += 1;
        if (state.pending) return state.pending;
        return Promise.resolve(state.payload);
      },
    },
    auth: {
      get user() {
        return state.user;
      },
    },
  };
});

vi.mock('./auth.svelte.js', () => ({ api: h.api, auth: h.auth }));
vi.mock('./events.svelte.js', () => ({
  events: {
    onVmState: () => () => {},
    onVmRemoved: () => () => {},
    onOpen: () => () => {},
  },
}));

import { fleet } from './vms.svelte.js';

const vm = (id) => ({ id, name: id, state: 'running' });

describe('fleet cache', () => {
  beforeEach(() => {
    fleet.reset();
    h.state.calls = 0;
    h.state.pending = null;
    h.state.payload = [vm('a')];
    h.state.user = 'alice';
  });

  it('loads once and then serves the cached listing', async () => {
    const first = await fleet.load();
    const second = await fleet.load();
    expect(first).toEqual(h.state.payload);
    expect(second).toBe(first);
    expect(h.state.calls).toBe(1);
  });

  it('force bypasses the freshness window', async () => {
    await fleet.load();
    await fleet.load({ force: true });
    expect(h.state.calls).toBe(2);
  });

  it('dedupes concurrent loads (single-flight)', async () => {
    let release;
    h.state.pending = new Promise((resolve) => {
      release = () => resolve([vm('b')]);
    });
    const a = fleet.load({ force: true });
    const b = fleet.load({ force: true });
    release();
    const [ra, rb] = await Promise.all([a, b]);
    expect(h.state.calls).toBe(1);
    expect(ra).toBe(rb);
    expect(ra[0].id).toBe('b');
  });

  it('set() publishes a listing another view fetched', () => {
    fleet.set([vm('x'), vm('y')]);
    expect(fleet.vms.map((v) => v.id)).toEqual(['x', 'y']);
    expect(fleet.loaded).toBe(true);
  });

  it('drops the cache when the signed-in user changes', async () => {
    await fleet.load();
    h.state.user = 'bob';
    h.state.payload = [vm('z')];
    const list = await fleet.load();
    expect(h.state.calls).toBe(2);
    expect(list.map((v) => v.id)).toEqual(['z']);
  });

  // Regression: the store referenced auth.user without importing auth, which
  // threw a ReferenceError the first time load() actually ran (VmList only
  // switched to the store afterwards, so no test had exercised it).
  it('resolves and never throws while the session is valid', async () => {
    await expect(fleet.load({ force: true })).resolves.toBeTruthy();
  });

  it('ignores a response that arrives after the account changed', async () => {
    let release;
    h.state.pending = new Promise((resolve) => {
      release = () => resolve([vm('old-account')]);
    });
    const inflight = fleet.load({ force: true });
    h.state.user = 'bob';
    release();
    await inflight;
    expect(fleet.vms).toEqual([]);
  });

  it('reset() clears everything', async () => {
    await fleet.load();
    fleet.reset();
    expect(fleet.vms).toEqual([]);
    expect(fleet.loaded).toBe(false);
  });
});
