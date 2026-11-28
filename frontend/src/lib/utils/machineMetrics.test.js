import { describe, it, expect } from 'vitest';
import { POLL_OPTIONS, DEFAULT_POLL_MS, parsePollMs } from './machineMetrics.js';
import { formatUptime, seriesPoints, pctLabel } from './machineMetrics.js';

describe('formatUptime', () => {
  it('renders days and hours', () => {
    expect(formatUptime(3 * 86400 + 4 * 3600 + 59)).toBe('3d 4h');
  });
  it('drops a zero hour part', () => {
    expect(formatUptime(2 * 86400 + 60)).toBe('2d');
  });
  it('renders hours and minutes', () => {
    expect(formatUptime(5 * 3600 + 12 * 60)).toBe('5h 12m');
  });
  it('renders minutes alone', () => {
    expect(formatUptime(7 * 60 + 30)).toBe('7m');
  });
  it('handles sub-minute and garbage input', () => {
    expect(formatUptime(30)).toBe('<1m');
    expect(formatUptime(-5)).toBe('<1m');
    expect(formatUptime('nope')).toBe('<1m');
  });
});

describe('seriesPoints', () => {
  it('maps a numeric key and drops non-finite samples', () => {
    expect(
      seriesPoints([{ cpu_percent: 10 }, { cpu_percent: 20.5 }, {}, null], 'cpu_percent')
    ).toEqual([{ v: 10 }, { v: 20.5 }]);
  });
  it('is empty for a missing history', () => {
    expect(seriesPoints(null, 'x')).toEqual([]);
  });
});

describe('pctLabel', () => {
  it('rounds and clamps', () => {
    expect(pctLabel(12.6)).toBe(13);
    expect(pctLabel(-3)).toBe(0);
    expect(pctLabel(140)).toBe(100);
    expect(pctLabel(undefined)).toBe(0);
  });
});

describe('parsePollMs', () => {
  it('accepts every offered interval', () => {
    for (const ms of POLL_OPTIONS) {
      expect(parsePollMs(String(ms))).toBe(ms);
    }
  });

  it('falls back to 5 s for a missing or foreign value', () => {
    expect(parsePollMs(null)).toBe(DEFAULT_POLL_MS);
    expect(parsePollMs('')).toBe(DEFAULT_POLL_MS);
    expect(parsePollMs('abc')).toBe(DEFAULT_POLL_MS);
    expect(parsePollMs('1234')).toBe(DEFAULT_POLL_MS);
    expect(parsePollMs(-1)).toBe(DEFAULT_POLL_MS);
  });
});
