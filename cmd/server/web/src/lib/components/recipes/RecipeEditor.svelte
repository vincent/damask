<script lang="ts">
  import type { OutputFormat, RecipeSourceKind } from '$lib/api'
  import { m } from '$lib/paraglide/messages'
  import {
    AUDIO_BITRATES,
    FIT_MODES,
    LIMITS,
    formatsForSource,
    opApplies,
    outputKindOf,
    type DraftErrors,
    type FitMode,
    type RecipeDraft,
  } from '$lib/recipes/recipeSchema'
  import { recipeErrorMessage } from '$lib/recipes/recipeMessages'

  interface Props {
    /** Asset kind the recipe applies to; decides which formats and steps are offered. */
    source: RecipeSourceKind
    draft: RecipeDraft
    /** All registry formats; filtered here by source kind. */
    formats: readonly OutputFormat[]
    errors?: DraftErrors
    disabled?: boolean
    /** Prefix for element ids, so two editors can coexist on a page. */
    idPrefix?: string
  }

  let {
    source,
    draft = $bindable(),
    formats,
    errors = {},
    disabled = false,
    idPrefix = 'recipe',
  }: Props = $props()

  const available = $derived(formatsForSource(formats, source))
  const outputKind = $derived(outputKindOf(formats, draft.format))
  const format = $derived(formats.find((f) => f.id === draft.format))
  const showQuality = $derived(
    outputKind === 'image' && !!format?.supports_quality
  )
  const stripping = $derived(draft.audio.strip && outputKind === 'video')

  const fitModeLabels: Record<FitMode, () => string> = {
    contain: m.recipe_fit_contain,
    cover: m.recipe_fit_cover,
    pad: m.recipe_fit_pad,
  }

  const id = (name: string) => `${idPrefix}-${name}`
  const errId = (key: string) => `${idPrefix}-err-${key.replace('.', '-')}`

  /** Number input binding helper: empty input becomes null. */
  function toNumber(value: string): number | null {
    if (value.trim() === '') return null
    const n = Number(value)
    return Number.isFinite(n) ? n : null
  }
</script>

{#snippet fieldError(key: string)}
  {#if errors[key]}
    <p id={errId(key)} class="field-error" role="alert">
      {recipeErrorMessage(errors[key] ?? '')}
    </p>
  {/if}
{/snippet}

<div class="recipe-editor space-y-4" data-testid="recipe-editor">
  <div>
    <label for={id('format')} class="field-label">{m.output_format()}</label>
    <select
      id={id('format')}
      class="field-input"
      bind:value={draft.format}
      {disabled}
      aria-invalid={!!errors.format}
      aria-describedby={errors.format ? errId('format') : undefined}
    >
      {#each available as f (f.id)}
        <option value={f.id}>
          {f.label}{source === 'video' && f.kind === 'audio'
            ? ` (${m.recipe_audio_only()})`
            : ''}
        </option>
      {/each}
    </select>
    {@render fieldError('format')}
  </div>

  {#if showQuality}
    <div>
      <label for={id('quality')} class="field-label"
        >{m.quality()} <span class="value">{draft.quality}</span></label
      >
      <input
        id={id('quality')}
        type="range"
        min="1"
        max="100"
        bind:value={draft.quality}
        {disabled}
        class="w-full"
      />
      {@render fieldError('quality')}
    </div>
  {/if}

  {#if opApplies('fit', outputKind)}
    <fieldset class="step" class:on={draft.fit.enabled}>
      <legend>
        <label class="step-toggle">
          <input
            type="checkbox"
            bind:checked={draft.fit.enabled}
            {disabled}
            class="checkbox"
          />
          {m.recipe_step_fit()}
        </label>
      </legend>
      {#if draft.fit.enabled}
        <div class="step-body">
          <div
            class="flex gap-2"
            role="radiogroup"
            aria-label={m.recipe_fit_mode()}
          >
            {#each FIT_MODES as mode (mode)}
              <button
                type="button"
                role="radio"
                aria-checked={draft.fit.mode === mode}
                class="toggle-btn flex-1"
                class:active={draft.fit.mode === mode}
                {disabled}
                onclick={() => (draft.fit.mode = mode)}
                >{fitModeLabels[mode]()}</button
              >
            {/each}
          </div>
          <p class="hint">
            {draft.fit.mode === 'contain'
              ? m.recipe_fit_contain_hint()
              : draft.fit.mode === 'cover'
                ? m.recipe_fit_cover_hint()
                : m.recipe_fit_pad_hint()}
          </p>
          <div class="grid grid-cols-2 gap-2">
            <div>
              <label for={id('fit-width')} class="field-label"
                >{m.width()}
                {#if draft.fit.mode === 'contain'}<span class="optional"
                    >({m.optional()})</span
                  >{/if}</label
              >
              <input
                id={id('fit-width')}
                type="number"
                inputmode="numeric"
                min="1"
                max={LIMITS.maxDimension}
                class="field-input"
                value={draft.fit.width ?? ''}
                oninput={(e) =>
                  (draft.fit.width = toNumber(e.currentTarget.value))}
                {disabled}
                aria-invalid={!!errors['fit.width']}
                aria-describedby={errors['fit.width']
                  ? errId('fit.width')
                  : undefined}
              />
              {@render fieldError('fit.width')}
            </div>
            <div>
              <label for={id('fit-height')} class="field-label"
                >{m.height()}
                {#if draft.fit.mode === 'contain'}<span class="optional"
                    >({m.optional()})</span
                  >{/if}</label
              >
              <input
                id={id('fit-height')}
                type="number"
                inputmode="numeric"
                min="1"
                max={LIMITS.maxDimension}
                class="field-input"
                value={draft.fit.height ?? ''}
                oninput={(e) =>
                  (draft.fit.height = toNumber(e.currentTarget.value))}
                {disabled}
                aria-invalid={!!errors['fit.height']}
                aria-describedby={errors['fit.height']
                  ? errId('fit.height')
                  : undefined}
              />
              {@render fieldError('fit.height')}
            </div>
          </div>
          {#if draft.fit.mode === 'pad'}
            <div>
              <label for={id('fit-background')} class="field-label"
                >{m.recipe_fit_background()}</label
              >
              <div class="flex items-center gap-2">
                <input
                  type="color"
                  class="swatch"
                  bind:value={draft.fit.background}
                  {disabled}
                  aria-label={m.recipe_fit_background()}
                />
                <input
                  id={id('fit-background')}
                  type="text"
                  class="field-input font-mono"
                  bind:value={draft.fit.background}
                  maxlength="7"
                  {disabled}
                  aria-invalid={!!errors['fit.background']}
                  aria-describedby={errors['fit.background']
                    ? errId('fit.background')
                    : undefined}
                />
              </div>
              {@render fieldError('fit.background')}
            </div>
          {/if}
          {@render fieldError('fit')}
        </div>
      {/if}
    </fieldset>
  {/if}

  {#if opApplies('trim', outputKind)}
    <fieldset class="step" class:on={draft.trim.enabled}>
      <legend>
        <label class="step-toggle">
          <input
            type="checkbox"
            bind:checked={draft.trim.enabled}
            {disabled}
            class="checkbox"
          />
          {m.recipe_step_trim()}
        </label>
      </legend>
      {#if draft.trim.enabled}
        <div class="step-body grid grid-cols-2 gap-2">
          <div>
            <label for={id('trim-start')} class="field-label"
              >{m.recipe_trim_start()}</label
            >
            <input
              id={id('trim-start')}
              type="number"
              min="0"
              step="0.1"
              class="field-input"
              value={draft.trim.start ?? ''}
              oninput={(e) =>
                (draft.trim.start = toNumber(e.currentTarget.value))}
              {disabled}
              aria-invalid={!!errors['trim.start']}
              aria-describedby={errors['trim.start']
                ? errId('trim.start')
                : undefined}
            />
            {@render fieldError('trim.start')}
          </div>
          <div>
            <label for={id('trim-duration')} class="field-label"
              >{m.recipe_trim_duration()}</label
            >
            <input
              id={id('trim-duration')}
              type="number"
              min="0"
              step="0.1"
              class="field-input"
              value={draft.trim.duration ?? ''}
              oninput={(e) =>
                (draft.trim.duration = toNumber(e.currentTarget.value))}
              {disabled}
              aria-invalid={!!errors['trim.duration']}
              aria-describedby={errors['trim.duration']
                ? errId('trim.duration')
                : undefined}
            />
            {@render fieldError('trim.duration')}
          </div>
          <p class="hint col-span-2">{m.recipe_trim_hint()}</p>
        </div>
      {/if}
    </fieldset>
  {/if}

  {#if opApplies('watermark', outputKind)}
    <fieldset class="step" class:on={draft.watermark.enabled}>
      <legend>
        <label class="step-toggle">
          <input
            type="checkbox"
            bind:checked={draft.watermark.enabled}
            {disabled}
            class="checkbox"
          />
          {m.recipe_step_watermark()}
        </label>
      </legend>
      {#if draft.watermark.enabled}
        <div class="step-body">
          <label for={id('watermark-opacity')} class="field-label"
            >{m.opacity()}
            <span class="value"
              >{Math.round(draft.watermark.opacity * 100)}%</span
            ></label
          >
          <input
            id={id('watermark-opacity')}
            type="range"
            min="0.05"
            max="1"
            step="0.05"
            bind:value={draft.watermark.opacity}
            {disabled}
            class="w-full"
          />
          <p class="hint">{m.recipe_watermark_hint()}</p>
          {@render fieldError('watermark.opacity')}
          {@render fieldError('watermark')}
        </div>
      {/if}
    </fieldset>
  {/if}

  {#if opApplies('audio', outputKind)}
    <fieldset class="step" class:on={draft.audio.enabled}>
      <legend>
        <label class="step-toggle">
          <input
            type="checkbox"
            bind:checked={draft.audio.enabled}
            {disabled}
            class="checkbox"
          />
          {m.recipe_step_audio()}
        </label>
      </legend>
      {#if draft.audio.enabled}
        <div class="step-body space-y-3">
          {#if outputKind === 'video'}
            <label class="checkbox-label">
              <input
                type="checkbox"
                bind:checked={draft.audio.strip}
                {disabled}
                class="checkbox"
              />
              {m.strip_audio()}
            </label>
          {/if}
          {#if !stripping}
            <label class="checkbox-label">
              <input
                type="checkbox"
                bind:checked={draft.audio.mono}
                {disabled}
                class="checkbox"
              />
              {m.audio_mono_label()}
            </label>
            {#if !format?.lossless}
              <div>
                <label for={id('audio-bitrate')} class="field-label"
                  >{m.recipe_audio_bitrate()}
                  <span class="optional">({m.optional()})</span></label
                >
                <select
                  id={id('audio-bitrate')}
                  class="field-input"
                  bind:value={draft.audio.bitrate}
                  {disabled}
                >
                  <option value="">{m.recipe_audio_bitrate_default()}</option>
                  {#each AUDIO_BITRATES as b (b)}
                    <option value={b}>{b}</option>
                  {/each}
                </select>
              </div>
            {/if}
            <label class="checkbox-label">
              <input
                type="checkbox"
                bind:checked={draft.audio.normalize}
                {disabled}
                class="checkbox"
              />
              {m.recipe_audio_normalize()}
            </label>
            {#if draft.audio.normalize}
              <div>
                <label for={id('audio-lufs')} class="field-label"
                  >{m.recipe_audio_loudness()}</label
                >
                <input
                  id={id('audio-lufs')}
                  type="number"
                  min={LIMITS.minLUFS}
                  max={LIMITS.maxLUFS}
                  step="1"
                  class="field-input"
                  bind:value={draft.audio.loudness}
                  {disabled}
                  aria-invalid={!!errors['audio.loudness_lufs']}
                  aria-describedby={errors['audio.loudness_lufs']
                    ? errId('audio.loudness_lufs')
                    : undefined}
                />
                {@render fieldError('audio.loudness_lufs')}
              </div>
            {/if}
          {/if}
          {@render fieldError('audio')}
        </div>
      {/if}
    </fieldset>
  {/if}
</div>

<style>
  .field-label {
    display: block;
    margin-bottom: 4px;
    font-size: 0.75rem;
    font-weight: 500;
    color: var(--text-secondary);
  }
  .optional,
  .value {
    font-weight: 400;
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
  .hint {
    font-size: 0.75rem;
    color: var(--text-muted);
  }
  .step {
    border: 1px solid var(--border-subtle);
    border-radius: 10px;
    padding: 4px 12px 8px;
    min-width: 0;
  }
  .step.on {
    border-color: var(--border);
    padding-bottom: 12px;
  }
  .step legend {
    padding: 0 4px;
  }
  .step-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8125rem;
    font-weight: 600;
    color: var(--text-primary);
    cursor: pointer;
  }
  .step-body {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 4px;
  }
  .step-body.grid {
    display: grid;
  }
  .toggle-btn {
    border-radius: 7px;
    border: 1px solid var(--border);
    background: var(--bg-surface);
    color: var(--text-secondary);
    padding: 6px 0;
    font-size: 0.8125rem;
    font-weight: 500;
    transition: all 0.1s ease;
    cursor: pointer;
  }
  .toggle-btn:hover:not(:disabled) {
    border-color: var(--accent-cta);
    color: var(--text-primary);
  }
  .toggle-btn.active {
    border-color: var(--accent-cta);
    background: oklch(93% 0.04 270);
    color: oklch(40% 0.18 270);
  }
  :global(.dark) .toggle-btn.active {
    background: oklch(30% 0.08 270 / 0.4);
    color: oklch(78% 0.12 270);
  }
  .checkbox-label {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.875rem;
    color: var(--text-primary);
    cursor: pointer;
  }
  .checkbox {
    border-radius: 4px;
    accent-color: var(--accent-cta);
  }
  .swatch {
    width: 36px;
    height: 34px;
    flex-shrink: 0;
    border-radius: 8px;
    border: 1px solid var(--border);
    background: none;
    padding: 2px;
    cursor: pointer;
  }
</style>
