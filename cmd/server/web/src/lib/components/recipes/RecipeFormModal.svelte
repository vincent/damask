<script lang="ts">
  import { untrack } from 'svelte'
  import {
    ApiError,
    recipeApi,
    type OutputFormat,
    type Recipe,
    type RecipeSourceKind,
    type SavedRecipe,
  } from '$lib/api'
  import Modal from '$lib/components/ui/Modal.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import RecipeEditor from './RecipeEditor.svelte'
  import RecipeAssistant from './RecipeAssistant.svelte'
  import {
    defaultDraft,
    draftFromRecipe,
    draftToRecipe,
    formatsForSource,
    validateDraft,
    type DraftErrors,
    type RecipeDraft,
  } from '$lib/recipes/recipeSchema'
  import { splitRecipeApiError } from '$lib/recipes/recipeMessages'
  import { m } from '$lib/paraglide/messages'

  interface Props {
    open?: boolean
    /** Recipe being edited; null to create. */
    editing: SavedRecipe | null
    /** Prefills a new recipe (e.g. duplicating a built-in). Ignored when editing. */
    template?: {
      name: string
      description: string
      source_kind: RecipeSourceKind
      recipe: Recipe
    } | null
    formats: readonly OutputFormat[]
    onclose: () => void
    onsaved: (recipe: SavedRecipe) => void
  }

  let {
    open = $bindable(false),
    editing,
    template = null,
    formats,
    onclose,
    onsaved,
  }: Props = $props()

  const KINDS: readonly RecipeSourceKind[] = ['image', 'video', 'audio']
  const kindLabels: Record<RecipeSourceKind, () => string> = {
    image: m.recipe_kind_image,
    video: m.recipe_kind_video,
    audio: m.recipe_kind_audio,
  }

  let name = $state('')
  let description = $state('')
  let source = $state<RecipeSourceKind>('image')
  let draft = $state<RecipeDraft>(defaultDraft([], 'image'))
  let attempted = $state(false)
  let serverErrors = $state<DraftErrors>({})
  let formError = $state('')
  let nameError = $state('')
  let saving = $state(false)

  // Reset the form each time the modal opens (and only then: later changes
  // to the props must not wipe what the user typed).
  $effect(() => {
    if (open) untrack(reset)
  })

  function reset() {
    const base = editing ?? template
    name = base?.name ?? ''
    description = base?.description ?? ''
    source = base?.source_kind ?? 'image'
    draft = base ? draftFromRecipe(base.recipe) : defaultDraft(formats, 'image')
    attempted = false
    serverErrors = {}
    formError = ''
    nameError = ''
  }

  const clientErrors = $derived(
    attempted ? validateDraft(draft, formats, source) : {}
  )
  const errors = $derived({ ...serverErrors, ...clientErrors })

  function changeSource(next: RecipeSourceKind) {
    source = next
    // Keep the chosen format when it is still reachable; otherwise reset.
    if (!formatsForSource(formats, next).some((f) => f.id === draft.format)) {
      draft.format = defaultDraft(formats, next).format
    }
  }

  async function save() {
    attempted = true
    serverErrors = {}
    formError = ''
    nameError = name.trim() ? '' : m.recipe_error_name_required()
    if (nameError || Object.keys(validateDraft(draft, formats, source)).length)
      return
    const recipe = draftToRecipe(draft, formats)
    saving = true
    try {
      const saved = editing
        ? await recipeApi.update(editing.id, {
            name: name.trim(),
            description: description.trim(),
            recipe,
          })
        : await recipeApi.create({
            name: name.trim(),
            description: description.trim(),
            source_kind: source,
            recipe,
          })
      onsaved(saved)
      open = false
    } catch (e) {
      const msg = e instanceof ApiError ? e.message : m.recipe_save_failed()
      const split = splitRecipeApiError(msg, recipe)
      if (split.field) {
        serverErrors = { [split.field.field]: split.field.code }
      }
      if (msg === 'recipe_name_taken' || msg.startsWith('name_')) {
        nameError = split.message
      } else {
        formError = split.message
      }
    } finally {
      saving = false
    }
  }
</script>

<Modal bind:open {onclose}>
  <form
    class="p-6"
    onsubmit={(e) => {
      e.preventDefault()
      void save()
    }}
    aria-labelledby="recipe-form-title"
  >
    <h2
      id="recipe-form-title"
      class="mb-4 text-base font-semibold text-[var(--text-primary)]"
    >
      {editing ? m.recipe_edit_title() : m.recipe_new_title()}
    </h2>

    <div class="grid gap-6 md:grid-cols-2">
      <div class="space-y-4">
        <div>
          <label for="recipe-form-name" class="field-label"
            >{m.recipe_name()}</label
          >
          <input
            id="recipe-form-name"
            class="field-input"
            bind:value={name}
            maxlength="100"
            aria-required="true"
            disabled={saving}
            aria-invalid={!!nameError}
            aria-describedby={nameError ? 'recipe-form-name-error' : undefined}
          />
          {#if nameError}
            <p id="recipe-form-name-error" class="field-error" role="alert">
              {nameError}
            </p>
          {/if}
        </div>
        <div>
          <label for="recipe-form-description" class="field-label"
            >{m.description()}
            <span class="optional">({m.optional()})</span></label
          >
          <textarea
            id="recipe-form-description"
            class="field-input"
            rows="3"
            bind:value={description}
            maxlength="500"
            disabled={saving}
          ></textarea>
        </div>
        <div>
          <label for="recipe-form-kind" class="field-label"
            >{m.recipe_source_kind()}</label
          >
          <select
            id="recipe-form-kind"
            class="field-input"
            value={source}
            disabled={saving || !!editing}
            aria-describedby={editing ? 'recipe-form-kind-hint' : undefined}
            onchange={(e) =>
              changeSource(e.currentTarget.value as RecipeSourceKind)}
          >
            {#each KINDS as k (k)}
              <option value={k}>{kindLabels[k]()}</option>
            {/each}
          </select>
          {#if editing}
            <p id="recipe-form-kind-hint" class="hint">
              {m.recipe_source_kind_locked()}
            </p>
          {/if}
        </div>

        <RecipeAssistant
          {source}
          current={() => draftToRecipe(draft, formats)}
          disabled={saving}
          onGenerated={(recipe) => {
            serverErrors = {}
            attempted = false
            draft = draftFromRecipe(recipe)
          }}
          idPrefix="recipe-form-ai"
        />
      </div>

      <RecipeEditor
        {source}
        bind:draft
        {formats}
        {errors}
        disabled={saving}
        idPrefix="recipe-form"
      />
    </div>

    {#if formError}
      <p class="field-error mt-4" role="alert">{formError}</p>
    {/if}

    <div class="mt-6 flex justify-end gap-2">
      <Button
        variant="secondary"
        disabled={saving}
        onclick={() => {
          open = false
          onclose()
        }}>{m.cancel()}</Button
      >
      <Button type="submit" loading={saving} disabled={saving}
        >{m.save()}</Button
      >
    </div>
  </form>
</Modal>

<style>
  .field-label {
    display: block;
    margin-bottom: 4px;
    font-size: 0.75rem;
    font-weight: 500;
    color: var(--text-secondary);
  }
  .optional {
    font-weight: 400;
    color: var(--text-muted);
  }
  .hint {
    margin-top: 4px;
    font-size: 0.75rem;
    color: var(--text-muted);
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
  .field-input[aria-invalid='true'] {
    border-color: var(--color-red-500, #ef4444);
  }
  .field-error {
    margin-top: 4px;
    font-size: 0.75rem;
    color: var(--color-red-600, #dc2626);
  }
  :global(.dark) .field-error {
    color: var(--color-red-400, #f87171);
  }
</style>
