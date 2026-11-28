import { describe, it, expect } from 'vitest';
import {
  DEFAULT_PCT,
  FILES_MAX,
  FILES_MIN,
  RES_MAX,
  RES_MIN,
  normalizeTerminalLayout,
  parseTerminalLayout,
  serializeTerminalLayout,
} from './terminalLayout.js';

describe('normalizeTerminalLayout', () => {
  it('opens both panes by default', () => {
    expect(normalizeTerminalLayout(null)).toEqual({
      filesOpen: true,
      resourcesOpen: true,
      filesPct: DEFAULT_PCT,
      resourcesPct: DEFAULT_PCT,
    });
  });

  it('clamps stored percentages into their ranges', () => {
    const layout = normalizeTerminalLayout({ filesPct: 999, resourcesPct: 1 });
    expect(layout.filesPct).toBe(FILES_MAX);
    expect(layout.resourcesPct).toBe(RES_MIN);
    expect(normalizeTerminalLayout({ filesPct: 1 }).filesPct).toBe(FILES_MIN);
    expect(normalizeTerminalLayout({ resourcesPct: 999 }).resourcesPct).toBe(RES_MAX);
  });

  it('ignores a non-numeric percentage instead of clamping to zero', () => {
    expect(normalizeTerminalLayout({ filesPct: '50' }).filesPct).toBe(DEFAULT_PCT);
  });

  it('keeps an explicit closed pane closed', () => {
    const layout = normalizeTerminalLayout({ filesOpen: false, resourcesOpen: false });
    expect(layout.filesOpen).toBe(false);
    expect(layout.resourcesOpen).toBe(false);
  });
});

describe('parse/serialize round-trip', () => {
  it('restores what save wrote', () => {
    const saved = serializeTerminalLayout({
      filesOpen: false,
      resourcesOpen: true,
      filesPct: 41.4,
      resourcesPct: 27.6,
    });
    expect(parseTerminalLayout(saved)).toEqual({
      filesOpen: false,
      resourcesOpen: true,
      filesPct: 41,
      resourcesPct: 28,
    });
  });

  it('falls back to defaults for a corrupt entry', () => {
    expect(parseTerminalLayout('{not json')).toEqual(normalizeTerminalLayout(null));
    expect(parseTerminalLayout(null)).toEqual(normalizeTerminalLayout(null));
  });
});
