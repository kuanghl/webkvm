<script>
  /**
   * MachineMonitor — remote resource usage for an SSH machine.
   *
   * There is no agent: the backend samples /proc and df over the SSH transport
   * (one ~300 ms round trip, cached 5 s server-side). This component polls the
   * cached endpoint every 5 s, only while the tab is visible, and keeps the
   * last few minutes as sparklines.
   */
  import { onMount, onDestroy } from 'svelte';
  import { api } from '$lib/stores/auth.svelte.js';
  import { t } from '$lib/i18n.svelte.js';
  import Chart from '$lib/components/Chart.svelte';
  import Spinner from '$lib/components/Spinner.svelte';
  import { formatBytes } from '$lib/utils/format.js';
  import { formatUptime, seriesPoints, pctLabel } from '$lib/utils/machineMetrics.js';

  let { machineId = '' } = $props();

  const POLL_MS = 5000;
  const HISTORY_CAP = 60; // 5 minutes at the poll rate

  let metrics = $state(null);
  let error = $state('');
  let history = $state([]);
  let loading = $state(true);
  let timer = null;
  let destroyed = false;

  async function load() {
    if (!machineId || destroyed) return;
    try {
      const sample = await api.getMachineMetrics(machineId);
      if (destroyed) return;
      metrics = sample;
      error = '';
      history = [...history, sample].slice(-HISTORY_CAP);
    } catch (e) {
      if (destroyed) return;
      error = e?.message || String(e);
    } finally {
      if (!destroyed) loading = false;
    }
  }

  onMount(() => {
    load();
    timer = setInterval(() => {
      // A hidden tab costs nothing: the server has the cache for the next
      // visible poll anyway.
      if (!document.hidden) load();
    }, POLL_MS);
  });

  onDestroy(() => {
    destroyed = true;
    if (timer) clearInterval(timer);
  });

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

    <p class="text-[11px] text-muted-foreground">{t('machines.monHint')}</p>
  {/if}
</div>
