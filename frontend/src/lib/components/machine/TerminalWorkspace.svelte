<script>
  /**
   * TerminalWorkspace — the terminal tab as one editor-style workspace: the
   * file browser on the left, the shell top-right and the resource strip
   * below it, all inside a single chrome instead of three stacked cards.
   *
   * The shell is the persistent pane: it owns the WebSocket and the
   * scrollback, so it never unmounts while this tab is alive. Files and
   * Resources are opt-in panes that come and go around it from the workspace
   * bar (or from their own header), and the sizes the operator drags are
   * remembered per browser.
   */
  import { onDestroy } from 'svelte';
  import { t } from '$lib/i18n.svelte.js';
  import { safeStorage } from '$lib/utils/storage.js';
  import {
    TERMINAL_LAYOUT_KEY,
    DEFAULT_PCT,
    FILES_MIN,
    FILES_MAX,
    RES_MIN,
    RES_MAX,
    clamp,
    parseTerminalLayout,
    serializeTerminalLayout,
  } from '$lib/utils/terminalLayout.js';
  import { Activity, FolderTree, PanelLeftClose, RotateCcw } from '@lucide/svelte';
  import SftpBrowser from '$lib/components/machine/SftpBrowser.svelte';
  import MachineMonitor from '$lib/components/machine/MachineMonitor.svelte';
  import TerminalPanel from '$lib/components/TerminalPanel.svelte';

  let {
    machineId = '',
    machineProtocol = '',
    mode = 'machine',
    canBrowseFiles = false,
    canMonitor = false,
    active = true,
  } = $props();

  // Pixel floors, so a drag stops before the terminal becomes unusable.
  const MIN_TERMINAL_WIDTH = 320;
  const MIN_TERMINAL_HEIGHT = 260;
  const HANDLE_PX = 6;

  const initial = parseTerminalLayout(safeStorage.getItem(TERMINAL_LAYOUT_KEY));
  let filesOpen = $state(initial.filesOpen);
  let resourcesOpen = $state(initial.resourcesOpen);
  let filesPct = $state(initial.filesPct);
  let resourcesPct = $state(initial.resourcesPct);

  const showFilesPane = $derived(canBrowseFiles && filesOpen);
  const showResourcesPane = $derived(canMonitor && resourcesOpen);

  function save() {
    safeStorage.setItem(
      TERMINAL_LAYOUT_KEY,
      serializeTerminalLayout({ filesOpen, resourcesOpen, filesPct, resourcesPct })
    );
  }

  function toggleFiles() {
    filesOpen = !filesOpen;
    save();
  }

  function toggleResources() {
    resourcesOpen = !resourcesOpen;
    save();
  }

  // Back to the shipped layout: both panes open on an even split. Percentages
  // only, so a window too narrow for the floor is clamped on render anyway.
  function resetLayout() {
    filesOpen = true;
    resourcesOpen = true;
    filesPct = DEFAULT_PCT;
    resourcesPct = DEFAULT_PCT;
    save();
  }

  /**
   * The right column must keep at least MIN_TERMINAL_WIDTH, and the shell at
   * least MIN_TERMINAL_HEIGHT, whatever the stored or dragged percentage
   * says. Both bounds are measured, so a narrow window clamps tighter.
   */
  function filesLimit(width) {
    if (!width || width <= 0) return FILES_MAX;
    return Math.max(
      FILES_MIN,
      Math.min(FILES_MAX, 100 - ((MIN_TERMINAL_WIDTH + HANDLE_PX) / width) * 100)
    );
  }

  function resourcesLimit(height) {
    if (!height || height <= 0) return RES_MAX;
    return Math.max(
      RES_MIN,
      Math.min(RES_MAX, 100 - ((MIN_TERMINAL_HEIGHT + HANDLE_PX) / height) * 100)
    );
  }

  function setFilesPct(value, width) {
    const next = clamp(value, FILES_MIN, filesLimit(width));
    if (next !== filesPct) filesPct = next;
    return next !== value;
  }

  function setResourcesPct(value, height) {
    const next = clamp(value, RES_MIN, resourcesLimit(height));
    if (next !== resourcesPct) resourcesPct = next;
    return next !== value;
  }

  // One drag at a time; teardown also runs on destroy so a route change in
  // the middle of a drag cannot leave window listeners on dead state.
  let endDrag = null;

  function stopDrag() {
    if (endDrag) {
      endDrag();
      endDrag = null;
    }
  }

  function beginDrag(event, move) {
    event.preventDefault();
    // preventDefault suppresses focus; the separator is keyboard-operable.
    event.currentTarget.focus();
    document.body.classList.add('select-none');
    const o = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', o);
      window.removeEventListener('pointercancel', o);
      document.body.classList.remove('select-none');
      save();
    };
    endDrag = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', o);
      window.removeEventListener('pointercancel', o);
      document.body.classList.remove('select-none');
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', o);
    window.addEventListener('pointercancel', o);
  }

  // The divider's parent is the layout (vertical split) or the right column
  // (horizontal split). Its size does not change during a drag, so measure
  // once: reading the rect on every pointermove would force a layout of the
  // terminal canvas and the file list at pointer rate.
  function onFilesHandleDown(event) {
    if (event.button > 0) return;
    const box = event.currentTarget.parentElement?.getBoundingClientRect();
    if (!box || box.width <= 0) return;
    beginDrag(event, (ev) => setFilesPct(((ev.clientX - box.left) / box.width) * 100, box.width));
  }

  function onResourcesHandleDown(event) {
    if (event.button > 0) return;
    const box = event.currentTarget.parentElement?.getBoundingClientRect();
    if (!box || box.height <= 0) return;
    beginDrag(event, (ev) =>
      setResourcesPct(((box.bottom - ev.clientY) / box.height) * 100, box.height)
    );
  }

  function onFilesHandleKey(event) {
    const step = event.shiftKey ? 5 : 2;
    let next = filesPct;
    if (event.key === 'ArrowLeft') next -= step;
    else if (event.key === 'ArrowRight') next += step;
    else return;
    event.preventDefault();
    const box = event.currentTarget.parentElement?.getBoundingClientRect();
    if (setFilesPct(next, box?.width || 0)) save();
  }

  function onResourcesHandleKey(event) {
    const step = event.shiftKey ? 5 : 2;
    let next = resourcesPct;
    if (event.key === 'ArrowUp') next += step;
    else if (event.key === 'ArrowDown') next -= step;
    else return;
    event.preventDefault();
    const box = event.currentTarget.parentElement?.getBoundingClientRect();
    if (setResourcesPct(next, box?.height || 0)) save();
  }

  onDestroy(stopDrag);
</script>

<div class="workspace-shell flex flex-col overflow-hidden rounded-xl border border-border bg-card">
  <!-- Workspace bar: the pane switches and the layout reset live together, so
       the panes below read as views of one component rather than cards. A
       machine with neither pane (telnet, serial) keeps the shell to itself:
       an empty chrome line would only take height from the terminal. -->
  {#if canBrowseFiles || canMonitor}
    <div
      class="workspace-bar flex h-9 shrink-0 items-center justify-between gap-2 border-b border-border px-2"
    >
      <div class="flex items-center gap-1">
        {#if canBrowseFiles}
          <button
            type="button"
            class="inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[11px] font-medium transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none {filesOpen
              ? 'bg-accent/15 text-foreground'
              : 'text-muted-foreground hover:bg-muted/70 hover:text-foreground'}"
            aria-pressed={filesOpen}
            title={filesOpen ? t('machines.hideFiles') : t('machines.showFiles')}
            onclick={toggleFiles}
          >
            <FolderTree class="h-3.5 w-3.5" />
            {t('machines.sftp')}
          </button>
        {/if}
        {#if canMonitor}
          <button
            type="button"
            class="inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[11px] font-medium transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none {resourcesOpen
              ? 'bg-accent/15 text-foreground'
              : 'text-muted-foreground hover:bg-muted/70 hover:text-foreground'}"
            aria-pressed={resourcesOpen}
            title={resourcesOpen ? t('machines.hideResources') : t('machines.showResources')}
            onclick={toggleResources}
          >
            <Activity class="h-3.5 w-3.5" />
            {t('machines.monitor')}
          </button>
        {/if}
      </div>

      <button
        type="button"
        class="inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted/70 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
        title={t('machines.resetLayout')}
        aria-label={t('machines.resetLayout')}
        onclick={resetLayout}
      >
        <RotateCcw class="h-3.5 w-3.5" />
      </button>
    </div>
  {/if}

  <div class="workspace-body flex min-h-0 min-w-0 flex-1 flex-col lg:flex-row">
    {#if showFilesPane}
      <aside class="files-pane flex flex-col" style="--files-basis: {filesPct}%">
        <div
          class="flex h-8 shrink-0 items-center justify-between gap-2 border-b border-border px-2"
        >
          <span class="flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
            <FolderTree class="h-3.5 w-3.5" />
            {t('machines.sftp')}
          </span>
          <button
            type="button"
            class="inline-flex h-6 w-6 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted/70 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
            title={t('machines.hideFiles')}
            aria-label={t('machines.hideFiles')}
            onclick={toggleFiles}
          >
            <PanelLeftClose class="h-3.5 w-3.5" />
          </button>
        </div>
        <div class="min-h-0 flex-1">
          {#if active}
            <SftpBrowser {machineId} height="100%" compact />
          {/if}
        </div>
      </aside>

      <!-- A focusable window splitter is the ARIA pattern for a resizable
           pane; the compiler only knows the non-interactive role. -->
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
      <div
        class="v-handle group/sep relative w-1.5 shrink-0 cursor-col-resize self-stretch focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
        role="separator"
        aria-orientation="vertical"
        aria-label={t('machines.resizeFiles')}
        aria-valuemin={FILES_MIN}
        aria-valuemax={FILES_MAX}
        aria-valuenow={Math.round(filesPct)}
        title={t('machines.resizeFiles')}
        tabindex="0"
        onpointerdown={onFilesHandleDown}
        onkeydown={onFilesHandleKey}
      >
        <span
          class="pointer-events-none absolute inset-y-0 left-1/2 w-px -translate-x-1/2 bg-border/60 transition-colors group-hover/sep:bg-accent group-focus-visible/sep:bg-accent"
        ></span>
      </div>
    {/if}

    <div class="right-col">
      <div class="terminal-pane">
        <TerminalPanel
          {mode}
          {machineId}
          {machineProtocol}
          height="100%"
          minHeight="260px"
          embedded
        />
      </div>

      {#if showResourcesPane}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <div
          class="h-handle group/sep relative h-1.5 shrink-0 cursor-row-resize self-stretch focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
          role="separator"
          aria-orientation="horizontal"
          aria-label={t('machines.resizeResources')}
          aria-valuemin={RES_MIN}
          aria-valuemax={RES_MAX}
          aria-valuenow={Math.round(resourcesPct)}
          title={t('machines.resizeResources')}
          tabindex="0"
          onpointerdown={onResourcesHandleDown}
          onkeydown={onResourcesHandleKey}
        >
          <span
            class="pointer-events-none absolute inset-x-0 top-1/2 h-px -translate-y-1/2 bg-border/60 transition-colors group-hover/sep:bg-accent group-focus-visible/sep:bg-accent"
          ></span>
        </div>
        <section class="resources-pane flex flex-col" style="--resources-basis: {resourcesPct}%">
          {#if active}
            <div class="flex min-h-0 flex-1 flex-col">
              <MachineMonitor {machineId} {active} onclose={toggleResources} />
            </div>
          {/if}
        </section>
      {/if}
    </div>
  </div>
</div>

<style>
  /* The shell is the only element with a height: the panes fill what is left
     after the bar, so the terminal canvas keeps a definite size to measure. */
  .workspace-shell {
    height: calc(100vh - 340px);
    min-height: 420px;
  }

  /* A grid area gives the child's height:100% a definite height to fill.
     The min() repeats the drag floors in CSS, so a percentage restored from
     a taller window cannot squeeze the pane below them either. */
  .files-pane {
    flex: 0 0 min(var(--files-basis, 32%), calc(100% - 326px));
    min-width: 0;
    min-height: 0;
  }

  .right-col {
    display: flex;
    flex: 1 1 0%;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
  }

  .terminal-pane {
    display: grid;
    flex: 1 1 auto;
    min-width: 0;
    min-height: 0;
  }

  .resources-pane {
    flex: 0 0 min(var(--resources-basis, 32%), calc(100% - 266px));
    min-height: 0;
  }

  /* A 1px rule inside a 6px grab area: the line is what the eye sees, the
     strip is what the pointer hits. */
  .v-handle,
  .h-handle {
    touch-action: none;
  }

  /* Below lg the panes stack at fixed heights and the split goes away:
     there is no width to trade between files and the shell. */
  @media (max-width: 1023px) {
    .workspace-shell {
      height: auto;
      min-height: 0;
    }

    .workspace-body {
      gap: 0.5rem;
    }

    .files-pane {
      flex: 0 0 18rem;
      height: 18rem;
    }

    .terminal-pane {
      flex: 0 0 auto;
      height: 55vh;
      min-height: 260px;
    }

    .resources-pane {
      flex: 0 0 18rem;
      height: 18rem;
    }

    .v-handle,
    .h-handle {
      display: none;
    }
  }
</style>
