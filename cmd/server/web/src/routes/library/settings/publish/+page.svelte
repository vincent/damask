<script lang="ts">
  import { onMount } from 'svelte'
  import { Globe, Plus } from '@lucide/svelte'
  import { publishApi, type PublishTarget } from '$lib/api/publish'
  import { projectsStore } from '$lib/stores/projects.svelte'
  import { authStore } from '$lib/stores/auth.svelte'
  import PublishTargetCard from '$lib/components/publish/PublishTargetCard.svelte'
  import PublishTargetModal from '$lib/components/publish/PublishTargetModal.svelte'
  import PageHeader from '$lib/components/ui/PageHeader.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import EmptyState from '$lib/components/ui/EmptyState.svelte'
  import GridSkeleton from '$lib/components/ui/GridSkeleton.svelte'
  import Feedback from '$lib/components/ui/Feedback.svelte'
  import ConfirmModal from '$lib/components/ui/ConfirmModal.svelte'

  let targets = $state<PublishTarget[]>([])
  let loading = $state(true)
  let error = $state('')
  let showModal = $state(false)
  let editing = $state<PublishTarget | null>(null)
  let confirmDelete = $state<PublishTarget | null>(null)

  const canManage = $derived(authStore.role === 'owner')
  const canRun = $derived(
    authStore.role === 'owner' || authStore.role === 'editor'
  )

  onMount(async () => {
    projectsStore.load()
    try {
      targets = await publishApi.list()
    } catch (e: unknown) {
      error = e instanceof Error ? e.message : 'Failed to load publish targets'
    } finally {
      loading = false
    }
  })

  function openCreate() {
    editing = null
    showModal = true
  }

  function openEdit(target: PublishTarget) {
    editing = target
    showModal = true
  }

  function replace(target: PublishTarget) {
    const idx = targets.findIndex((t) => t.id === target.id)
    if (idx >= 0) targets[idx] = target
    else targets = [...targets, target]
  }

  function handleSaved(target: PublishTarget) {
    replace(target)
    showModal = false
  }

  async function handleToggle(target: PublishTarget) {
    error = ''
    try {
      replace(
        await publishApi.update(target.id, {
          label: target.label,
          selection_type: target.selection_type,
          selection_value: target.selection_value,
          rendition: target.rendition,
          field_map: target.field_map,
          delete_remote: target.delete_remote,
          schedule_type: target.schedule_type,
          quiet_minutes: target.quiet_minutes,
          enabled: !target.enabled,
        })
      )
    } catch (e: unknown) {
      error = e instanceof Error ? e.message : 'Failed to update'
    }
  }

  async function doDelete() {
    const target = confirmDelete
    confirmDelete = null
    if (!target) return
    error = ''
    try {
      await publishApi.delete(target.id)
      targets = targets.filter((t) => t.id !== target.id)
    } catch (e: unknown) {
      error = e instanceof Error ? e.message : 'Failed to delete'
    }
  }
</script>

<svelte:head>
  <title>Publish — Damask</title>
</svelte:head>

<div class="flex flex-1 flex-col overflow-hidden">
  <PageHeader
    title="Publish"
    description="Keep a CMS media library in sync with your project assets, including metadata such as alt text."
  >
    {#if canManage}
      <Button variant="primary" onclick={openCreate}>
        {#snippet icon()}<Plus class="h-4 w-4" />{/snippet}
        New target
      </Button>
    {/if}
  </PageHeader>

  <div class="flex-1 overflow-y-auto px-6 py-6">
    {#if error}
      <Feedback {error} class="mx-0 mt-0 mb-4 max-w-2xl" />
    {/if}
    {#if loading}
      <GridSkeleton lines={3} />
    {:else if targets.length === 0}
      <EmptyState
        title="Nothing published yet"
        description={canManage
          ? 'Connect a WordPress site to copy a project, folder, collection or tag into its media library.'
          : 'A workspace owner can connect a WordPress site here.'}
      >
        {#snippet action()}
          {#if canManage}
            <Button variant="primary" onclick={openCreate}>
              {#snippet icon()}<Globe class="h-4 w-4" />{/snippet}
              Connect WordPress
            </Button>
          {/if}
        {/snippet}
      </EmptyState>
    {:else}
      <div class="max-w-2xl space-y-3">
        {#each targets as target (target.id)}
          <PublishTargetCard
            {target}
            {canManage}
            {canRun}
            onEdit={openEdit}
            onDelete={(t) => (confirmDelete = t)}
            onToggle={handleToggle}
            onChange={replace}
          />
        {/each}
      </div>
    {/if}
  </div>
</div>

{#if showModal}
  <!-- Keyed so the form re-seeds from the target each time it opens. -->
  {#key editing?.id ?? 'new'}
    <PublishTargetModal
      bind:open={showModal}
      target={editing}
      onSave={handleSaved}
      onClose={() => (showModal = false)}
    />
  {/key}
{/if}

<ConfirmModal
  open={confirmDelete !== null}
  title="Delete publish target?"
  message="Damask stops syncing. Media already in WordPress is not deleted."
  confirmLabel="Delete"
  onConfirm={doDelete}
  onCancel={() => (confirmDelete = null)}
/>
