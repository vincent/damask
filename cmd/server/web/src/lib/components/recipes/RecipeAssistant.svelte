<script lang="ts">
  import { onDestroy } from 'svelte'
  import { Sparkles } from '@lucide/svelte'
  import {
    ApiError,
    recipeApi,
    type Recipe,
    type RecipeSourceKind,
  } from '$lib/api'
  import { m } from '$lib/paraglide/messages'

  interface Props {
    source: RecipeSourceKind
    /** The recipe being edited; the assistant modifies it when asked for a change. */
    current?: () => Recipe | undefined
    disabled?: boolean
    /** Called with the validated (unsaved) recipe; the caller loads it into the editor. */
    onGenerated: (recipe: Recipe, notes: string) => void
    /** Prefix for element ids, so two assistants can coexist on a page. */
    idPrefix?: string
  }

  let {
    source,
    current,
    disabled = false,
    onGenerated,
    idPrefix = 'recipe-ai',
  }: Props = $props()

  const MAX_PROMPT = 1000

  let open = $state(false)
  let prompt = $state('')
  let generating = $state(false)
  let error = $state<{ message: string; configure?: boolean } | null>(null)
  let notes = $state('')
  let done = $state(false)
  // Bumped on every request and on destroy: a response is applied only while
  // it is still the latest one and the editor has not moved on meanwhile.
  let run = 0
  onDestroy(() => run++)

  function snapshot(): string {
    return JSON.stringify({ source, recipe: current?.() ?? null })
  }

  const placeholders: Record<RecipeSourceKind, () => string> = {
    image: m.recipe_ai_placeholder_image,
    video: m.recipe_ai_placeholder_video,
    audio: m.recipe_ai_placeholder_audio,
  }

  function errorFor(e: unknown): { message: string; configure?: boolean } {
    if (!(e instanceof ApiError)) return { message: m.recipe_ai_failed() }
    switch (e.message) {
      case 'ai_not_configured':
        return { message: m.recipe_ai_not_configured(), configure: true }
      case 'ai_unavailable':
        return { message: m.recipe_ai_unavailable() }
      case 'ai_recipe_invalid':
        return { message: m.recipe_ai_invalid() }
      case 'prompt_too_long':
        return { message: m.recipe_ai_prompt_too_long() }
      default:
        return { message: m.recipe_ai_failed() }
    }
  }

  async function generate() {
    const text = prompt.trim()
    if (!text || generating) return
    const id = ++run
    const before = snapshot()
    generating = true
    error = null
    notes = ''
    done = false
    try {
      const out = await recipeApi.generate({
        prompt: text,
        source_kind: source,
        recipe: current?.(),
      })
      if (id !== run) return
      if (snapshot() !== before) {
        error = { message: m.recipe_ai_stale() }
        return
      }
      notes = out.notes
      done = true
      onGenerated(out.recipe, out.notes)
    } catch (e) {
      if (id === run) error = errorFor(e)
    } finally {
      if (id === run) generating = false
    }
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
      e.preventDefault()
      void generate()
    }
  }
</script>

<div class="assistant" class:open>
  <button
    type="button"
    class="toggle"
    aria-expanded={open}
    aria-controls="{idPrefix}-panel"
    {disabled}
    onclick={() => (open = !open)}
  >
    <Sparkles class="h-4 w-4" aria-hidden="true" />
    {m.recipe_ai_toggle()}
  </button>

  {#if open}
    <div id="{idPrefix}-panel" class="panel">
      <label for="{idPrefix}-prompt" class="field-label"
        >{m.recipe_ai_prompt_label()}</label
      >
      <textarea
        id="{idPrefix}-prompt"
        class="field-input"
        rows="3"
        maxlength={MAX_PROMPT}
        placeholder={placeholders[source]()}
        bind:value={prompt}
        disabled={disabled || generating}
        aria-describedby="{idPrefix}-hint"
        onkeydown={onKeydown}
      ></textarea>
      <p id="{idPrefix}-hint" class="hint">{m.recipe_ai_hint()}</p>

      <button
        type="button"
        class="generate"
        disabled={disabled || generating || !prompt.trim()}
        aria-busy={generating}
        onclick={generate}
      >
        {generating ? m.recipe_ai_generating() : m.recipe_ai_generate()}
      </button>

      {#if error}
        <p class="error" role="alert">
          {error.message}
          {#if error.configure}
            <a href="/library/settings/integrations"
              >{m.recipe_ai_configure_link()}</a
            >
          {/if}
        </p>
      {/if}
      <div role="status" aria-live="polite">
        {#if done}
          <p class="done">{m.recipe_ai_done()}</p>
          {#if notes}
            <p class="notes">{notes}</p>
          {/if}
        {/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .assistant {
    border: 1px dashed var(--border);
    border-radius: 10px;
    padding: 6px 10px;
  }
  .assistant.open {
    border-style: solid;
    padding-bottom: 12px;
  }
  .toggle {
    display: flex;
    width: 100%;
    align-items: center;
    gap: 6px;
    border: 0;
    background: none;
    padding: 4px 0;
    font-size: 0.8125rem;
    font-weight: 600;
    color: var(--accent-cta);
    cursor: pointer;
  }
  .toggle:disabled {
    cursor: not-allowed;
    opacity: 0.5;
  }
  .toggle:focus-visible,
  .generate:focus-visible {
    outline: 2px solid var(--accent-cta);
    outline-offset: 2px;
  }
  .panel {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 6px;
  }
  .field-label {
    font-size: 0.75rem;
    font-weight: 500;
    color: var(--text-secondary);
  }
  .field-input {
    width: 100%;
    resize: vertical;
    border-radius: 8px;
    border: 1px solid var(--border);
    background: var(--bg-surface);
    color: var(--text-primary);
    padding: 7px 10px;
    font-size: 0.875rem;
    outline: none;
  }
  .field-input:focus {
    border-color: var(--accent-cta);
  }
  .hint,
  .notes {
    font-size: 0.75rem;
    color: var(--text-muted);
  }
  .generate {
    align-self: flex-start;
    border-radius: 8px;
    border: 1px solid var(--accent-cta);
    background: var(--bg-surface);
    color: var(--text-primary);
    padding: 5px 12px;
    font-size: 0.8125rem;
    font-weight: 500;
    cursor: pointer;
  }
  .generate:disabled {
    cursor: not-allowed;
    opacity: 0.5;
  }
  .error {
    font-size: 0.75rem;
    color: var(--color-red-600, #dc2626);
  }
  :global(.dark) .error {
    color: var(--color-red-400, #f87171);
  }
  .error a {
    margin-left: 4px;
    text-decoration: underline;
  }
  .done {
    font-size: 0.75rem;
    color: var(--text-secondary);
  }
</style>
