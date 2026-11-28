<script>
  /**
   * MachineMonitor — remote resource strip for the terminal's Resources pane.
   *
   * There is no agent: the backend samples /proc and df over the pooled SSH
   * transport (one ~300 ms round trip, cached server-side). This component
   * polls the cached endpoint only while the pane is visible and active, at an
   * interval the operator picks, and keeps the last 60 samples as sparklines.
   *
   * The pane is short (a slice of the terminal's height), so the layout is a
   * header row, one strip of four tiles and, when the host reports more than
   * "/", a scrollable mounts list. Nothing is allowed to push the pane taller
   * than the space it was given.
   */
  import { onMount, onDestroy } from 'svelte';
  import { Activity, Info, PanelBottomClose } from '@lucide/svelte';
  import { api } from '$lib/stores/auth.svelte.js';
  import { t } from '$lib/i18n.svelte.js';
  import Chart from '$lib/components/Chart.svelte';
  import Spinner from '$lib/components/Spinner.svelte';
  import { formatBytes } from '$lib/utils/format.js';
  import { safeStorage } from '$lib/utils/storage.js';
  import {
    formatUptime,
    seriesPoints,
    pctLabel,
    POLL_OPTIONS,
    parsePollMs,
  } from '$lib/utils/machineMetrics.js';

  // onclose: when the host workspace passes it, the strip renders the collapse
  // button that closes this pane; standalone use leaves it undefined.
  let { machineId = '', active = true, onclose = null } = $props();

  const POLL_KEY = 'webkvm.machines.poll.v1';
  const HISTORY_CAP = 60;

  function readPollMs() {
    return parsePollMs(safeStorage.getItem(POLL_KEY));
  }

  let metrics = $state(null);
  let error = $state('');
  let history = $state([]);
  let loading = $state(true);
  let pollMs = $state(readPollMs());
  let timer = null;
  let destroyed = false;
  // A slow host (dial + a wedged df) can outlive several ticks. Re-entering
  // load() would stack requests that the browser then queues ahead of the
  // rest of the page's API calls, so one poll is in flight at a time.
  let busy = false;

  async function load() {
    if (!machineId || destroyed || busy || !active) return;
    busy = true;
    try {
      const sample = await api.getMachineMetrics(machineId);
      if (destroyed) return;
      metrics = sample;
      error = '';
      // Polling faster than the server TTL returns the same sampled_at
      // again; pushing those duplicates would shrink the real time window
      // the sparkline claims to cover.
      if (history.at(-1)?.sampled_at !== sample.sampled_at) {
        history = [...history, sample].slice(-HISTORY_CAP);
      }
    } catch (e) {
      if (destroyed) return;
      error = e?.message || String(e);
    } finally {
      busy = false;
      if (!destroyed) loading = false;
    }
  }

  function startTimer() {
    if (timer) clearInterval(timer);
    timer = setInterval(() => {
      // A hidden tab costs nothing: the server has the cache for the next
      // visible poll anyway.
      if (!destroyed && active && !document.hidden) load();
    }, pollMs);
  }

  function setPoll(ms) {
    if (!POLL_OPTIONS.includes(ms)) return;
    pollMs = ms;
    safeStorage.setItem(POLL_KEY, String(ms));
    startTimer();
  }

  function onVisibilityChange() {
    if (!document.hidden) load();
  }

  // The pane may stay mounted while another section is on screen (the host
  // keeps its panes alive); sampling it would pay an SSH round trip for a
  // card nobody is looking at. Load when it becomes active, including the
  // first time.
  $effect(() => {
    if (active) load();
  });

  onMount(() => {
    startTimer();
    document.addEventListener('visibilitychange', onVisibilityChange);
  });

  onDestroy(() => {
    destroyed = true;
    if (timer) clearInterval(timer);
    document.removeEventListener('visibilitychange', onVisibilityChange);
  });

  // The Disk tile already shows "/", so the list earns its space only when
  // there is another mount to report.
  const mounts = $derived(Array.isArray(metrics?.disks) ? metrics.disks : []);
  const showMounts = $derived(
    mounts.length > 1 || (mounts.length === 1 && mounts[0].mount !== '/')
  );

  const cpuPoints = $derived(seriesPoints(history, 'cpu_percent'));
  const memPoints = $derived(seriesPoints(history, 'mem_used_percent'));
  const diskPoints = $derived(seriesPoints(history, 'disk_used_percent'));

  const sampledTime = $derived(
    metrics?.sampled_at ? new Date(metrics.sampled_at).toLocaleTimeString() : ''
  );

  const memTotalKb = $derived(Math.max(0, Number(metrics?.mem_total_kb ?? 0)));
  const memAvailableKb = $derived(Math.max(0, Number(metrics?.mem_available_kb ?? 0)));
  const memUsedKb = $derived(Math.max(0, memTotalKb - memAvailableKb));

  const loadLabel = $derived(
    [metrics?.load1, metrics?.load5, metrics?.load15]
      .map((v) => Number(v ?? 0).toFixed(2))
      .join(' · ')
  );
  const cpuFooter = $derived(
    `${Number(metrics?.load1 ?? 0).toFixed(2)}${metrics?.cpus ? ` · ${metrics.cpus} vCPU` : ''}`
  );
</script>

<div class="flex h-full min-h-0 flex-col gap-2">
  {#if error}
    <div
      class="rounded-lg border border-destructive/40 bg-destructive/10 px-2.5 py-1.5 text-[11px] text-destructive"
      role="alert"
    >
      {error}
    </div>
  {/if}

  <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
    <div class="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
      <Activity class="h-3.5 w-3.5" />
      {t('machines.monitor')}
    </div>
    <div class="flex items-center gap-2 text-[11px] text-muted-foreground">
      {#if sampledTime}
        <span class="tabular-nums">
          {t('machines.monSampled')}
          {sampledTime}
        </span>
      {/if}
      <span class="inline-flex cursor-help" title={t('machines.monHint')}>
        <Info class="h-3.5 w-3.5" />
      </span>
      <label class="flex items-center gap-1.5">
        {t('machines.monRefresh')}
        <select
          class="input h-7 w-20 shrink-0 py-0 text-[11px]"
          value={pollMs}
          onchange={(e) => setPoll(Number(e.currentTarget.value))}
        >
          {#each POLL_OPTIONS as ms (ms)}
            <option value={ms}>{ms / 1000} s</option>
          {/each}
        </select>
      </label>
      {#if onclose}
        <button
          type="button"
          class="inline-flex h-6 w-6 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
          title={t('machines.hideResources')}
          aria-label={t('machines.hideResources')}
          onclick={onclose}
        >
          <PanelBottomClose class="h-3.5 w-3.5" />
        </button>
      {/if}
    </div>
  </div>

  {#if loading && !metrics}
    <div class="flex flex-1 items-center justify-center gap-2 py-6">
      <Spinner size="sm" />
      <span class="text-[11px] text-muted-foreground">{t('common.loading')}</span>
    </div>
  {:else if metrics}
    <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
      <div class="rounded-lg border border-border bg-card px-2.5 py-2">
        <div class="flex items-baseline justify-between gap-1">
          <span class="truncate text-[11px] font-medium text-muted-foreground">
            {t('machines.monCpu')}
          </span>
          <span class="shrink-0 text-sm font-semibold tabular-nums">
            {pctLabel(metrics.cpu_percent)}%
          </span>
        </div>
        <div class="mt-1">
          <Chart points={cpuPoints} height={18} yMax={100} />
        </div>
        <div class="mt-1 truncate text-[10px] text-muted-foreground tabular-nums">
          {cpuFooter}
        </div>
      </div>

      <div class="rounded-lg border border-border bg-card px-2.5 py-2">
        <div class="flex items-baseline justify-between gap-1">
          <span class="truncate text-[11px] font-medium text-muted-foreground">
            {t('machines.monMemory')}
          </span>
          <span class="shrink-0 text-sm font-semibold tabular-nums">
            {pctLabel(metrics.mem_used_percent)}%
          </span>
        </div>
        <div class="mt-1">
          <Chart points={memPoints} height={18} yMax={100} />
        </div>
        <div class="mt-1 truncate text-[10px] text-muted-foreground tabular-nums">
          {formatBytes(memUsedKb * 1024)} / {formatBytes(memAvailableKb * 1024)}
        </div>
      </div>

      <div class="rounded-lg border border-border bg-card px-2.5 py-2">
        <div class="flex items-baseline justify-between gap-1">
          <span class="truncate text-[11px] font-medium text-muted-foreground">
            {t('machines.monDisk')}
          </span>
          <span class="shrink-0 text-sm font-semibold tabular-nums">
            {pctLabel(metrics.disk_used_percent)}%
          </span>
        </div>
        <div class="mt-1">
          <Chart points={diskPoints} height={18} yMax={100} />
        </div>
        <div class="mt-1 truncate text-[10px] text-muted-foreground tabular-nums">
          {formatBytes(metrics.disk_used_bytes ?? 0)} / {formatBytes(metrics.disk_total_bytes ?? 0)}
        </div>
      </div>

      <div class="rounded-lg border border-border bg-card px-2.5 py-2">
        <div class="flex items-baseline justify-between gap-1">
          <span class="truncate text-[11px] font-medium text-muted-foreground">
            {t('machines.monUptime')}
          </span>
          <span class="shrink-0 text-sm font-semibold tabular-nums">
            {formatUptime(metrics.uptime_seconds)}
          </span>
        </div>
        <div class="mt-4 truncate text-[10px] text-muted-foreground tabular-nums">
          {t('machines.monLoad')}
          {loadLabel}
        </div>
      </div>
    </div>

    {#if showMounts}
      <div class="flex min-h-0 flex-1 flex-col gap-1">
        <div class="text-[11px] font-medium text-muted-foreground">
          {t('machines.monMounts')}
        </div>
        <ul class="min-h-0 flex-1 space-y-1 overflow-y-auto pr-0.5">
          {#each mounts as disk (disk.mount)}
            {@const pct = pctLabel(disk.used_percent)}
            <li class="rounded-md px-1 py-1 text-[11px]">
              <div class="flex items-baseline gap-1.5">
                <span class="min-w-0 flex-1 truncate font-mono text-foreground/90">
                  {disk.mount}
                </span>
                <span class="max-w-[45%] shrink-0 truncate text-[10px] text-muted-foreground">
                  {disk.filesystem}
                </span>
                <span
                  class="w-9 shrink-0 text-right font-semibold tabular-nums {pct >= 90
                    ? 'text-destructive'
                    : ''}"
                >
                  {pct}%
                </span>
              </div>
              <div class="mt-1 flex items-center gap-2">
                <div class="h-1 min-w-0 flex-1 overflow-hidden rounded-full bg-muted">
                  <div
                    class="h-full {pct >= 90 ? 'bg-destructive' : 'bg-accent'}"
                    style="width:{pct}%"
                  ></div>
                </div>
                <span class="shrink-0 text-[10px] text-muted-foreground tabular-nums">
                  {formatBytes(disk.used_bytes ?? 0)} / {formatBytes(disk.total_bytes ?? 0)}
                </span>
              </div>
            </li>
          {/each}
        </ul>
      </div>
    {/if}
  {/if}
</div>
