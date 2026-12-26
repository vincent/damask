<script lang="ts">
  import { formatDistanceToNow } from 'date-fns'
  import { Clock, Globe, History } from '@lucide/svelte'
  import { ApiError } from '$lib/api/client'
  import {
    publishApi,
    type PublishRun,
    type PublishTarget,
  } from '$lib/api/publish'
  import { projectsStore } from '$lib/stores/projects.svelte'
  import StatusBadge from '$lib/components/ui/StatusBadge.svelte'
  import Hint from '$lib/components/ui/Hint.svelte'
  import SectionHeading from '$lib/components/ui/SectionHeading.svelte'
  import ButtonStart from '$lib/components/ui/ButtonStart.svelte'
  import ButtonEdit from '$lib/components/ui/ButtonEdit.svelte'
  import ButtonDelete from '$lib/components/ui/ButtonDelete.svelte'
  import ButtonToggle from '$lib/components/ui/ButtonToggle.svelte'
  import Spinner from '$lib/components/ui/Spinner.svelte'

  interface Props {
    target: PublishTarget
    canManage: boolean
    canRun: boolean
    onEdit: (target: PublishTarget) => void
    onDelete: (target: PublishTarget) => void
    onToggle: (target: PublishTarget) => void
    onChange: (target: PublishTarget) => void
  }

  let {
    target,
    canManage,
    canRun,
    onEdit,
    onDelete,
    onToggle,
    onChange,
  }: Props = $props()

  const POLL_MS = 3000
  const MAX_POLL_ERRORS = 5

  let activeRun = $state<PublishRun | null>(null)
  let runError = $state('')
  let showHistory = $state(false)
  let runs = $state<PublishRun[] | null>(null)
  let historyError = $state('')

  const running = $derived(
    activeRun !== null &&
      (activeRun.status === 'pending' || activeRun.status === 'running')
  )

  // A string, so poll updates to activeRun don't restart the timer.
  const pollRunId = $derived(running ? (activeRun?.id ?? null) : null)

  // Poll the active run until it finishes; the cleanup stops the timer when
  // the run ends or the card unmounts.
  $effect(() => {
    const runId = pollRunId
    if (!runId) return
    let errors = 0
    const timer = setInterval(async () => {
      let run: PublishRun
      try {
        run = await publishApi.getRun(target.id, runId)
      } catch {
        if (++errors >= MAX_POLL_ERRORS) {
          runError = 'Lost track of the run; refresh to see its result.'
          activeRun = null
        }
        return
      }
      errors = 0
      activeRun = run
      if (run.status !== 'done' && run.status !== 'failed') return
      // Polling stops here, so a failed refresh must be shown, not retried.
      try {
        onChange(await publishApi.get(target.id))
      } catch (e: unknown) {
        runError = `The run finished, but the target could not be refreshed: ${
          e instanceof Error ? e.message : 'unknown error'
        }`
      }
      if (showHistory) loadHistory()
    }, POLL_MS)
    return () => clearInterval(timer)
  })

  async function runNow() {
    runError = ''
    try {
      activeRun = await publishApi.run(target.id)
    } catch (e: unknown) {
      runError =
        e instanceof ApiError && e.status === 409
          ? 'A run is already in progress.'
          : e instanceof Error
            ? e.message
            : 'Failed to start the run'
    }
  }

  async function loadHistory() {
    historyError = ''
    try {
      runs = await publishApi.listRuns(target.id, 10)
    } catch (e: unknown) {
      historyError = e instanceof Error ? e.message : 'Failed to load runs'
    }
  }

  function toggleHistory() {
    showHistory = !showHistory
    if (showHistory) loadHistory()
  }

  function summary(run: PublishRun) {
    const parts = [
      run.items_created && `${run.items_created} created`,
      run.items_updated && `${run.items_updated} updated`,
      run.items_deleted && `${run.items_deleted} deleted`,
      run.items_skipped && `${run.items_skipped} unchanged`,
      run.items_failed && `${run.items_failed} failed`,
    ].filter(Boolean)
    return parts.length ? parts.join(' · ') : 'Nothing to do'
  }

  const project = $derived(
    projectsStore.projects.find((p) => p.id === target.project_id) ?? null
  )

  const selectionLabel = $derived(
    {
      project: 'Whole project',
      folder: 'One folder',
      collection: 'One collection',
      tag: `Tag “${target.selection_value ?? ''}”`,
    }[target.selection_type] ?? target.selection_type
  )

  const scheduleLabel = $derived(
    target.schedule_type === 'after_quiet' && target.quiet_minutes
      ? `Auto after ${target.quiet_minutes} min quiet`
      : 'Manual'
  )

  const status = $derived<'healthy' | 'error' | 'disabled'>(
    !target.enabled
      ? 'disabled'
      : target.last_run_status === 'failed'
        ? 'error'
        : 'healthy'
  )
</script>

<div
  class="overflow-hidden rounded-xl border border-gray-100 bg-white dark:border-gray-800 dark:bg-gray-900"
>
  <div class="flex items-start gap-4 px-5 py-4">
    <div
      class="mt-0.5 flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-indigo-50 text-indigo-500 dark:bg-indigo-900/30 dark:text-indigo-400"
      aria-hidden="true"
    >
      <Globe class="h-5 w-5" />
    </div>

    <div class="min-w-0 flex-1">
      <div class="flex flex-wrap items-center gap-2">
        <SectionHeading title={target.label} />
        <Hint>WordPress</Hint>
        <StatusBadge {status} />
      </div>
      <div
        class="mt-1 flex flex-wrap items-center gap-3 text-sm text-gray-500 dark:text-gray-400"
      >
        {#if target.target?.site_url}
          <span class="truncate">→ {target.target.site_url}</span>
        {/if}
        {#if project}<span>{project.name}</span>{/if}
        <span>{selectionLabel}</span>
        <span
          >{target.rendition === 'original'
            ? 'Originals'
            : target.rendition}</span
        >
        <span>{scheduleLabel}</span>
        <span class="inline-flex items-center gap-1">
          <Clock class="h-3 w-3" aria-hidden="true" />
          {#if target.last_run_at}
            {formatDistanceToNow(new Date(target.last_run_at), {
              addSuffix: true,
            })}
          {:else}
            Never run
          {/if}
        </span>
      </div>

      <div aria-live="polite">
        {#if running && activeRun}
          <p
            class="mt-3 flex items-center gap-2 text-sm text-gray-600 dark:text-gray-300"
          >
            <Spinner size="sm" />
            {activeRun.status === 'pending' ? 'Queued…' : 'Publishing…'}
          </p>
        {:else if activeRun}
          <p class="mt-3 text-sm text-gray-600 dark:text-gray-300">
            Last run: {summary(activeRun)}
          </p>
        {/if}
        {#if runError}
          <p class="mt-2 text-sm text-red-600 dark:text-red-400">{runError}</p>
        {/if}
      </div>

      {#if target.last_error && target.last_run_status === 'failed'}
        <div
          class="mt-3 rounded-lg bg-red-50 px-4 py-3 text-sm text-red-700 dark:bg-red-900/30 dark:text-red-300"
        >
          {target.last_error}
        </div>
      {/if}

      <button
        type="button"
        class="mt-3 inline-flex items-center gap-1 text-sm text-indigo-600 hover:underline dark:text-indigo-400"
        aria-expanded={showHistory}
        onclick={toggleHistory}
      >
        <History class="h-3.5 w-3.5" aria-hidden="true" />
        {showHistory ? 'Hide history' : 'Run history'}
      </button>

      {#if showHistory}
        {#if historyError}
          <p class="mt-2 text-sm text-red-600 dark:text-red-400">
            {historyError}
          </p>
        {:else if runs === null}
          <div class="mt-2"><Spinner size="sm" /></div>
        {:else if runs.length === 0}
          <Hint class="mt-2 text-sm">No runs yet.</Hint>
        {:else}
          <ul
            class="mt-2 divide-y divide-gray-100 text-sm dark:divide-gray-800"
          >
            {#each runs as run (run.id)}
              <li class="flex flex-wrap items-baseline gap-x-3 py-1.5">
                <span
                  class="font-medium {run.status === 'failed'
                    ? 'text-red-600 dark:text-red-400'
                    : 'text-gray-900 dark:text-gray-100'}">{run.status}</span
                >
                <span class="text-gray-500 dark:text-gray-400">
                  {formatDistanceToNow(new Date(run.created_at), {
                    addSuffix: true,
                  })}
                </span>
                <span class="text-gray-600 dark:text-gray-300"
                  >{summary(run)}</span
                >
                {#if run.error}
                  <span class="w-full text-red-600 dark:text-red-400"
                    >{run.error}</span
                  >
                {/if}
              </li>
            {/each}
          </ul>
        {/if}
      {/if}
    </div>

    <div class="flex shrink-0 items-center gap-1">
      {#if canRun}
        <ButtonStart
          onclick={runNow}
          disabled={running || !target.enabled}
          title="Publish now"
        />
      {/if}
      {#if canManage}
        <ButtonToggle
          enabled={target.enabled}
          onclick={() => onToggle(target)}
          title={target.enabled ? 'Disable' : 'Enable'}
        />
        <ButtonEdit onclick={() => onEdit(target)} />
        <ButtonDelete onclick={() => onDelete(target)} />
      {/if}
    </div>
  </div>
</div>
