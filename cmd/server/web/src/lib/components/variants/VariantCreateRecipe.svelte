<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import {
    ApiError,
    recipeApi,
    type Asset,
    type Recipe,
    type SavedRecipe,
  } from '$lib/api'
  import { authStore } from '$lib/stores/auth.svelte'
  import { toastStore } from '$lib/stores/toast.svelte'
  import { variantCapabilities } from '$lib/stores/variantCapabilities.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import RecipeEditor from '$lib/components/recipes/RecipeEditor.svelte'
  import RecipeAssistant from '$lib/components/recipes/RecipeAssistant.svelte'
  import {
    defaultDraft,
    draftFromRecipe,
    draftToRecipe,
    sourceKindOf,
    summarizeRecipe,
    validateDraft,
    type DraftErrors,
    type RecipeDraft,
  } from '$lib/recipes/recipeSchema'
  import { splitRecipeApiError } from '$lib/recipes/recipeMessages'
  import { m } from '$lib/paraglide/messages'

  interface Props {
    asset: Asset
    creating: boolean
    handleCreate: (kind: string, params: Record<string, unknown>) => void
    initialParams?: Record<string, unknown> | null
  }

  let { asset, creating, handleCreate, initialParams = null }: Props = $props()

  const kind = 'recipe'
  const source = $derived(sourceKindOf(asset.mime_type))
  const formats = $derived(variantCapabilities.formats)
  const canEdit = $derived(authStore.role !== 'viewer')

  let draft = $state<RecipeDraft>(
    untrack(() =>
      initialParams && Array.isArray(initialParams.steps)
        ? draftFromRecipe(initialParams as unknown as Recipe)
        : defaultDraft(
            variantCapabilities.formats,
            sourceKindOf(asset.mime_type) ?? 'image'
          )
    )
  )

  // Saved and built-in recipes for this asset's kind.
  let recipes = $state<SavedRecipe[]>([])
  let recipesStatus = $state<'loading' | 'ready' | 'error'>('loading')
  let selectedId = $state('')

  // Validation: client errors show (and update live) after the first submit
  // attempt; server field errors show until the next submit.
  let attempted = $state(false)
  let serverErrors = $state<DraftErrors>({})
  const clientErrors = $derived(
    attempted && source ? validateDraft(draft, formats, source) : {}
  )
  const errors = $derived({ ...serverErrors, ...clientErrors })

  // Save-as-recipe form.
  let saving = $state(false)
  let showSave = $state(false)
  let saveName = $state('')
  let saveError = $state('')

  async function loadRecipes() {
    if (!source) return
    recipesStatus = 'loading'
    try {
      recipes = await recipeApi.list(source)
      recipesStatus = 'ready'
    } catch {
      recipesStatus = 'error'
    }
  }

  onMount(() => {
    void loadRecipes()
  })

  function applyRecipe(id: string) {
    selectedId = id
    serverErrors = {}
    attempted = false
    const r = recipes.find((x) => x.id === id)
    draft = r
      ? draftFromRecipe(r.recipe)
      : defaultDraft(formats, source ?? 'image')
  }

  /** Loads an AI-generated recipe into the editor for review. */
  function applyGenerated(recipe: Recipe) {
    selectedId = ''
    serverErrors = {}
    attempted = false
    draft = draftFromRecipe(recipe)
  }

  /** The current draft as a recipe, for the assistant to modify. */
  function currentRecipe(): Recipe | undefined {
    if (!source) return undefined
    return draftToRecipe(draft, formats)
  }

  /** Validates the draft; returns the API recipe or null when invalid. */
  function prepare(): Recipe | null {
    attempted = true
    serverErrors = {}
    if (!source) return null
    if (Object.keys(validateDraft(draft, formats, source)).length > 0) {
      return null
    }
    return draftToRecipe(draft, formats)
  }

  function submit() {
    const recipe = prepare()
    if (!recipe) return
    handleCreate(kind, recipe as unknown as Record<string, unknown>)
  }

  async function saveRecipe() {
    saveError = ''
    const recipe = prepare()
    if (!recipe || !source) return
    if (!saveName.trim()) {
      saveError = m.recipe_error_name_required()
      return
    }
    saving = true
    try {
      const saved = await recipeApi.create({
        name: saveName.trim(),
        source_kind: source,
        recipe,
      })
      recipes = [...recipes, saved]
      selectedId = saved.id
      showSave = false
      saveName = ''
      toastStore.show(m.recipe_saved({ name: saved.name }))
    } catch (e) {
      const msg = e instanceof ApiError ? e.message : m.recipe_save_failed()
      const split = splitRecipeApiError(msg, recipe)
      if (split.field) {
        serverErrors = { [split.field.field]: split.field.code }
      }
      saveError = split.message
    } finally {
      saving = false
    }
  }

  const builtins = $derived(recipes.filter((r) => r.builtin))
  const saved = $derived(recipes.filter((r) => !r.builtin))
  const preview = $derived(
    source ? summarizeRecipe(draftToRecipe(draft, formats), formats) : ''
  )
</script>

{#if !source}
  <p class="form-desc">{m.recipe_unsupported_asset()}</p>
{:else}
  <div class="space-y-5">
    <div class="form-header">
      <p class="form-desc">{m.recipe_tool_hint()}</p>
    </div>

    <div>
      <label for="variant-{kind}-start" class="field-label"
        >{m.recipe_start_from()}</label
      >
      {#if recipesStatus === 'error'}
        <div role="alert" class="load-error">
          <span>{m.recipe_list_failed()}</span>
          <button type="button" class="link" onclick={loadRecipes}
            >{m.retry()}</button
          >
        </div>
      {:else}
        <select
          id="variant-{kind}-start"
          class="field-input"
          value={selectedId}
          disabled={recipesStatus === 'loading' || creating}
          onchange={(e) => applyRecipe(e.currentTarget.value)}
        >
          <option value=""
            >{recipesStatus === 'loading'
              ? m.loading()
              : m.recipe_start_blank()}</option
          >
          {#if saved.length > 0}
            <optgroup label={m.recipe_group_saved()}>
              {#each saved as r (r.id)}
                <option value={r.id}>{r.name}</option>
              {/each}
            </optgroup>
          {/if}
          {#if builtins.length > 0}
            <optgroup label={m.recipe_group_builtin()}>
              {#each builtins as r (r.id)}
                <option value={r.id}>{r.name}</option>
              {/each}
            </optgroup>
          {/if}
        </select>
      {/if}
    </div>

    {#if canEdit}
      <RecipeAssistant
        {source}
        current={currentRecipe}
        disabled={creating || saving}
        onGenerated={applyGenerated}
        idPrefix="variant-recipe-ai"
      />
    {/if}

    <RecipeEditor
      {source}
      bind:draft
      {formats}
      {errors}
      disabled={creating || saving}
      idPrefix="variant-recipe"
    />

    {#if preview}
      <p class="summary" aria-live="polite">
        <span class="sr-only">{m.recipe_summary()}: </span>{preview}
      </p>
    {/if}

    <Button disabled={creating || !canEdit} onclick={submit} class="w-full">
      {creating ? m.queuing_() : m.recipe_apply()}
    </Button>

    {#if canEdit}
      {#if showSave}
        <form
          class="save-form"
          onsubmit={(e) => {
            e.preventDefault()
            void saveRecipe()
          }}
        >
          <label for="variant-{kind}-save-name" class="field-label"
            >{m.recipe_name()}</label
          >
          <input
            id="variant-{kind}-save-name"
            class="field-input"
            bind:value={saveName}
            maxlength="100"
            disabled={saving}
            aria-invalid={!!saveError}
            aria-describedby={saveError
              ? `variant-${kind}-save-error`
              : undefined}
          />
          {#if saveError}
            <p id="variant-{kind}-save-error" class="field-error" role="alert">
              {saveError}
            </p>
          {/if}
          <div class="flex gap-2">
            <Button
              variant="secondary"
              class="flex-1"
              disabled={saving}
              onclick={() => {
                showSave = false
                saveError = ''
              }}>{m.cancel()}</Button
            >
            <Button type="submit" class="flex-1" disabled={saving}
              >{m.save()}</Button
            >
          </div>
        </form>
      {:else}
        <button
          type="button"
          class="link w-full text-center"
          onclick={() => (showSave = true)}>{m.recipe_save_as()}</button
        >
      {/if}
    {/if}
  </div>
{/if}

<style>
  .form-header {
    padding-bottom: 4px;
    border-bottom: 1px solid var(--border-subtle);
  }
  .form-desc {
    font-size: 0.8125rem;
    color: var(--text-muted);
  }
  .field-label {
    display: block;
    margin-bottom: 4px;
    font-size: 0.75rem;
    font-weight: 500;
    color: var(--text-secondary);
  }
  .field-input {
    width: 100%;
    border-radius: 8px;
    border: 1px solid var(--border);
    background: var(--bg-surface);
    color: var(--text-primary);
    padding: 7px 10px;
    font-size: 0.875rem;
    outline: none;
    transition: border-color 0.12s ease;
  }
  .field-input:focus {
    border-color: var(--accent-cta);
  }
  .field-error {
    margin-top: 4px;
    font-size: 0.75rem;
    color: var(--color-red-600, #dc2626);
  }
  .summary {
    font-size: 0.75rem;
    font-family: var(--font-mono, monospace);
    color: var(--text-secondary);
    overflow-wrap: anywhere;
  }
  .save-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
    border-top: 1px solid var(--border-subtle);
    padding-top: 12px;
  }
  .link {
    font-size: 0.8125rem;
    font-weight: 500;
    color: var(--accent-cta);
    background: none;
    border: 0;
    cursor: pointer;
  }
  .link:hover {
    text-decoration: underline;
  }
  .load-error {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 0.8125rem;
    color: var(--text-secondary);
  }
</style>
