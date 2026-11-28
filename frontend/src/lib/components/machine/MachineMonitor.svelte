<script>
  /**
   * MachineMonitor — remote resource usage for an SSH machine.
   *
   * There is no agent: the backend samples /proc and df over the pooled SSH
   * transport (one ~300 ms round trip, cached server-side). This component
   * polls the cached endpoint only while the tab is visible, at an interval
   * the operator picks, and keeps the last 60 samples as sparklines.
   */
  import { onMount, onDestroy } from 'svelte';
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

  let { machineId = '', active = true } = $props();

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

  // The tab may stay mounted while another section is on screen (the host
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

  // The Disk card already shows "/", so the list earns its space only when
  // there is another mount to report.
  const mounts = $derived(Array.isArray(metrics?.disks) ? metrics.disks : []);
  const showMounts = $derived(
    mounts.length > 1 || (mounts.length === 1 && mounts[0].mount !== '/')
  );

  const cpuPoints = $derived(seriesPoints(history, 'cpu_percent'));
  const memPoints = $derived(seriesPoints(history, 'mem_used_percent'));
  const diskPoints = $derived(seriesPoints(history, 'disk_used_percent'));
</script>

<div class="space-y-4">
  {#if error}
    <div
      class="rounded-xl border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
      role="alert"
    >
      {error}
    </div>
  {/if}

  {#if loading && !metrics}
    <div class="flex items-center justify-center py-16 gap-3">
      <Spinner size="sm" />
      <span class="text-xs text-muted-foreground">{t('common.loading')}</span>
    </div>
  {:else if metrics}
    <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <!-- CPU + load -->
      <div class="rounded-xl border border-border bg-card p-4">
        <div class="flex items-baseline justify-between">
          <span class="text-xs font-medium text-muted-foreground">{t('machines.monCpu')}</span>
          <span class="text-2xl font-semibold tabular-nums">{pctLabel(metrics.cpu_percent)}%</span>
        </div>
        <Chart points={cpuPoints} width={240} height={48} yMax={100} />
        <div class="text-[11px] text-muted-foreground tabular-nums">
          {t('machines.monLoad')}: {Number(metrics.load1 ?? 0).toFixed(2)} ·
          {Number(metrics.load5 ?? 0).toFixed(2)} ·
          {Number(metrics.load15 ?? 0).toFixed(2)}
          {#if metrics.cpus}· {metrics.cpus} vCPU{/if}
        </div>
      </div>

      <!-- Memory -->
      <div class="rounded-xl border border-border bg-card p-4">
        <div class="flex items-baseline justify-between">
          <span class="text-xs font-medium text-muted-foreground">{t('machines.monMemory')}</span>
          <span class="text-2xl font-semibold tabular-nums">{pctLabel(metrics.mem_used_percent)}%</span>
        </div>
        <Chart points={memPoints} width={240} height={48} yMax={100} />
        <div class="text-[11px] text-muted-foreground tabular-nums">
          {formatBytes((metrics.mem_total_kb ?? 0) * 1024)} ·
          {t('machines.monAvailable')} {formatBytes((metrics.mem_available_kb ?? 0) * 1024)}
        </div>
      </div>

      <!-- Disk -->
      <div class="rounded-xl border border-border bg-card p-4">
        <div class="flex items-baseline justify-between">
          <span class="text-xs font-medium text-muted-foreground">{t('machines.monDisk')}</span>
          <span class="text-2xl font-semibold tabular-nums">{pctLabel(metrics.disk_used_percent)}%</span>
        </div>
        <Chart points={diskPoints} width={240} height={48} yMax={100} />
        <div class="text-[11px] text-muted-foreground tabular-nums">
          {formatBytes(metrics.disk_used_bytes ?? 0)} / {formatBytes(metrics.disk_total_bytes ?? 0)}
        </div>
      </div>

      <!-- Uptime -->
      <div class="rounded-xl border border-border bg-card p-4">
        <div class="flex items-baseline justify-between">
          <span class="text-xs font-medium text-muted-foreground">{t('machines.monUptime')}</span>
          <span class="text-2xl font-semibold tabular-nums">
            {formatUptime(metrics.uptime_seconds)}
          </span>
        </div>
        <div class="mt-2 text-[11px] text-muted-foreground tabular-nums">
          {t('machines.monSampled')}
          {metrics.sampled_at ? new Date(metrics.sampled_at).toLocaleTimeString() : '—'}
        </div>
      </div>
    </div>

    {#if showMounts}
      <div class="rounded-xl border border-border bg-card">
        <div class="px-4 pt-3 pb-2 text-xs font-medium text-muted-foreground">
          {t('machines.monMounts')}
        </div>
        <ul class="max-h-56 divide-y divide-border overflow-y-auto">
          {#each mounts as disk (disk.mount)}
            {@const pct = pctLabel(disk.used_percent)}
            <li class="flex items-center gap-3 px-4 py-2 text-xs">
              <div class="min-w-0 flex-1">
                <div class="truncate font-mono text-foreground/90">{disk.mount}</div>
                <div class="truncate text-[11px] text-muted-foreground">{disk.filesystem}</div>
              </div>
              <div class="hidden w-24 shrink-0 sm:block">
                <div class="h-1.5 overflow-hidden rounded-full bg-muted">
                  <div
                    class="h-full {pct >= 90 ? 'bg-destructive' : 'bg-accent'}"
                    style="width:{pct}%"
                  ></div>
                </div>
              </div>
              <div class="w-32 shrink-0 text-right tabular-nums text-muted-foreground">
                {formatBytes(disk.used_bytes ?? 0)} / {formatBytes(disk.total_bytes ?? 0)}
              </div>
              <div class="w-10 shrink-0 text-right font-semibold tabular-nums">{pct}%</div>
            </li>
          {/each}
        </ul>
      </div>
    {/if}

    <div class="flex flex-wrap items-center justify-between gap-2">
      <p class="text-[11px] text-muted-foreground">{t('machines.monHint')}</p>
      <label class="flex items-center gap-1.5 text-[11px] text-muted-foreground">
        {t('machines.monRefresh')}
        <select
          class="input h-7 py-0 text-[11px]"
          value={pollMs}
          onchange={(e) => setPoll(Number(e.currentTarget.value))}
        >
          {#each POLL_OPTIONS as ms (ms)}
            <option value={ms}>{ms / 1000} s</option>
          {/each}
        </select>
      </label>
    </div>
  {/if}
</div>
