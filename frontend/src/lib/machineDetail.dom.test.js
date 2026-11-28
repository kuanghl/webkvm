import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { mount, unmount, flushSync } from 'svelte';

/**
 * MachineDetail's Files tab — which machines are offered one — and the
 * built-in host card's Settings tab.
 *
 * The server answers the file plane for ssh records and for the built-in
 * host card (an in-process session), and refuses it for everything else.
 * A tab that appears on a refused machine is a click that lands on a 400,
 * and a tab missing from the host card is the feature not shipping, so
 * both halves of that rule are pinned here rather than trusted to the
 * route mounting cleanly. The host card is also the one machine an admin
 * can store credentials for (auto-login + test), so its Settings tab and
 * the save call it makes are pinned too.
 */
const fx = vi.hoisted(() => ({
  machine: null,
  updateMachineCalls: [],
  sftpListCalls: [],
  metricsCalls: 0,
}));

vi.mock('$lib/stores/auth.svelte.js', () => {
  const api = {
    me: () => Promise.resolve({ username: 'admin', role: 'admin' }),
    getMachine: () => Promise.resolve(fx.machine),
    // Files workspace: one listing call per directory load, recorded so a test
    // can prove the split view reuses it instead of polling again.
    machineSFTPList: (id, path) => {
      fx.sftpListCalls.push({ id, path: path || '' });
      return Promise.resolve({ path: path || '/', entries: [] });
    },
    machineSFTPSizes: () => Promise.resolve({}),
    // The Terminal tab mounts the resident monitor; count the polls so a
    // second live instance or a hidden one is visible to the test.
    getMachineMetrics: () => {
      fx.metricsCalls++;
      return Promise.resolve({});
    },
    updateMachine: (id, body) => {
      fx.updateMachineCalls.push([id, body]);
      return Promise.resolve({
        ...fx.machine,
        user: body.user,
        auth_type: body.auth_type,
        notes: body.notes,
        has_password:
          body.auth_type === 'none'
            ? false
            : body.secret?.password
              ? true
              : !!fx.machine?.has_password,
      });
    },
  };
  return {
    api: new Proxy(api, {
      get(target, prop) {
        if (prop in target) return target[prop];
        if (typeof prop !== 'string') return undefined;
        return () => Promise.resolve({});
      },
    }),
    auth: {
      user: 'admin',
      role: 'admin',
      isAdmin: () => true,
      isOperator: () => true,
      isViewer: () => false,
      canMutate: () => true,
    },
  };
});

vi.mock('$lib/router.svelte.js', () => ({
  navigate: vi.fn(),
  getRoute: () => ({ name: 'machines.detail', path: '/', params: {}, query: {} }),
}));

import MachineDetail from '../routes/MachineDetail.svelte';
import { setLocale } from '$lib/i18n.svelte.js';

const settle = async () => {
  for (let i = 0; i < 8; i++) {
    await new Promise((r) => setTimeout(r, 0));
    flushSync();
  }
};

const HOST = {
  id: 'host',
  name: 'webkvm host',
  protocol: 'local',
  host: 'localhost',
  builtin: true,
};
const SSH = {
  id: 'm-1',
  name: 'alpha',
  protocol: 'ssh',
  host: '10.0.0.1',
  port: 22,
  user: 'admin',
  host_key: 'AAAAB3NzaC1yc2E=',
};
const TELNET = {
  id: 'm-2',
  name: 'switch',
  protocol: 'telnet',
  host: '10.0.0.2',
  port: 23,
  user: 'admin',
};

let target, app;

beforeEach(() => {
  setLocale('en');
  localStorage.clear();
  fx.updateMachineCalls = [];
  fx.sftpListCalls = [];
  fx.metricsCalls = 0;
  target = document.createElement('div');
  document.body.appendChild(target);
});

afterEach(async () => {
  if (app) await unmount(app);
  target?.remove();
  app = null;
  vi.restoreAllMocks();
});

async function tabNames(machine) {
  // Two tabNames() calls in one test mount two components into the same
  // target; without unmounting, the second query would also see the first
  // machine's tabs.
  if (app) {
    await unmount(app);
    app = null;
    target.replaceChildren();
  }
  fx.machine = machine;
  app = mount(MachineDetail, { target, props: { machineId: machine.id } });
  await settle();
  return [...target.querySelectorAll('[role="tab"]')].map((t) => t.textContent.trim());
}

describe('MachineDetail Files tab', () => {
  it('offers it for the built-in host card', async () => {
    const names = await tabNames(HOST);
    expect(names).toContain('Files');
    // The card is this machine: nothing to trust, but an admin can
    // store the account the getty terminal auto-logs in with.
    expect(names).toContain('Settings');
  }, 30000);

  it('offers it for an ssh machine', async () => {
    expect(await tabNames(SSH)).toContain('Files');
  }, 30000);

  it('offers Resources to an ssh machine and not to telnet', async () => {
    const ssh = await tabNames(SSH);
    expect(ssh).toContain('Resources');
    const telnet = await tabNames(TELNET);
    expect(telnet).not.toContain('Resources');
  }, 30000);

  it('keeps it away from a telnet machine, which has no filesystem', async () => {
    const names = await tabNames(TELNET);
    expect(names).not.toContain('Files');
    expect(names).toContain('Terminal');
  }, 30000);
});

describe('MachineDetail files/terminal workspace', () => {
  const clickTab = async (label) => {
    [...target.querySelectorAll('[role="tab"]')].find((b) => b.textContent.includes(label)).click();
    await settle();
  };

  it('lists the directory once even when the split view opens', async () => {
    fx.sftpListCalls = [];
    fx.machine = SSH;
    app = mount(MachineDetail, { target, props: { machineId: SSH.id } });
    await settle();

    await clickTab('Files');
    const afterTab = fx.sftpListCalls.filter((c) => c.id === SSH.id).length;
    expect(afterTab).toBeGreaterThan(0);

    // Switching tabs remounts the workspace; the shared panes must not be
    // re-listed, or the split view would be a second poller of the same path.
    await clickTab('Terminal');
    await clickTab('Files');
    expect(fx.sftpListCalls.filter((c) => c.id === SSH.id).length).toBe(afterTab);

    // The terminal tab opens with Files resident on the left and Resources
    // below the shell. Both reuse the same workspace/monitor, so entering
    // the tab must not list the directory again.
    await clickTab('Terminal');
    expect(fx.sftpListCalls.filter((c) => c.id === SSH.id).length).toBe(afterTab);
    // Two Terminal entries in this test (the tab-switch check above), each
    // mounting the resident monitor once. What matters below is that a
    // collapsed monitor stops polling.
    expect(fx.metricsCalls).toBe(2);

    const button = (label) =>
      [...target.querySelectorAll('button')].find((b) => b.textContent.includes(label));
    const separators = () => target.querySelectorAll('[role="separator"]').length;
    expect(button('Hide files')).toBeTruthy();
    expect(button('Hide resources')).toBeTruthy();
    expect(separators()).toBe(2);

    // Resources really unmounts when collapsed (one splitter left) and the
    // hidden monitor stops polling.
    button('Hide resources').click();
    await settle();
    expect(button('Show resources')).toBeTruthy();
    expect(separators()).toBe(1);
    expect(fx.metricsCalls).toBe(2);
    button('Show resources').click();
    await settle();
    expect(separators()).toBe(2);

    // Collapsing Files persists the state and keeps the same workspace: the
    // listing is not thrown away and not fetched a second time.
    button('Hide files').click();
    await settle();
    expect(button('Show files')).toBeTruthy();
    expect(separators()).toBe(1);
    expect(JSON.parse(localStorage.getItem('webkvm.machines.terminalLayout.v1')).filesOpen).toBe(
      false
    );

    // A fresh mount restores the collapsed pane from storage.
    await unmount(app);
    app = null;
    target.replaceChildren();
    app = mount(MachineDetail, { target, props: { machineId: SSH.id } });
    await settle();
    await clickTab('Terminal');
    expect(
      [...target.querySelectorAll('button')].some((b) => b.textContent.includes('Show files'))
    ).toBe(true);
    expect(separators()).toBe(1);
    [...target.querySelectorAll('button')]
      .find((b) => b.textContent.includes('Show files'))
      .click();
    await settle();
    expect(separators()).toBe(2);
    expect(fx.sftpListCalls.filter((c) => c.id === SSH.id).length).toBe(afterTab);
  }, 30000);

  it('resizes both panes by drag and keyboard, clamped and persisted', async () => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      width: 1000,
      height: 600,
      right: 1000,
      bottom: 600,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fx.machine = SSH;
    app = mount(MachineDetail, { target, props: { machineId: SSH.id } });
    await settle();
    [...target.querySelectorAll('[role="tab"]')]
      .find((b) => b.textContent.includes('Terminal'))
      .click();
    await settle();

    const [filesHandle, resourcesHandle] = target.querySelectorAll('[role="separator"]');
    expect(filesHandle).toBeTruthy();
    expect(resourcesHandle).toBeTruthy();

    // 900/1000 = 90% would leave the shell 100px; the drag stops at 60%.
    filesHandle.dispatchEvent(
      new window.MouseEvent('pointerdown', { bubbles: true, clientX: 320 })
    );
    window.dispatchEvent(new window.MouseEvent('pointermove', { bubbles: true, clientX: 900 }));
    flushSync();
    expect(filesHandle.getAttribute('aria-valuenow')).toBe('60');
    window.dispatchEvent(new window.MouseEvent('pointerup', { bubbles: true }));
    expect(JSON.parse(localStorage.getItem('webkvm.machines.terminalLayout.v1')).filesPct).toBe(60);

    // Arrow keys move 2% (Shift 5%) and persist as well.
    filesHandle.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }));
    flushSync();
    expect(filesHandle.getAttribute('aria-valuenow')).toBe('58');

    // Resources: the bottom pane is (bottom - clientY) / height.
    resourcesHandle.dispatchEvent(
      new window.MouseEvent('pointerdown', { bubbles: true, clientY: 100 })
    );
    window.dispatchEvent(new window.MouseEvent('pointermove', { bubbles: true, clientY: 300 }));
    flushSync();
    expect(resourcesHandle.getAttribute('aria-valuenow')).toBe('50');
    window.dispatchEvent(new window.MouseEvent('pointerup', { bubbles: true }));
    expect(JSON.parse(localStorage.getItem('webkvm.machines.terminalLayout.v1')).resourcesPct).toBe(
      50
    );
  }, 30000);

  it('offers no Resources pane on the host card and no panes on telnet', async () => {
    fx.machine = HOST;
    app = mount(MachineDetail, { target, props: { machineId: 'host' } });
    await settle();
    [...target.querySelectorAll('[role="tab"]')]
      .find((b) => b.textContent.includes('Terminal'))
      .click();
    await settle();
    const labels = [...target.querySelectorAll('button')].map((b) => b.textContent);
    expect(labels.some((x) => x.includes('Hide files'))).toBe(true);
    expect(labels.some((x) => x.includes('Hide resources'))).toBe(false);

    await unmount(app);
    app = null;
    target.replaceChildren();
    fx.machine = TELNET;
    app = mount(MachineDetail, { target, props: { machineId: TELNET.id } });
    await settle();
    [...target.querySelectorAll('[role="tab"]')]
      .find((b) => b.textContent.includes('Terminal'))
      .click();
    await settle();
    const telnetLabels = [...target.querySelectorAll('button')].map((b) => b.textContent);
    expect(telnetLabels.some((x) => x.includes('Hide files'))).toBe(false);
    expect(telnetLabels.some((x) => x.includes('Hide resources'))).toBe(false);
    expect(target.querySelectorAll('[role="separator"]').length).toBe(0);
  }, 30000);
});

describe('MachineDetail host card settings', () => {
  it('saves the stored account and password through updateMachine', async () => {
    fx.machine = { ...HOST, user: 'khl', auth_type: 'password', has_password: true };
    app = mount(MachineDetail, { target, props: { machineId: 'host' } });
    await settle();

    [...target.querySelectorAll('[role="tab"]')]
      .find((x) => x.textContent.trim() === 'Settings')
      .click();
    await settle();

    const user = target.querySelector('#md-host-user');
    const pass = target.querySelector('#md-host-password');
    expect(user).toBeTruthy();
    expect(pass).toBeTruthy();
    user.value = 'khl';
    user.dispatchEvent(new Event('input', { bubbles: true }));
    pass.value = 'hunter2';
    pass.dispatchEvent(new Event('input', { bubbles: true }));

    [...target.querySelectorAll('button')]
      .find((b) => b.textContent.trim() === 'Save changes')
      .click();
    await settle();

    expect(fx.updateMachineCalls).toHaveLength(1);
    const [id, body] = fx.updateMachineCalls[0];
    expect(id).toBe('host');
    expect(body).toMatchObject({
      user: 'khl',
      auth_type: 'password',
      secret: { password: 'hunter2' },
    });
  }, 30000);

  it('sends an empty secret when the password is left blank (keep)', async () => {
    fx.machine = { ...HOST, user: 'khl', auth_type: 'password', has_password: true };
    app = mount(MachineDetail, { target, props: { machineId: 'host' } });
    await settle();

    [...target.querySelectorAll('[role="tab"]')]
      .find((x) => x.textContent.trim() === 'Settings')
      .click();
    await settle();

    // The form comes up with the user pre-filled and a blank password;
    // saving without typing a new one must mean "keep the current one".
    expect(target.querySelector('#md-host-user').value).toBe('khl');
    expect(target.querySelector('#md-host-password').value).toBe('');

    [...target.querySelectorAll('button')]
      .find((b) => b.textContent.trim() === 'Save changes')
      .click();
    await settle();

    expect(fx.updateMachineCalls).toHaveLength(1);
    expect(fx.updateMachineCalls[0][1].secret).toEqual({});
  }, 30000);
});
