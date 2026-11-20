import { describe, it, expect } from 'vitest';
import { HOSTKEY_CHALLENGED, hostKeyOf } from './hostKey.js';

describe('hostKeyOf', () => {
  it('parses a 200 test-endpoint body', () => {
    const hk = hostKeyOf(
      { status: 'hostkey_untrusted', fingerprint: 'SHA256:aaa', pinned: 'SHA256:old' },
      'SHA256:record'
    );
    expect(hk).toEqual({
      kind: 'hostkey_untrusted',
      changed: false,
      presented: 'SHA256:aaa',
      pinned: 'SHA256:old',
    });
  });

  it('parses a thrown ApiError (409 SFTP dial) whose data carries the body', () => {
    const e = {
      status: 409,
      data: { error: 'hostkey_changed', status: 'hostkey_changed', fingerprint: 'SHA256:bbb' },
    };
    const hk = hostKeyOf(e, 'SHA256:record');
    expect(hk.changed).toBe(true);
    expect(hk.presented).toBe('SHA256:bbb');
    // The body omits the pinned key: the record's own host_key stands in.
    expect(hk.pinned).toBe('SHA256:record');
  });

  it('accepts both body spellings of the status field', () => {
    expect(hostKeyOf({ status: 'hostkey_untrusted', fingerprint: 'f' })).not.toBeNull();
    expect(hostKeyOf({ data: { error: 'hostkey_changed', fingerprint: 'f' } })).not.toBeNull();
  });

  it('returns null for every other failure shape', () => {
    expect(hostKeyOf({ status: 'connected', latency_ms: 4 })).toBeNull();
    expect(hostKeyOf({ status: 'auth_failed' })).toBeNull();
    expect(hostKeyOf({ data: { error: 'password is wrong' } })).toBeNull();
    expect(hostKeyOf(new Error('network down'))).toBeNull();
    expect(hostKeyOf(null)).toBeNull();
    expect(hostKeyOf(undefined)).toBeNull();
  });

  it('keeps the challenged vocabulary in one constant', () => {
    expect([...HOSTKEY_CHALLENGED].sort()).toEqual(['hostkey_changed', 'hostkey_untrusted']);
  });
});
