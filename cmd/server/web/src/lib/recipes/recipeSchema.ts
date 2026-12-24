/**
 * Client-side model of the recipe schema (internal/transform/recipe.go).
 *
 * The editor works on a flat RecipeDraft (one section per op, toggled on or
 * off) and converts it to and from the API's step list. The rules here mirror
 * the server so the form can hide options that do not apply and flag obvious
 * mistakes before submitting; the server remains the source of truth and
 * re-validates everything.
 */
import type {
  OutputFormat,
  Recipe,
  RecipeSourceKind,
  RecipeStep,
} from '$lib/api'

export const RECIPE_VERSION = 1

export type RecipeOp = 'fit' | 'trim' | 'watermark' | 'audio' | 'encode'
export type OutputKind = 'image' | 'video' | 'audio'
export type FitMode = 'contain' | 'cover' | 'pad'

export const FIT_MODES: readonly FitMode[] = ['contain', 'cover', 'pad']
export const AUDIO_BITRATES = [
  '64k',
  '96k',
  '128k',
  '192k',
  '256k',
  '320k',
] as const

export const LIMITS = {
  maxDimension: 8192,
  maxSeconds: 24 * 60 * 60,
  minLUFS: -70,
  maxLUFS: 0,
  defaultQuality: 85,
  defaultOpacity: 0.5,
  defaultBackground: '#000000',
  defaultLUFS: -16,
} as const

/** Output kinds reachable from each source kind. */
const SOURCE_OUTPUT_KINDS: Record<RecipeSourceKind, readonly OutputKind[]> = {
  image: ['image'],
  video: ['video', 'audio'],
  audio: ['audio'],
}

/** Output kinds each op applies to. */
const OP_KINDS: Record<RecipeOp, readonly OutputKind[]> = {
  fit: ['image', 'video'],
  watermark: ['image', 'video'],
  trim: ['video', 'audio'],
  audio: ['video', 'audio'],
  encode: ['image', 'video', 'audio'],
}

/** Optional ops in the order they are emitted (encode is always last). */
export const OPTIONAL_OPS = ['trim', 'fit', 'watermark', 'audio'] as const
export type OptionalOp = (typeof OPTIONAL_OPS)[number]

const COLOR_RE = /^#[0-9a-fA-F]{6}$/

export interface RecipeDraft {
  format: string
  /** Image quality (1-100); only used by formats that support it. */
  quality: number
  fit: {
    enabled: boolean
    mode: FitMode
    width: number | null
    height: number | null
    background: string
  }
  trim: { enabled: boolean; start: number | null; duration: number | null }
  watermark: { enabled: boolean; opacity: number }
  audio: {
    enabled: boolean
    strip: boolean
    mono: boolean
    bitrate: string
    normalize: boolean
    loudness: number
  }
  /**
   * Order of the optional ops when emitted. Order matters (a watermark applied
   * before fit is scaled with the frame), so a loaded recipe keeps its own.
   */
  order: OptionalOp[]
}

/** Field errors keyed like the server ("fit.width", "audio", "format"). */
export type DraftErrors = Partial<Record<string, string>>

export function isSourceKind(value: string): value is RecipeSourceKind {
  return value === 'image' || value === 'video' || value === 'audio'
}

/** Maps a MIME type to a recipe source kind, or null when unsupported. */
export function sourceKindOf(mimeType: string): RecipeSourceKind | null {
  const top = mimeType.split('/')[0]
  return isSourceKind(top) ? top : null
}

/** Output formats a recipe for this source kind may encode to, in registry order. */
export function formatsForSource(
  formats: readonly OutputFormat[],
  source: RecipeSourceKind
): OutputFormat[] {
  const kinds = SOURCE_OUTPUT_KINDS[source]
  return formats.filter((f) => kinds.includes(f.kind as OutputKind))
}

export function outputKindOf(
  formats: readonly OutputFormat[],
  formatId: string
): OutputKind | null {
  const f = formats.find((x) => x.id === formatId)
  return f ? (f.kind as OutputKind) : null
}

/** Whether an op can be used when encoding to the given output kind. */
export function opApplies(op: RecipeOp, kind: OutputKind | null): boolean {
  return kind !== null && OP_KINDS[op].includes(kind)
}

export function emptyDraft(format = ''): RecipeDraft {
  return {
    format,
    quality: LIMITS.defaultQuality,
    fit: {
      enabled: false,
      mode: 'contain',
      width: null,
      height: null,
      background: LIMITS.defaultBackground,
    },
    trim: { enabled: false, start: null, duration: null },
    watermark: { enabled: false, opacity: LIMITS.defaultOpacity },
    audio: {
      enabled: false,
      strip: false,
      mono: false,
      bitrate: '',
      normalize: false,
      loudness: LIMITS.defaultLUFS,
    },
    order: [...OPTIONAL_OPS],
  }
}

/** A blank draft encoding to the first format of the source's own kind. */
export function defaultDraft(
  formats: readonly OutputFormat[],
  source: RecipeSourceKind
): RecipeDraft {
  const own = formats.find((f) => f.kind === source)
  return emptyDraft(own?.id ?? formatsForSource(formats, source)[0]?.id ?? '')
}

/** Converts an API recipe into an editable draft. Unknown ops are ignored. */
export function draftFromRecipe(recipe: Recipe): RecipeDraft {
  const d = emptyDraft()
  const seen: OptionalOp[] = []
  for (const s of recipe.steps) {
    if (isOptionalOp(s.op)) seen.push(s.op)
    switch (s.op) {
      case 'encode':
        d.format = s.format ?? ''
        if (s.quality) d.quality = s.quality
        break
      case 'fit':
        d.fit = {
          enabled: true,
          mode: (s.mode as FitMode) || 'contain',
          width: s.width || null,
          height: s.height || null,
          background: s.background || LIMITS.defaultBackground,
        }
        break
      case 'trim':
        d.trim = {
          enabled: true,
          start: s.start || null,
          duration: s.duration || null,
        }
        break
      case 'watermark':
        d.watermark = {
          enabled: true,
          opacity: s.opacity || LIMITS.defaultOpacity,
        }
        break
      case 'audio':
        d.audio = {
          enabled: true,
          strip: !!s.strip,
          mono: !!s.mono,
          bitrate: s.bitrate ?? '',
          normalize: !!s.loudness_lufs,
          loudness: s.loudness_lufs || LIMITS.defaultLUFS,
        }
        break
    }
  }
  d.order = [...seen, ...OPTIONAL_OPS.filter((op) => !seen.includes(op))]
  return d
}

function isOptionalOp(op: string): op is OptionalOp {
  return (OPTIONAL_OPS as readonly string[]).includes(op)
}

/**
 * Converts a draft to the API recipe. Disabled sections, and sections that do
 * not apply to the chosen output kind, are dropped; zero values are omitted.
 */
export function draftToRecipe(
  draft: RecipeDraft,
  formats: readonly OutputFormat[]
): Recipe {
  const format = formats.find((f) => f.id === draft.format)
  const kind = (format?.kind as OutputKind | undefined) ?? null
  const build: Record<OptionalOp, () => RecipeStep | null> = {
    trim: () =>
      draft.trim.enabled
        ? compact({
            op: 'trim',
            start: draft.trim.start ?? undefined,
            duration: draft.trim.duration ?? undefined,
          })
        : null,
    fit: () =>
      draft.fit.enabled
        ? compact({
            op: 'fit',
            mode: draft.fit.mode,
            width: draft.fit.width ?? undefined,
            height: draft.fit.height ?? undefined,
            background:
              draft.fit.mode === 'pad' ? draft.fit.background : undefined,
          })
        : null,
    watermark: () =>
      draft.watermark.enabled
        ? { op: 'watermark', opacity: draft.watermark.opacity }
        : null,
    audio: () => {
      const a = draft.audio
      if (!a.enabled) return null
      return a.strip && kind === 'video'
        ? { op: 'audio', strip: true }
        : compact({
            op: 'audio',
            mono: a.mono || undefined,
            bitrate: format?.lossless ? undefined : a.bitrate || undefined,
            loudness_lufs: a.normalize ? a.loudness : undefined,
          })
    },
  }
  const steps: RecipeStep[] = []
  for (const op of draft.order) {
    if (!opApplies(op, kind)) continue
    const step = build[op]()
    if (step) steps.push(step)
  }
  const imageQuality = kind === 'image' && !!format?.supports_quality
  steps.push(
    compact({
      op: 'encode',
      format: draft.format,
      quality: imageQuality ? draft.quality : undefined,
    })
  )
  return { version: RECIPE_VERSION, steps }
}

/** Client-side checks mirroring the server; returns {} when the draft looks valid. */
export function validateDraft(
  draft: RecipeDraft,
  formats: readonly OutputFormat[],
  source: RecipeSourceKind
): DraftErrors {
  const errors: DraftErrors = {}
  const format = formats.find((f) => f.id === draft.format)
  if (!format) {
    errors.format = 'required'
    return errors
  }
  const kind = format.kind as OutputKind
  if (!SOURCE_OUTPUT_KINDS[source].includes(kind)) {
    errors.format = 'incompatible_format'
    return errors
  }
  if (kind === 'image' && format.supports_quality) {
    if (!inRange(draft.quality, 1, 100)) errors.quality = 'out_of_range'
  }
  if (draft.fit.enabled && opApplies('fit', kind)) {
    validateFit(draft.fit, errors)
  }
  if (draft.trim.enabled && opApplies('trim', kind)) {
    const { start, duration } = draft.trim
    if (start !== null && !inRange(start, 0, LIMITS.maxSeconds)) {
      errors['trim.start'] = 'out_of_range'
    }
    if (duration !== null && !inRange(duration, 0, LIMITS.maxSeconds)) {
      errors['trim.duration'] = 'out_of_range'
    }
    if (!start && !duration) errors['trim.duration'] = 'required'
  }
  if (draft.watermark.enabled && opApplies('watermark', kind)) {
    if (!inRange(draft.watermark.opacity, 0.01, 1)) {
      errors['watermark.opacity'] = 'out_of_range'
    }
  }
  if (draft.audio.enabled && opApplies('audio', kind)) {
    const a = draft.audio
    const stripping = a.strip && kind === 'video'
    if (!stripping) {
      if (a.normalize && !inRange(a.loudness, LIMITS.minLUFS, LIMITS.maxLUFS)) {
        errors['audio.loudness_lufs'] = 'out_of_range'
      }
      const hasBitrate = !!a.bitrate && !format.lossless
      if (!a.mono && !hasBitrate && !a.normalize) errors.audio = 'empty_step'
    }
  }
  return errors
}

function validateFit(fit: RecipeDraft['fit'], errors: DraftErrors) {
  const { mode, width, height, background } = fit
  if (width !== null && !inRange(width, 1, LIMITS.maxDimension)) {
    errors['fit.width'] = 'out_of_range'
  }
  if (height !== null && !inRange(height, 1, LIMITS.maxDimension)) {
    errors['fit.height'] = 'out_of_range'
  }
  if (mode === 'contain') {
    if (!width && !height) errors['fit.width'] = 'required'
  } else {
    if (!width) errors['fit.width'] = 'required'
    if (!height) errors['fit.height'] = 'required'
  }
  if (mode === 'pad' && !COLOR_RE.test(background)) {
    errors['fit.background'] = 'invalid_color'
  }
}

export interface RecipeServerError {
  /** Draft field key ("fit.width", "format", …) or "" for the whole recipe. */
  field: string
  code: string
}

/**
 * Parses a server error message of the form
 * "invalid_recipe: steps[1].width: required" (or "invalid_recipe: malformed").
 * Step indexes are resolved to draft keys using the recipe that was sent.
 */
export function parseRecipeError(
  message: string,
  sent?: Recipe
): RecipeServerError | null {
  const prefix = 'invalid_recipe: '
  if (!message.startsWith(prefix)) return null
  const rest = message.slice(prefix.length)
  const sep = rest.lastIndexOf(': ')
  if (sep < 0) return { field: '', code: rest }
  const rawField = rest.slice(0, sep)
  const code = rest.slice(sep + 2)
  const m = /^steps\[(\d+)\](?:\.(\w+))?$/.exec(rawField)
  if (!m) return { field: rawField, code }
  const step = sent?.steps[Number(m[1])]
  if (!step) return { field: '', code }
  const op = step.op
  const sub = m[2]
  if (op === 'encode')
    return { field: sub === 'quality' ? 'quality' : 'format', code }
  if (!sub || sub === 'op') return { field: op, code }
  return { field: `${op}.${sub}`, code }
}

/** A short, language-neutral summary such as "pad 1080×1920 · trim · MP4". */
export function summarizeRecipe(
  recipe: Recipe,
  formats: readonly OutputFormat[] = []
): string {
  const parts: string[] = []
  for (const s of recipe.steps) {
    switch (s.op) {
      case 'fit':
        parts.push(`${s.mode ?? 'contain'} ${dims(s.width, s.height)}`)
        break
      case 'trim':
        parts.push(
          s.duration ? `${s.start ?? 0}s +${s.duration}s` : `${s.start ?? 0}s →`
        )
        break
      case 'watermark':
        parts.push(
          `wm ${Math.round((s.opacity ?? LIMITS.defaultOpacity) * 100)}%`
        )
        break
      case 'audio':
        if (s.strip) parts.push('no audio')
        else
          parts.push(
            [
              s.mono ? 'mono' : '',
              s.bitrate ?? '',
              s.loudness_lufs ? `${s.loudness_lufs} LUFS` : '',
            ]
              .filter(Boolean)
              .join(' ')
          )
        break
      case 'encode': {
        const f = formats.find((x) => x.id === s.format)
        const label = f?.label ?? (s.format ?? '').toUpperCase()
        parts.push(s.quality ? `${label} q${s.quality}` : label)
        break
      }
    }
  }
  return parts.filter(Boolean).join(' · ')
}

function dims(w?: number, h?: number): string {
  if (w && h) return `${w}×${h}`
  if (w) return `${w}w`
  if (h) return `${h}h`
  return ''
}

function inRange(n: number, min: number, max: number): boolean {
  return Number.isFinite(n) && n >= min && n <= max
}

/** Drops undefined, 0, '' and false fields (the server treats them as unset). */
function compact(step: RecipeStep): RecipeStep {
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(step)) {
    if (v === undefined || v === 0 || v === '' || v === false) continue
    out[k] = v
  }
  return out as RecipeStep
}
