<script>
  /**
   * MachinesList — SSH Machines catalog (VM Machines style).
   *
   * Cards for named remote hosts reachable over SSH / Telnet / a serial
   * link. The "awaiting trust" count + per-machine host-key badge drive the
   * accept-and-pin flow: until the operator pins the presented host key
   * (via Test connection), the terminal and file browser refuse to open.
   *
   * Toolbar-first like the VM list: one row of view toggle + search, one
   * row of protocol chips, then either concise cards or a dense table.
   */
  import { onMount } from 'svelte';
  import {
    Server,
    Plus,
    RefreshCw,
    Loader2,
    Trash2,
    PlugZap,
    Pencil,
    SquareTerminal,
    LayoutGrid,
    List,
  } from '@lucide/svelte';
  import PageHeader from '$lib/components/PageHeader.svelte';
  import EmptyState from '$lib/components/EmptyState.svelte';
  import SearchInput from '$lib/components/SearchInput.svelte';
  import Alert from '$lib/components/Alert.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import CardGridSkeleton from '$lib/components/CardGridSkeleton.svelte';
  import HostKeyDialog from '$lib/components/machine/HostKeyDialog.svelte';
  import { hostKeyOf } from '$lib/components/machine/hostKey.js';
  import {
    PROTOCOL_VALUES,
    protocolIcon,
    protocolLabel,
    targetLabel,
  } from '$lib/utils/machineProtocols.js';
  import { api, auth } from '$lib/stores/auth.svelte.js';
  import { navigate } from '$lib/router.svelte.js';
  import { toast } from '$lib/components/ui/toast';
  import { t } from '$lib/i18n.svelte.js';
  import { releaseWorkspace } from '$lib/stores/machineFiles.svelte.js';
  import { Button } from '$lib/components/ui/button';

  let machines = $state([]);
  let loading = $state(true);
  let error = $state('');
  let refreshing = $state(false);

  let search = $state('');
  let protocolFilter = $state('all');
  // Only SSH machines whose host key is not pinned yet.
  let trustOnly = $state(false);

  // View mode: 'grid' (cards) vs 'table' (dense tabular), like VmList.
  let viewMode = $state(
    typeof localStorage !== 'undefined'
      ? localStorage.getItem('webkvm.machines.view_mode') || 'grid'
      : 'grid'
  );

  function setViewMode(mode) {
    viewMode = mode;
    try {
      localStorage.setItem('webkvm.machines.view_mode', mode);
    } catch {
      /* ignore if storage is restricted */
    }
  }

  // Card quick-action menu ("⋯" button).
  let menuFor = $state(null);
  let testBusy = $state(''); // machine id while a test is in flight

  // Host-key trust dialog state (untrusted or changed key).
  let hkOpen = $state(false);
  let hkMachine = $state(null);
  let hkPresented = $state('');
  let hkPinned = $state('');

  // Delete confirmation.
  let deletePending = $state(null); // machine being deleted
  let deleting = $state(false);

  // Icons, labels and target display come from the protocol registry
  // ($lib/utils/machineProtocols.js) — the one place that knows the
  // protocol names.

  // Protocol order for the subtitle and the filter chips. The built-in
  // host entry is a machine too, so it gets its own bucket: without it the
  // header would say "2 · 1 SSH" and the numbers would stop adding up.
  const PROTOCOL_ORDER = ['ssh', 'telnet', 'serial', 'mosh', 'local'];

  const stats = $derived.by(() => {
    const byProtocol = {};
    let untrusted = 0;
    for (const m of machines) {
      byProtocol[m.protocol] = (byProtocol[m.protocol] || 0) + 1;
      if (m.protocol === 'ssh' && !m.host_key) untrusted++;
    }
    return { total: machines.length, byProtocol, untrusted };
  });

  // "2 · 1 SSH · 1 Local", plus "· 1 Not pinned" while anything awaits trust.
  const subtitle = $derived.by(() => {
    if (loading) return '';
    const parts = [`${stats.total}`];
    for (const p of PROTOCOL_ORDER) {
      const n = stats.byProtocol[p] || 0;
      if (n > 0) parts.push(`${n} ${protocolLabel(p, t)}`);
    }
    if (stats.untrusted > 0) parts.push(`${stats.untrusted} ${t('machines.hostKeyUnpinned')}`);
    return parts.join(' · ');
  });

  const presentProtocols = $derived(PROTOCOL_VALUES.filter((p) => (stats.byProtocol[p] || 0) > 0));

  const filtered = $derived.by(() => {
    let out = machines;
    if (protocolFilter !== 'all') out = out.filter((m) => m.protocol === protocolFilter);
    if (trustOnly) out = out.filter((m) => m.protocol === 'ssh' && !m.host_key);
    const q = search.trim().toLowerCase();
    if (q) {
      out = out.filter(
        (m) =>
          m.name.toLowerCase().includes(q) ||
          m.host.toLowerCase().includes(q) ||
          (m.user && m.user.toLowerCase().includes(q))
      );
    }
    return out;
  });

  const filtersActive = $derived(protocolFilter !== 'all' || trustOnly || search.trim() !== '');

  // One compact status per machine: host-key trust for SSH, the unusable
  // transport for mosh, the built-in host marker, nothing for telnet/serial.
  function statusPill(m) {
    if (m.protocol === 'ssh') {
      return m.host_key
        ? {
            label: t('machines.hostKeyPinned'),
            title: m.host_key,
            cls: 'bg-success/10 border-success/30 text-success',
          }
        : {
            label: t('machines.hostKeyUnpinned'),
            title: t('machines.hostKeyUnpinned'),
            cls: 'bg-warning/10 border-warning/30 text-warning',
          };
    }
    if (m.protocol === 'mosh') {
      return {
        label: t('common.disabled'),
        title: t('machines.moshUnavailable'),
        cls: 'bg-destructive/10 border-destructive/30 text-destructive',
      };
    }
    if (m.builtin) {
      return {
        label: t('machines.badgeBuiltin'),
        title: t('machines.protocolLocal'),
        cls: 'bg-accent/10 border-accent/20 text-accent',
      };
    }
    return null;
  }

  function openTerminal(m) {
    navigate(`/machines/${m.id}`, { query: { tab: 'terminal' } });
  }

  function openDetail(m) {
    menuFor = null;
    navigate(`/machines/${m.id}`);
  }

  function clearFilters() {
    search = '';
    protocolFilter = 'all';
    trustOnly = false;
  }

  async function load() {
    try {
      machines = await api.listMachines();
      error = '';
    } catch (e) {
      error = e.message;
    } finally {
      loading = false;
    }
  }

  async function refresh() {
    if (refreshing) return;
    refreshing = true;
    try {
      machines = await api.listMachines();
      error = '';
    } catch (e) {
      toast.error(e.message);
    } finally {
      refreshing = false;
    }
  }

  function toggleMenu(id) {
    menuFor = menuFor === id ? null : id;
  }

  // Test connection — the entry point into the trust flow for a machine
  // that is not pinned yet, and a plain reachability check afterwards.
  async function testMachine(m) {
    const key = m.id;
    if (testBusy === key) return;
    testBusy = key;
    menuFor = null;
    try {
      const res = await api.testMachine(m.id);
      if (res.ok && res.status === 'connected') {
        toast.success(
          res.latency_ms != null
            ? `${t('machines.testConnected')} (${t('machines.testLatency', { ms: res.latency_ms })})`
            : t('machines.testConnected')
        );
      } else {
        // A host-key challenge (untrusted or changed) opens the trust
        // dialog; anything else is a plain failure.
        const hk = hostKeyOf(res, m.host_key);
        if (hk) {
          hkMachine = m;
          hkPresented = hk.presented;
          hkPinned = hk.pinned;
          hkOpen = true;
        } else {
          toast.error(res.message || res.status || 'test failed');
        }
      }
    } catch (e) {
      // 409 (hostkey_changed) and 501 (mosh) arrive as thrown ApiErrors
      // whose data is the machine-readable body.
      const hk = hostKeyOf(e, m.host_key);
      if (hk) {
        hkMachine = m;
        hkPresented = hk.presented;
        hkPinned = hk.pinned;
        hkOpen = true;
      } else {
        toast.error(e.message);
      }
    } finally {
      testBusy = '';
    }
  }

  async function confirmDelete() {
    if (!deletePending || deleting) return;
    deleting = true;
    try {
      await api.deleteMachine(deletePending.id);
      releaseWorkspace(deletePending.id);
      machines = machines.filter((m) => m.id !== deletePending.id);
      toast.success(t('machines.deletedOk'));
      deletePending = null;
    } catch (e) {
      toast.error(e.message);
    } finally {
      deleting = false;
    }
  }

  onMount(load);
</script>

<svelte:window onclick={() => (menuFor = null)} />

<div class="p-3 sm:p-5 w-full max-w-[1800px] mx-auto">
  <PageHeader title={t('machines.title')} {subtitle}>
    {#snippet actions()}
      <button
        type="button"
        onclick={refresh}
        disabled={refreshing || loading}
        class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium rounded-lg border border-border bg-card hover:bg-muted transition-colors"
        aria-label={t('common.refresh') || 'Refresh'}
      >
        <RefreshCw class="w-3.5 h-3.5 {refreshing ? 'animate-spin' : ''}" />
        {#if !loading}
          <span class="hidden sm:inline">{t('common.refresh') || 'Refresh'}</span>
        {/if}
      </button>
      {#if auth.canMutate()}
        <Button size="sm" onclick={() => navigate('/machines/new')}>
          <Plus class="w-3.5 h-3.5 mr-1.5" />
          {t('machines.create')}
        </Button>
      {/if}
    {/snippet}
  </PageHeader>

  {#if error}
    <Alert variant="error" class="mb-4">{error}</Alert>
  {/if}

  {#if loading}
    <CardGridSkeleton count={6} thumbnail={false} />
  {:else if machines.length === 0}
    <EmptyState icon="server" title={t('machines.empty')} description={t('machines.emptyDesc')}>
      {#snippet action()}
        {#if auth.canMutate()}
          <Button size="sm" onclick={() => navigate('/machines/new')}>
            <Plus class="w-3.5 h-3.5 mr-1.5" />
            {t('machines.addFirst')}
          </Button>
        {/if}
      {/snippet}
    </EmptyState>
  {:else}
    <!-- Toolbar: view toggle + search on their own row, like the VM list -->
    <div class="flex flex-wrap items-center gap-2 mb-3">
      <div class="inline-flex items-center rounded-lg border border-border p-0.5 bg-muted/40">
        <button
          type="button"
          onclick={() => setViewMode('grid')}
          class="inline-flex items-center gap-1.5 px-2.5 py-1 text-xs font-medium rounded-md transition-colors {viewMode ===
          'grid'
            ? 'bg-card text-foreground shadow-xs border border-border'
            : 'text-muted-foreground hover:text-foreground'}"
          title={t('machines.viewGrid')}
          aria-pressed={viewMode === 'grid'}
        >
          <LayoutGrid class="w-3.5 h-3.5" />
          <span class="hidden sm:inline">{t('machines.viewGrid')}</span>
        </button>
        <button
          type="button"
          onclick={() => setViewMode('table')}
          class="inline-flex items-center gap-1.5 px-2.5 py-1 text-xs font-medium rounded-md transition-colors {viewMode ===
          'table'
            ? 'bg-card text-foreground shadow-xs border border-border'
            : 'text-muted-foreground hover:text-foreground'}"
          title={t('machines.viewTable')}
          aria-pressed={viewMode === 'table'}
        >
          <List class="w-3.5 h-3.5" />
          <span class="hidden sm:inline">{t('machines.viewTable')}</span>
        </button>
      </div>

      <SearchInput
        bind:value={search}
        placeholder={t('machines.searchPlaceholder')}
        class="w-full sm:w-72"
      />
    </div>

    <!-- Protocol chips: All + one per protocol in use, plus the trust
         backlog when there is one. -->
    <div class="flex items-center gap-1.5 flex-wrap mb-4">
      <button
        type="button"
        onclick={() => (protocolFilter = 'all')}
        aria-pressed={protocolFilter === 'all'}
        class="text-xs px-2.5 py-1 rounded-full border transition-colors {protocolFilter === 'all'
          ? 'border-accent bg-accent/15 text-accent font-medium'
          : 'border-border text-muted-foreground hover:text-foreground hover:border-border-hover'}"
      >
        {t('machines.filterAll')}
        <span class="text-[10px] font-normal">({stats.total})</span>
      </button>
      {#each presentProtocols as p (p)}
        {@const PIcon = protocolIcon(p, Server)}
        <button
          type="button"
          onclick={() => (protocolFilter = protocolFilter === p ? 'all' : p)}
          aria-pressed={protocolFilter === p}
          class="text-xs px-2.5 py-1 rounded-full border transition-colors {protocolFilter === p
            ? 'border-accent bg-accent/15 text-accent font-medium'
            : 'border-border text-muted-foreground hover:text-foreground hover:border-border-hover'}"
        >
          <PIcon class="w-3 h-3 inline mr-1" />
          {protocolLabel(p, t)}
          <span class="text-[10px] font-normal">({stats.byProtocol[p]})</span>
        </button>
      {/each}
      {#if stats.untrusted > 0}
        <button
          type="button"
          onclick={() => (trustOnly = !trustOnly)}
          aria-pressed={trustOnly}
          class="text-xs px-2.5 py-1 rounded-full border transition-colors {trustOnly
            ? 'border-warning bg-warning/15 text-warning font-medium'
            : 'border-border text-muted-foreground hover:text-foreground hover:border-border-hover'}"
        >
          {t('machines.hostKeyUnpinned')}
          <span class="text-[10px] font-normal">({stats.untrusted})</span>
        </button>
      {/if}
    </div>

    {#if filtered.length === 0}
      <div class="py-10 text-center space-y-3">
        <div class="text-sm text-muted-foreground">{t('common.noResults')}</div>
        {#if filtersActive}
          <button
            type="button"
            onclick={clearFilters}
            class="inline-flex items-center px-3 py-1.5 text-xs font-medium rounded-lg border border-border bg-card hover:bg-muted transition-colors"
          >
            {t('machines.clearFilters')}
          </button>
        {/if}
      </div>
    {:else if viewMode === 'table'}
      <!-- Dense table view: same rows, far less chrome. -->
      <div class="border border-border/80 rounded-xl bg-card overflow-hidden shadow-xs">
        <div class="overflow-x-auto">
          <table class="w-full text-left text-xs border-collapse">
            <thead>
              <tr
                class="border-b border-border bg-muted/40 text-muted-foreground font-medium select-none"
              >
                <th class="px-3 py-2.5">{t('machines.name')}</th>
                <th class="px-3 py-2.5 hidden md:table-cell">{t('machines.protocol')}</th>
                <th class="px-3 py-2.5 hidden md:table-cell">{t('machines.host')}</th>
                <th class="px-3 py-2.5">{t('common.status')}</th>
                <th class="px-3 py-2.5 text-right">{t('common.actions')}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border/60">
              {#each filtered as m (m.id)}
                {@const PIcon = protocolIcon(m.protocol, Server)}
                {@const mosh = m.protocol === 'mosh'}
                {@const status = statusPill(m)}
                <tr
                  class="group hover:bg-muted/30 transition-colors cursor-pointer"
                  onclick={() => navigate(`/machines/${m.id}`)}
                >
                  <td class="px-3 py-2.5">
                    <div class="flex items-center gap-2 min-w-0">
                      <div
                        class="w-6 h-6 rounded bg-muted/80 flex items-center justify-center text-muted-foreground shrink-0"
                      >
                        <PIcon size={13} />
                      </div>
                      <span class="font-semibold text-foreground truncate max-w-[240px]">
                        {m.name}
                      </span>
                      {#if m.builtin}
                        <span
                          class="shrink-0 inline-flex items-center text-[9px] px-1.5 py-0.5 rounded bg-accent/10 border border-accent/20 text-accent font-medium"
                        >
                          {t('machines.badgeBuiltin')}
                        </span>
                      {/if}
                    </div>
                  </td>
                  <td class="px-3 py-2.5 whitespace-nowrap hidden md:table-cell">
                    {protocolLabel(m.protocol, t)}
                  </td>
                  <td class="px-3 py-2.5 whitespace-nowrap hidden md:table-cell">
                    <span class="font-mono text-muted-foreground" title={targetLabel(m)}>
                      {targetLabel(m)}
                    </span>
                    {#if m.protocol !== 'serial' && m.user}
                      <span class="text-muted-foreground/60"> · {m.user}</span>
                    {/if}
                  </td>
                  <td class="px-3 py-2.5 whitespace-nowrap">
                    {#if status}
                      <span
                        class="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded border font-medium {status.cls}"
                        title={status.title}
                      >
                        {status.label}
                      </span>
                    {:else}
                      <span class="text-muted-foreground/50">—</span>
                    {/if}
                  </td>
                  <td class="px-3 py-2.5">
                    <div class="flex items-center justify-end gap-1">
                      {#if !mosh}
                        <button
                          type="button"
                          title={t('machines.openTerminal')}
                          aria-label={t('machines.openTerminal')}
                          class="p-1 rounded-md text-muted-foreground hover:text-foreground hover:bg-muted transition-colors"
                          onclick={(e) => {
                            e.stopPropagation();
                            openTerminal(m);
                          }}
                        >
                          <SquareTerminal class="w-3.5 h-3.5" />
                        </button>
                      {/if}
                      {#if auth.canMutate() && !m.builtin}
                        <button
                          type="button"
                          title={t('machines.test')}
                          aria-label={t('machines.test')}
                          disabled={testBusy === m.id}
                          class="p-1 rounded-md text-muted-foreground hover:text-foreground hover:bg-muted transition-colors disabled:opacity-50"
                          onclick={(e) => {
                            e.stopPropagation();
                            testMachine(m);
                          }}
                        >
                          {#if testBusy === m.id}
                            <Loader2 class="w-3.5 h-3.5 animate-spin" />
                          {:else}
                            <PlugZap class="w-3.5 h-3.5" />
                          {/if}
                        </button>
                        <button
                          type="button"
                          title={t('machines.delete')}
                          aria-label={t('machines.delete')}
                          class="p-1 rounded-md text-muted-foreground hover:text-destructive hover:bg-muted transition-colors"
                          onclick={(e) => {
                            e.stopPropagation();
                            deletePending = m;
                          }}
                        >
                          <Trash2 class="w-3.5 h-3.5" />
                        </button>
                      {/if}
                    </div>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </div>
    {:else}
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-3.5">
        {#each filtered as m (m.id)}
          {@const PIcon = protocolIcon(m.protocol, Server)}
          {@const mosh = m.protocol === 'mosh'}
          {@const status = statusPill(m)}
          <div
            role="button"
            tabindex="0"
            onclick={() => navigate(`/machines/${m.id}`)}
            onkeydown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                navigate(`/machines/${m.id}`);
              }
            }}
            class="group relative flex flex-col text-left border rounded-lg bg-card transition-[border-color,box-shadow,transform] duration-200 ease-out {menuFor ===
            m.id
              ? 'z-50 ring-2 ring-accent/30 shadow-xl'
              : 'z-0'} border-border hover:border-border-hover hover:-translate-y-0.5 hover:shadow-md"
          >
            <!-- Identity: protocol tile, name, one target line, status -->
            <div class="p-3.5 flex items-start gap-2.5 min-w-0">
              <div
                class="w-9 h-9 rounded-lg bg-gradient-to-br from-accent/20 via-muted to-muted border border-border flex items-center justify-center text-accent shrink-0"
              >
                <PIcon size={18} />
              </div>
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-1.5 min-w-0">
                  <span
                    class="text-sm font-semibold truncate group-hover:text-accent transition-colors"
                  >
                    {m.name}
                  </span>
                  {#if m.builtin}
                    <span
                      class="shrink-0 inline-flex items-center text-[10px] px-1.5 py-0.5 rounded bg-accent/10 border border-accent/20 text-accent font-medium"
                    >
                      {t('machines.badgeBuiltin')}
                    </span>
                  {/if}
                </div>
                <div
                  class="text-xs text-muted-foreground font-mono truncate"
                  title={targetLabel(m)}
                >
                  {targetLabel(m)}
                  {#if m.protocol !== 'serial' && m.user}
                    <span class="text-muted-foreground/60"> · {m.user}</span>
                  {/if}
                </div>
              </div>
              {#if status}
                <span
                  class="shrink-0 inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded border font-medium {status.cls}"
                  title={status.title}
                >
                  {status.label}
                </span>
              {/if}
            </div>

            <!-- Footer: tiny protocol label, quick actions -->
            <div
              class="mt-auto flex items-center justify-between gap-2 border-t border-border/50 px-3 py-1.5"
            >
              <span
                class="inline-flex items-center gap-1 text-[10px] uppercase tracking-wider text-muted-foreground truncate"
              >
                <PIcon class="w-3 h-3" />
                {protocolLabel(m.protocol, t)}
              </span>
              <div class="flex items-center gap-0.5 shrink-0">
                {#if !mosh}
                  <button
                    type="button"
                    title={t('machines.openTerminal')}
                    aria-label={t('machines.openTerminal')}
                    class="p-1 rounded-md text-muted-foreground hover:text-foreground hover:bg-muted transition-colors"
                    onclick={(e) => {
                      e.stopPropagation();
                      openTerminal(m);
                    }}
                  >
                    <SquareTerminal class="w-3.5 h-3.5" />
                  </button>
                {/if}
                {#if auth.canMutate() && !m.builtin}
                  <button
                    type="button"
                    title={t('machines.test')}
                    aria-label={t('machines.test')}
                    disabled={testBusy === m.id}
                    class="p-1 rounded-md text-muted-foreground hover:text-foreground hover:bg-muted transition-colors disabled:opacity-50"
                    onclick={(e) => {
                      e.stopPropagation();
                      testMachine(m);
                    }}
                  >
                    {#if testBusy === m.id}
                      <Loader2 class="w-3.5 h-3.5 animate-spin" />
                    {:else}
                      <PlugZap class="w-3.5 h-3.5" />
                    {/if}
                  </button>
                {/if}
                {#if !m.builtin}
                  <div class="relative">
                    <button
                      type="button"
                      title={t('common.actions')}
                      aria-label={t('common.actions')}
                      class="p-1 rounded-md text-muted-foreground hover:text-foreground hover:bg-muted transition-colors {menuFor ===
                      m.id
                        ? 'bg-muted text-foreground'
                        : ''}"
                      onclick={(e) => {
                        e.stopPropagation();
                        toggleMenu(m.id);
                      }}
                    >
                      <svg
                        class="w-4 h-4"
                        fill="currentColor"
                        viewBox="0 0 24 24"
                        aria-hidden="true"
                      >
                        <circle cx="5" cy="12" r="1.6" />
                        <circle cx="12" cy="12" r="1.6" />
                        <circle cx="19" cy="12" r="1.6" />
                      </svg>
                    </button>
                    {#if menuFor === m.id}
                      <div
                        role="menu"
                        tabindex="-1"
                        class="absolute right-0 top-full z-50 mt-1 w-44 rounded-xl border border-border bg-popover text-popover-foreground shadow-2xl p-1 backdrop-blur-md"
                        onclick={(e) => e.stopPropagation()}
                        onkeydown={(e) => e.stopPropagation()}
                      >
                        {#if auth.canMutate()}
                          <button
                            type="button"
                            class="w-full text-left text-sm px-2 py-1.5 rounded hover:bg-muted flex items-center gap-2"
                            disabled={testBusy === m.id}
                            onclick={() => testMachine(m)}
                          >
                            {#if testBusy === m.id}
                              <Loader2 class="w-3.5 h-3.5 animate-spin" />
                            {:else}
                              <PlugZap class="w-3.5 h-3.5" />
                            {/if}
                            {testBusy === m.id ? t('machines.testing') : t('machines.test')}
                          </button>
                        {/if}
                        <button
                          type="button"
                          class="w-full text-left text-sm px-2 py-1.5 rounded hover:bg-muted flex items-center gap-2"
                          onclick={() => openDetail(m)}
                        >
                          <Pencil class="w-3.5 h-3.5" />
                          {t('common.edit')}
                        </button>
                        {#if auth.canMutate()}
                          <button
                            type="button"
                            class="w-full text-left text-sm px-2 py-1.5 rounded hover:bg-muted flex items-center gap-2 text-destructive"
                            onclick={() => {
                              deletePending = m;
                              menuFor = null;
                            }}
                          >
                            <Trash2 class="w-3.5 h-3.5" />
                            {t('machines.delete')}
                          </button>
                        {/if}
                      </div>
                    {/if}
                  </div>
                {/if}
              </div>
            </div>
          </div>
        {/each}
      </div>
    {/if}
  {/if}

  <HostKeyDialog
    bind:open={hkOpen}
    machineId={hkMachine?.id || ''}
    machineName={hkMachine?.name || ''}
    presented={hkPresented}
    pinned={hkPinned}
    onPinned={(updated) => {
      const i = machines.findIndex((x) => x.id === updated?.id);
      if (i >= 0) machines[i] = updated;
    }}
  />

  <ConfirmDialog
    open={!!deletePending}
    title={deletePending ? t('machines.deleteConfirmTitle', { name: deletePending.name }) : ''}
    description={t('machines.deleteConfirmDesc')}
    confirmLabel={t('machines.delete')}
    variant="destructive"
    loading={deleting}
    onConfirm={confirmDelete}
    onCancel={() => (deletePending = null)}
  />
</div>
