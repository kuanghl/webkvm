import { describe, it, expect } from 'vitest';
import {
  pickDefaultSelection,
  pruneSelection,
  parseStoredSelection,
} from './multiViewSelection.js';

const vm = (id, state = 'shutoff') => ({ id, state });
const fleet = (n, state = 'shutoff') =>
  Array.from({ length: n }, (_, i) => vm(`vm-${i + 1}`, state));

describe('pickDefaultSelection', () => {
  it('shows the whole fleet when nothing is running (7 VMs -> 7 stations)', () => {
    // Regression: this used to be `vms.slice(0, 4)`, so a 7-VM host opened on 4
    // tiles and the extra ones were unreachable from the wall.
    expect(pickDefaultSelection(fleet(7))).toHaveLength(7);
  });

  it('shows every running VM, with no 8-station cap', () => {
    expect(pickDefaultSelection(fleet(12, 'running'))).toHaveLength(12);
  });

  it('prefers the running subset when the fleet is mixed', () => {
    const vms = [vm('a', 'running'), vm('b', 'shutoff'), vm('c', 'running')];
    expect(pickDefaultSelection(vms)).toEqual(['a', 'c']);
  });

  it('is empty for an empty or missing fleet', () => {
    expect(pickDefaultSelection([])).toEqual([]);
    expect(pickDefaultSelection(null)).toEqual([]);
  });
});

describe('pruneSelection', () => {
  it('keeps the operator order and drops ids that no longer exist', () => {
    const vms = [vm('a'), vm('b'), vm('c')];
    expect(pruneSelection(['c', 'gone', 'a'], vms)).toEqual(['c', 'a']);
  });

  it('returns the input untouched when everything still exists', () => {
    const vms = [vm('a'), vm('b')];
    expect(pruneSelection(['b', 'a'], vms)).toEqual(['b', 'a']);
  });

  it('is empty for empty or non-array input', () => {
    expect(pruneSelection([], [vm('a')])).toEqual([]);
    expect(pruneSelection(undefined, [vm('a')])).toEqual([]);
  });
});

describe('parseStoredSelection', () => {
  it('decodes a stored id list', () => {
    expect(parseStoredSelection('["a","b"]')).toEqual(['a', 'b']);
  });

  it('drops non-string entries and non-arrays', () => {
    expect(parseStoredSelection('["a",2,null]')).toEqual(['a']);
    expect(parseStoredSelection('{"a":1}')).toEqual([]);
  });

  it('survives corrupt storage', () => {
    expect(parseStoredSelection('not json')).toEqual([]);
    expect(parseStoredSelection(null)).toEqual([]);
  });
});
