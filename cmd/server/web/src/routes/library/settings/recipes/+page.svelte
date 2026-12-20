<script lang="ts">
  import { onMount } from 'svelte'
  import { Copy, Plus } from '@lucide/svelte'
  import {
    ApiError,
    recipeApi,
    type RecipeSourceKind,
    type SavedRecipe,
  } from '$lib/api'
  import { authStore } from '$lib/stores/auth.svelte'
  import { toastStore } from '$lib/stores/toast.svelte'
  import { variantCapabilities } from '$lib/stores/variantCapabilities.svelte'
  import RecipeFormModal from '$lib/components/recipes/RecipeFormModal.svelte'
  import Badge from '$lib/components/ui/Badge.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import ButtonDelete from '$lib/components/ui/ButtonDelete.svelte'
  import ButtonEdit from '$lib/components/ui/ButtonEdit.svelte'
  import ConfirmModal from '$lib/components/ui/ConfirmModal.svelte'
  import EmptyState from '$lib/components/ui/EmptyState.svelte'
  import PageContainer from '$lib/components/ui/PageContainer.svelte'
  import PageHeader from '$lib/components/ui/PageHeader.svelte'
  import Spinner from '$lib/components/ui/Spinner.svelte'
  import { summarizeRecipe } from '$lib/recipes/recipeSchema'
  import { recipeApiErrorMessage } from '$lib/recipes/recipeMessages'
  import { m } from '$lib/paraglide/messages'

  type Filter = 'all' | RecipeSourceKind
  const FILTERS: readonly Filter[] = ['all', 'image', 'video', 'audio']
  const kindLabels: Record<Filter, () => string> = {
    all: m.all,
    image: m.recipe_kind_image,
    video: m.recipe_kind_video,
    audio: m.recipe_kind_audio,
  }

  let recipes = $state<SavedRecipe[]>([])
  let status = $state<'loading' | 'ready' | 'error'>('loading')
  let filter = $state<Filter>('all')

  let showForm = $state(false)
  let editing = $state<SavedRecipe | null>(null)
  let template = $state<{
    name: string
    description: string
    source_kind: RecipeSourceKind
    recipe: SavedRecipe['recipe']
  } | null>(null)
  let deleting = $state<SavedRecipe | null>(null)
  let showDelete = $state(false)

  const canEdit = $derived(authStore.role !== 'viewer')
  const formats = $derived(variantCapabilities.formats)
  const visible = $derived(
    filter === 'all' ? recipes : recipes.filter((r) => r.source_kind === filter)
  )
  const saved = $derived(visible.filter((r) => !r.builtin))
  const builtins = $derived(visible.filter((r) => r.builtin))

  async function load() {
    status = 'loading'
    try {
      recipes = await recipeApi.list()
      status = 'ready'
    } catch {
      status = 'error'
    }
  }

  // The editor needs the format registry; treat it as part of loading.
  const pageStatus = $derived(
    status === 'error' || variantCapabilities.status === 'error'
      ? 'error'
      : status === 'ready' && variantCapabilities.status === 'ready'
        ? 'ready'
        : 'loading'
  )

  function reload() {
    void variantCapabilities.load()
    if (status !== 'ready') void load()
  }

  onMount(() => {
    void variantCapabilities.load()
    void load()
  })

  function openCreate() {
    editing = null
    template = null
    showForm = true
  }

  function openEdit(r: SavedRecipe) {
    editing = r
    template = null
    showForm = true
  }

  function openDuplicate(r: SavedRecipe) {
    editing = null
    template = {
      name: m.recipe_copy_name({ name: r.name }),
      description: r.description,
      source_kind: r.source_kind,
      recipe: r.recipe,
    }
    showForm = true
  }

  function handleSaved(r: SavedRecipe) {
    const wasEditing = !!editing
    const others = recipes.filter((x) => x.id !== r.id)
    // Keep built-ins first, then saved recipes sorted by name like the API.
    const builtinList = others.filter((x) => x.builtin)
    const savedList = [...others.filter((x) => !x.builtin), r].sort((a, b) =>
      a.name.localeCompare(b.name, undefined, { sensitivity: 'base' })
    )
    recipes = [...builtinList, ...savedList]
    toastStore.show(
      wasEditing ? m.recipe_updated() : m.recipe_saved({ name: r.name })
    )
    editing = null
    template = null
  }

  async function confirmDelete() {
    const r = deleting
    deleting = null
    if (!r) return
    try {
      await recipeApi.delete(r.id)
      recipes = recipes.filter((x) => x.id !== r.id)
      toastStore.show(m.recipe_deleted())
    } catch (e) {
      toastStore.show(
        e instanceof ApiError
          ? recipeApiErrorMessage(e.message)
          : m.recipe_delete_failed(),
        'error'
      )
    }
  }
</script>

<svelte:head>
  <title>{m.recipes_title()} — Damask</title>
</svelte:head>

{#snippet recipeRow(r: SavedRecipe)}
  <li
    class="flex items-start gap-3 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-4 py-3"
  >
    <div class="min-w-0 flex-1">
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-md font-medium text-[var(--text-primary)]"
          >{r.name}</span
        >
        <Badge>{kindLabels[r.source_kind]()}</Badge>
      </div>
      {#if r.description}
        <p class="mt-0.5 text-sm text-[var(--text-secondary)]">
          {r.description}
        </p>
      {/if}
      <p class="mt-1 font-mono text-xs break-words text-[var(--text-muted)]">
        {summarizeRecipe(r.recipe, formats)}
      </p>
    </div>
    {#if canEdit}
      <div class="flex shrink-0 items-center gap-1">
        <button
          type="button"
          class="icon-btn"
          title={m.recipe_duplicate_named({ name: r.name })}
          aria-label={m.recipe_duplicate_named({ name: r.name })}
          onclick={() => openDuplicate(r)}
        >
          <Copy class="h-4 w-4" />
        </button>
        {#if !r.builtin}
          <ButtonEdit title="{m.edit()} {r.name}" onclick={() => openEdit(r)} />
          <ButtonDelete
            title="{m.delete()} {r.name}"
            onclick={() => {
              deleting = r
              showDelete = true
            }}
          />
        {/if}
      </div>
    {/if}
  </li>
{/snippet}

<PageContainer>
  <PageHeader title={m.recipes_title()} description={m.recipes_desc()}>
    {#if canEdit}
      <Button
        variant="primary"
        disabled={pageStatus !== 'ready'}
        onclick={openCreate}
      >
        {#snippet icon()}<Plus class="h-4 w-4" />{/snippet}
        {m.recipe_new()}
      </Button>
    {/if}
  </PageHeader>

  <div
    class="flex border-b border-[var(--border-subtle)] px-6"
    role="tablist"
    aria-label={m.recipe_source_kind()}
  >
    {#each FILTERS as f (f)}
      <button
        type="button"
        role="tab"
        aria-selected={filter === f}
        class="text-md relative py-3 pr-6 font-medium transition-colors
          {filter === f
          ? 'text-indigo-600 dark:text-indigo-400'
          : 'text-[var(--text-muted)] hover:text-[var(--text-secondary)]'}"
        onclick={() => (filter = f)}
      >
        {kindLabels[f]()}
        {#if filter === f}
          <span
            class="absolute right-4 bottom-0 left-0 h-0.5 rounded-t bg-indigo-600 dark:bg-indigo-400"
          ></span>
        {/if}
      </button>
    {/each}
  </div>

  <div class="mb-8 flex-1 overflow-y-auto px-6 pt-4 pb-8">
    <div class="mx-auto w-full max-w-4xl space-y-8">
      {#if pageStatus === 'loading'}
        <div class="flex justify-center py-16" role="status">
          <Spinner size="md" />
          <span class="sr-only">{m.loading()}</span>
        </div>
      {:else if pageStatus === 'error'}
        <div role="alert" class="flex flex-col items-center gap-3 py-16">
          <p class="text-sm text-[var(--text-secondary)]">
            {m.recipe_list_failed()}
          </p>
          <Button variant="secondary" onclick={reload}>{m.retry()}</Button>
        </div>
      {:else}
        <section aria-labelledby="recipes-saved-heading">
          <h2
            id="recipes-saved-heading"
            class="mb-3 text-sm font-semibold text-[var(--text-secondary)]"
          >
            {m.recipe_group_saved()}
          </h2>
          {#if saved.length === 0}
            <EmptyState
              title={m.recipes_empty_title()}
              description={m.recipes_empty_desc()}
            />
          {:else}
            <ul class="space-y-3">
              {#each saved as r (r.id)}
                {@render recipeRow(r)}
              {/each}
            </ul>
          {/if}
        </section>

        {#if builtins.length > 0}
          <section aria-labelledby="recipes-builtin-heading">
            <h2
              id="recipes-builtin-heading"
              class="mb-1 text-sm font-semibold text-[var(--text-secondary)]"
            >
              {m.recipe_group_builtin()}
            </h2>
            <p class="mb-3 text-sm text-[var(--text-muted)]">
              {m.recipes_builtin_desc()}
            </p>
            <ul class="space-y-3">
              {#each builtins as r (r.id)}
                {@render recipeRow(r)}
              {/each}
            </ul>
          </section>
        {/if}
      {/if}
    </div>
  </div>
</PageContainer>

<RecipeFormModal
  bind:open={showForm}
  {editing}
  {template}
  {formats}
  onclose={() => {
    editing = null
    template = null
  }}
  onsaved={handleSaved}
/>

<ConfirmModal
  bind:open={showDelete}
  title={m.recipe_delete_title({ name: deleting?.name ?? '' })}
  message={m.recipe_delete_message()}
  confirmLabel={m.delete()}
  onConfirm={confirmDelete}
  onCancel={() => (deleting = null)}
/>

<style>
  .icon-btn {
    display: inline-flex;
    width: 32px;
    height: 32px;
    align-items: center;
    justify-content: center;
    border-radius: 8px;
    color: var(--text-muted);
    transition:
      background 0.12s ease,
      color 0.12s ease;
  }
  .icon-btn:hover {
    background: var(--bg-elevated);
    color: var(--text-primary);
  }
  .icon-btn:focus-visible {
    outline: 2px solid var(--accent-cta);
    outline-offset: 2px;
  }
</style>
