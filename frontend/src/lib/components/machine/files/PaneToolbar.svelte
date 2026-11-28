<script>
  /**
   * PaneToolbar — the machine selector and the row operations of one
   * pane. Buttons state is derived from the selection, so FilePane only
   * passes the selected count and the single entry.
   *
   * The compact layout keeps the four verbs a listing needs on its own
   * (refresh, new folder, upload, transfer) and puts the rest behind a
   * More menu: eleven icon buttons do not fit a narrow column next to a
   * readable path.
   */
  import { t } from '$lib/i18n.svelte.js';
  import {
    ArrowDownAZ,
    ArrowDownToLine,
    ArrowRightLeft,
    ArrowUpAZ,
    ArrowUpDown,
    Ellipsis,
    Eye,
    EyeOff,
    FolderUp,
    Lock,
    Pencil,
    Plus,
    RefreshCw,
    Trash2,
    Upload,
    X,
  } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';
  import MachinePicker from './MachinePicker.svelte';

  let {
    pane,
    actions,
    machines = [],
    other = null,
    machineName = '',
    otherName = '',
    count = 0,
    single = null,
    pinned = false,
    compact = false,
    canCopy = true,
    hasOther = false,
    busy = false,
    // Props, not `actions` members: a plain object would freeze which of
    // the two buttons this pane shows.
    openTransfer = null,
    closeTransfer = null,
  } = $props();

  // Compact-only menu. A click anywhere outside closes it: the menu is
  // not modal and the pane underneath stays live.
  let moreOpen = $state(false);

  const many = () => count > 0;
  const one = () => count === 1 && !!single;

  // The glyph names the state, not the next sort, and the title repeats
  // it: 'time' is only reachable from the wide toolbar, so it falls back
  // to the neutral one.
  const SortIcon = $derived(
    pane.sort === 'name' ? ArrowDownAZ : pane.sort === 'size' ? ArrowUpAZ : ArrowUpDown
  );
  const sortLabel = $derived(
    pane.sort === 'name'
      ? t('files.sortName')
      : pane.sort === 'size'
        ? t('files.sortSize')
        : t('files.sortTime')
  );

  function toggleSort() {
    pane.setSort(pane.sort === 'name' ? 'size' : 'name');
  }

  // Menu items close before running: the action may open a dialog, and
  // leaving the menu under it would answer a click meant for the dialog.
  function pickFromMenu(fn) {
    moreOpen = false;
    fn();
  }
</script>

<svelte:window onclick={() => (moreOpen = false)} />

{#snippet transferControls(iconOnly)}
  {#if openTransfer}
    <div class="mx-0.5 h-4 w-px bg-border" aria-hidden="true"></div>
    {#if iconOnly}
      <!-- No room for the label in the narrow panel: the icon carries
           both the tooltip and the accessible name. -->
      <Button
        type="button"
        variant="outline"
        size="icon-xs"
        disabled={!hasOther || busy}
        title={hasOther ? t('files.transferOpen') : t('files.transferNoTarget')}
        aria-label={hasOther ? t('files.transferOpen') : t('files.transferNoTarget')}
        onclick={openTransfer}
      >
        <ArrowRightLeft class="w-3.5 h-3.5" />
      </Button>
    {:else}
      <Button
        type="button"
        variant="outline"
        size="sm"
        class="gap-1.5"
        disabled={!hasOther || busy}
        title={hasOther ? '' : t('files.transferNoTarget')}
        onclick={openTransfer}
      >
        <ArrowRightLeft class="w-3.5 h-3.5" />
        {t('files.transferOpen')}
      </Button>
    {/if}
  {:else if canCopy && other}
    <div class="mx-0.5 h-4 w-px bg-border" aria-hidden="true"></div>
    {#if iconOnly}
      <Button
        type="button"
        variant="outline"
        size="icon-xs"
        disabled={!pane.machineId || !other.machineId || !many() || busy}
        title={t('files.copyToMachine', { name: otherName })}
        aria-label={t('files.copyToMachine', { name: otherName })}
        onclick={actions.copy}
      >
        <ArrowRightLeft class="w-3.5 h-3.5" />
      </Button>
    {:else}
      <Button
        type="button"
        variant="outline"
        size="sm"
        class="gap-1.5"
        disabled={!pane.machineId || !other.machineId || !many() || busy}
        onclick={actions.copy}
      >
        <ArrowRightLeft class="w-3.5 h-3.5" />
        {t('files.copyToMachine', { name: otherName })}
      </Button>
    {/if}
    {#if closeTransfer}
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        title={t('files.transferClose')}
        aria-label={t('files.transferClose')}
        onclick={closeTransfer}
      >
        <X class="w-3.5 h-3.5" />
      </Button>
    {/if}
  {/if}
{/snippet}

<div class="flex flex-wrap items-center {compact ? 'gap-1 px-1' : 'gap-1.5'}">
  <!-- The pinned pane is fixed by the page it lives in, so the picker is
       only noise in the narrow layout. The transfer pane still needs it. -->
  {#if !(compact && pinned)}
    <MachinePicker
      {machines}
      value={pane.machineId}
      disabled={pinned}
      busy={pane.loading}
      label={machineName}
      onpick={(id) => actions.pick(id)}
    />
  {/if}
  <Button
    type="button"
    variant="ghost"
    size="icon-xs"
    title={t('files.refresh')}
    aria-label={t('files.refresh')}
    disabled={!pane.machineId || busy}
    onclick={() => actions.refresh()}
  >
    <RefreshCw class="w-3.5 h-3.5" />
  </Button>
  <Button
    type="button"
    variant="ghost"
    size="icon-xs"
    title={t('files.newFolder')}
    aria-label={t('files.newFolder')}
    disabled={!pane.path || busy}
    onclick={() => actions.mkdir()}
  >
    <Plus class="w-3.5 h-3.5" />
  </Button>
  <Button
    type="button"
    variant="ghost"
    size="icon-xs"
    title={t('files.upload')}
    aria-label={t('files.upload')}
    disabled={!pane.path || busy}
    onclick={actions.chooseFiles}
  >
    <Upload class="w-3.5 h-3.5" />
  </Button>
  {#if compact}
    {@render transferControls(true)}
    <div class="ml-auto flex items-center gap-0.5">
      <!-- One toggle for the two orders a narrow listing is read in.
           ArrowDownAZ and ArrowUpAZ are the glyphs for name and size,
           which is what setSort() moves between here. -->
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        title={sortLabel}
        aria-label={sortLabel}
        onclick={toggleSort}
      >
        <SortIcon class="w-3.5 h-3.5" />
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        aria-pressed={pane.showHidden}
        title={t('files.toggleHidden')}
        onclick={() => pane.toggleHidden()}
      >
        {#if pane.showHidden}
          <EyeOff class="w-3.5 h-3.5" />
        {:else}
          <Eye class="w-3.5 h-3.5" />
        {/if}
      </Button>
      <div class="relative">
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-haspopup="menu"
          aria-expanded={moreOpen}
          title={t('common.actions')}
          aria-label={t('common.actions')}
          onclick={(e) => {
            e.stopPropagation();
            moreOpen = !moreOpen;
          }}
        >
          <Ellipsis class="w-3.5 h-3.5" />
        </Button>
        {#if moreOpen}
          <div
            role="menu"
            tabindex="-1"
            aria-label={t('common.actions')}
            class="absolute right-0 top-full z-50 mt-1 w-44 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg"
            onclick={(e) => e.stopPropagation()}
            onkeydown={(e) => e.stopPropagation()}
          >
            <button
              type="button"
              role="menuitem"
              class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs hover:bg-muted disabled:pointer-events-none disabled:opacity-40"
              disabled={!pane.path || busy}
              onclick={() => pickFromMenu(actions.chooseFolder)}
            >
              <FolderUp class="w-3.5 h-3.5 shrink-0" />
              {t('files.uploadFolder')}
            </button>
            <button
              type="button"
              role="menuitem"
              class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs hover:bg-muted disabled:pointer-events-none disabled:opacity-40"
              disabled={!many() || busy}
              onclick={() => pickFromMenu(actions.download)}
            >
              <ArrowDownToLine class="w-3.5 h-3.5 shrink-0" />
              {t('files.download')}
            </button>
            <button
              type="button"
              role="menuitem"
              class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs hover:bg-muted disabled:pointer-events-none disabled:opacity-40"
              disabled={!one() || busy}
              onclick={() => pickFromMenu(() => actions.rename(single))}
            >
              <Pencil class="w-3.5 h-3.5 shrink-0" />
              {t('files.rename')}
            </button>
            <button
              type="button"
              role="menuitem"
              class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs hover:bg-muted disabled:pointer-events-none disabled:opacity-40"
              disabled={!one() || busy}
              onclick={() => pickFromMenu(() => actions.chmod(single))}
            >
              <Lock class="w-3.5 h-3.5 shrink-0" />
              {t('files.chmod')}
            </button>
            <button
              type="button"
              role="menuitem"
              class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs hover:bg-muted disabled:pointer-events-none disabled:opacity-40"
              disabled={!one() || single?.is_dir || busy}
              onclick={() => pickFromMenu(() => actions.preview(single))}
            >
              <Eye class="w-3.5 h-3.5 shrink-0" />
              {t('files.preview')}
            </button>
            <button
              type="button"
              role="menuitem"
              class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs text-destructive hover:bg-destructive/10 disabled:pointer-events-none disabled:opacity-40"
              disabled={!many() || busy}
              onclick={() => pickFromMenu(actions.askDelete)}
            >
              <Trash2 class="w-3.5 h-3.5 shrink-0" />
              {t('files.delete')}
            </button>
          </div>
        {/if}
      </div>
    </div>
  {:else}
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      title={t('files.uploadFolder')}
      aria-label={t('files.uploadFolder')}
      disabled={!pane.path || busy}
      onclick={actions.chooseFolder}
    >
      <FolderUp class="w-3.5 h-3.5" />
    </Button>
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      title={t('files.download')}
      aria-label={t('files.download')}
      disabled={!many() || busy}
      onclick={actions.download}
    >
      <ArrowDownToLine class="w-3.5 h-3.5" />
    </Button>
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      title={t('files.rename')}
      aria-label={t('files.rename')}
      disabled={!one() || busy}
      onclick={() => actions.rename(single)}
    >
      <Pencil class="w-3.5 h-3.5" />
    </Button>
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      title={t('files.chmod')}
      aria-label={t('files.chmod')}
      disabled={!one() || busy}
      onclick={() => actions.chmod(single)}
    >
      <Lock class="w-3.5 h-3.5" />
    </Button>
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      title={t('files.preview')}
      aria-label={t('files.preview')}
      disabled={!one() || single?.is_dir || busy}
      onclick={() => actions.preview(single)}
    >
      <Eye class="w-3.5 h-3.5" />
    </Button>
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      title={t('files.delete')}
      aria-label={t('files.delete')}
      disabled={!many() || busy}
      onclick={actions.askDelete}
    >
      <Trash2 class="w-3.5 h-3.5 text-destructive" />
    </Button>
    {@render transferControls(false)}
    <div class="ml-auto flex items-center gap-0.5">
      <Button
        type="button"
        variant={pane.sort === 'name' ? 'secondary' : 'ghost'}
        size="sm"
        onclick={() => pane.setSort('name')}>{t('files.sortName')}</Button
      >
      <Button
        type="button"
        variant={pane.sort === 'size' ? 'secondary' : 'ghost'}
        size="sm"
        onclick={() => pane.setSort('size')}>{t('files.sortSize')}</Button
      >
      <Button
        type="button"
        variant={pane.sort === 'time' ? 'secondary' : 'ghost'}
        size="sm"
        onclick={() => pane.setSort('time')}>{t('files.sortTime')}</Button
      >
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        class="ml-1"
        aria-pressed={pane.showHidden}
        title={t('files.toggleHidden')}
        onclick={() => pane.toggleHidden()}
      >
        {#if pane.showHidden}
          <EyeOff class="w-3.5 h-3.5" />
        {:else}
          <Eye class="w-3.5 h-3.5" />
        {/if}
      </Button>
    </div>
  {/if}
</div>
