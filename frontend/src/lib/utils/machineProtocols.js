/**
 * machineProtocols.js — the one registry of machine protocols.
 *
 * A protocol is the machine's dial plane: how the terminal reaches it,
 * whether the Files tab can list anything on it, and whether ZMODEM runs
 * over it. The same protocol names used to be locked in lockstep across
 * the icon maps, label maps, default ports and switch handlers of the
 * list / detail / create routes, the file pane and the terminal panel —
 * a sixth protocol meant fixing every copy by hand. The registry is the
 * only place the client knows the protocol names; the server is the only
 * place that knows how to dial them.
 */
import { Cable, Monitor, Server, Terminal, Wifi } from '@lucide/svelte';

export const PROTOCOLS = {
  ssh: {
    icon: Server,
    labelKey: 'machines.protocolSsh',
    defaultPort: 22,
    creatable: true,
    files: true,
  },
  telnet: {
    icon: Terminal,
    labelKey: 'machines.protocolTelnet',
    defaultPort: 23,
    creatable: true,
    files: false,
    zmodem: true,
  },
  serial: {
    icon: Cable,
    labelKey: 'machines.protocolSerial',
    defaultPort: 115200,
    creatable: true,
    files: false,
    zmodem: true,
  },
  mosh: {
    icon: Wifi,
    labelKey: 'machines.protocolMosh',
    defaultPort: 6000,
    creatable: true,
    files: false,
  },
  // The built-in host card: in-process, never dialed, never creatable.
  local: {
    icon: Monitor,
    labelKey: 'machines.protocolLocal',
    defaultPort: null,
    creatable: false,
    files: true,
  },
};

/** Every protocol name, registry order. */
export const PROTOCOL_VALUES = Object.keys(PROTOCOLS);

/** The protocols the create/detail forms offer (no host card). */
export const CREATABLE_PROTOCOLS = PROTOCOL_VALUES.filter(
  (p) => PROTOCOLS[p].creatable
);

export function protocolIcon(p, fallback = null) {
  return PROTOCOLS[p]?.icon ?? fallback;
}

/** i18n label; an unknown protocol falls back to the raw name. */
export function protocolLabel(p, t) {
  const r = PROTOCOLS[p];
  return r ? t(r.labelKey) : p;
}

/** Default port (or baud) as a string, '' for portless protocols. */
export function defaultPortFor(p) {
  const d = PROTOCOLS[p]?.defaultPort;
  return d == null ? '' : String(d);
}

/** ZMODEM runs over telnet and serial consoles, nothing else. */
export function zmodemSupported(p) {
  return PROTOCOLS[p]?.zmodem === true;
}

/**
 * Whether a machine record has a browsable filesystem.
 *
 * Client half of `Machine.CarriesFiles()` on the server: ssh machines
 * answer over SFTP, the built-in host card over an in-process session,
 * nothing else has a plane to list. Both halves have to agree, or a tab
 * opens on a route that answers 400.
 */
export function carriesFiles(m) {
  return !!m && (m.protocol === 'ssh' || (m.builtin === true && m.protocol === 'local'));
}

/** host:port — or the bare device path for serial. */
export function targetLabel(m) {
  if (!m) return '';
  if (m.protocol === 'serial') return m.host;
  return m.port ? `${m.host}:${m.port}` : m.host;
}
