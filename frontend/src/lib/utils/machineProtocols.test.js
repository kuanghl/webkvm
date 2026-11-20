import { describe, it, expect } from 'vitest';
import {
  CREATABLE_PROTOCOLS,
  PROTOCOLS,
  PROTOCOL_VALUES,
  carriesFiles,
  defaultPortFor,
  protocolIcon,
  protocolLabel,
  targetLabel,
  zmodemSupported,
} from './machineProtocols.js';

describe('carriesFiles', () => {
  it('matches the server: ssh machines and the host card, nothing else', () => {
    expect(carriesFiles({ protocol: 'ssh' })).toBe(true);
    expect(carriesFiles({ protocol: 'local', builtin: true })).toBe(true);
    for (const p of ['telnet', 'serial', 'mosh']) {
      expect(carriesFiles({ protocol: p })).toBe(false);
    }
    // A local record nobody registered is not the host card, and a
    // builtin telnet/serial is not something the server will ever dial.
    expect(carriesFiles({ protocol: 'local' })).toBe(false);
    expect(carriesFiles({ protocol: 'serial', builtin: true })).toBe(false);
    expect(carriesFiles(null)).toBe(false);
    expect(carriesFiles({})).toBe(false);
  });

  it('is the filter the picker and the tab share', () => {
    const rows = [
      { id: 'a', protocol: 'ssh' },
      { id: 'b', protocol: 'telnet' },
      { id: 'host', protocol: 'local', builtin: true },
    ];
    expect(rows.filter(carriesFiles).map((r) => r.id)).toEqual(['a', 'host']);
  });
});

describe('registry shape', () => {
  it('lists every protocol exactly once and keeps local out of the forms', () => {
    expect(PROTOCOL_VALUES.length).toBe(new Set(PROTOCOL_VALUES).size);
    for (const p of PROTOCOL_VALUES) {
      expect(PROTOCOLS[p]).toBeTruthy();
      expect(typeof PROTOCOLS[p].labelKey).toBe('string');
    }
    expect(CREATABLE_PROTOCOLS).toEqual(['ssh', 'telnet', 'serial', 'mosh']);
    expect(CREATABLE_PROTOCOLS).not.toContain('local');
  });
});

describe('defaultPortFor', () => {
  it('answers the port (or baud) as a string, empty for portless protocols', () => {
    expect(defaultPortFor('ssh')).toBe('22');
    expect(defaultPortFor('telnet')).toBe('23');
    expect(defaultPortFor('mosh')).toBe('6000');
    expect(defaultPortFor('serial')).toBe('115200');
    expect(defaultPortFor('local')).toBe('');
    expect(defaultPortFor('ftp')).toBe('');
  });
});

describe('zmodemSupported', () => {
  it('is true only where the console can run ZMODEM', () => {
    expect(zmodemSupported('telnet')).toBe(true);
    expect(zmodemSupported('serial')).toBe(true);
    for (const p of ['ssh', 'mosh', 'local', 'ftp']) {
      expect(zmodemSupported(p)).toBe(false);
    }
  });
});

describe('protocolLabel', () => {
  it('resolves through the locale function and falls back to the raw name', () => {
    const t = (key) => key; // identity: pin the keys the registry claims
    expect(protocolLabel('ssh', t)).toBe('machines.protocolSsh');
    expect(protocolLabel('serial', t)).toBe('machines.protocolSerial');
    expect(protocolLabel('ftp', t)).toBe('ftp');
  });
});

describe('protocolIcon', () => {
  it('has an icon for every protocol and falls back for unknowns', () => {
    for (const p of PROTOCOL_VALUES) {
      expect(protocolIcon(p)).toBeTruthy();
    }
    expect(protocolIcon('ftp', 'fallback')).toBe('fallback');
  });
});

describe('targetLabel', () => {
  it('shows host:port, the bare device path for serial, and nothing for nothing', () => {
    expect(targetLabel({ protocol: 'ssh', host: '10.0.0.5', port: '22' })).toBe('10.0.0.5:22');
    expect(targetLabel({ protocol: 'ssh', host: '10.0.0.5' })).toBe('10.0.0.5');
    expect(targetLabel({ protocol: 'serial', host: '/dev/ttyUSB0' })).toBe('/dev/ttyUSB0');
    expect(targetLabel(null)).toBe('');
  });
});
