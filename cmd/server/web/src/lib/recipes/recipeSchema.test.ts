import type { Recipe } from '$lib/api'
import { describe, expect, it } from 'vitest'
import { capabilitiesFixture } from '../../test/variantCapabilitiesFixture'
import {
  defaultDraft,
  draftFromRecipe,
  draftToRecipe,
  emptyDraft,
  formatsForSource,
  parseRecipeError,
  sourceKindOf,
  summarizeRecipe,
  validateDraft,
} from './recipeSchema'

const formats = capabilitiesFixture.formats

describe('formatsForSource', () => {
  it.each([
    ['image', ['jpeg', 'png', 'webp', 'tiff']],
    ['video', ['mp4', 'webm', 'mp3', 'flac']],
    ['audio', ['mp3', 'flac']],
  ] as const)('%s sources', (source, want) => {
    expect(formatsForSource(formats, source).map((f) => f.id)).toEqual(want)
  })
})

describe('sourceKindOf', () => {
  it.each([
    ['image/png', 'image'],
    ['video/mp4', 'video'],
    ['audio/mpeg', 'audio'],
    ['application/pdf', null],
  ])('%s → %s', (mime, want) => {
    expect(sourceKindOf(mime)).toBe(want)
  })
})

describe('defaultDraft', () => {
  it('encodes to the first format of the source kind', () => {
    expect(defaultDraft(formats, 'video').format).toBe('mp4')
    expect(defaultDraft(formats, 'audio').format).toBe('mp3')
    expect(defaultDraft(formats, 'image').format).toBe('jpeg')
  })
})

describe('draft ↔ recipe', () => {
  it('round-trips a built-in recipe', () => {
    const tiktok: Recipe = {
      version: 1,
      steps: [
        {
          op: 'fit',
          mode: 'pad',
          width: 1080,
          height: 1920,
          background: '#000000',
        },
        { op: 'encode', format: 'mp4' },
      ],
    }
    expect(draftToRecipe(draftFromRecipe(tiktok), formats)).toEqual(tiktok)
  })

  it('round-trips every op and keeps encode last', () => {
    const r: Recipe = {
      version: 1,
      steps: [
        { op: 'trim', start: 2, duration: 5 },
        { op: 'fit', mode: 'cover', width: 640, height: 360 },
        { op: 'watermark', opacity: 0.3 },
        { op: 'audio', mono: true, bitrate: '128k', loudness_lufs: -14 },
        { op: 'encode', format: 'webm' },
      ],
    }
    expect(draftToRecipe(draftFromRecipe(r), formats)).toEqual(r)
  })

  it('keeps the step order of a loaded recipe', () => {
    const r: Recipe = {
      version: 1,
      steps: [
        { op: 'watermark', opacity: 0.5 },
        { op: 'fit', mode: 'contain', width: 800, height: 600 },
        { op: 'encode', format: 'png' },
      ],
    }
    const d = draftFromRecipe(r)
    expect(draftToRecipe(d, formats)).toEqual(r)
    // Enabling another op later appends it after the recipe's own ops.
    d.trim = { enabled: true, start: 1, duration: 2 }
    expect(
      draftToRecipe({ ...d, format: 'mp4' }, formats).steps.map((s) => s.op)
    ).toEqual(['watermark', 'fit', 'trim', 'encode'])
  })

  it('sets image quality only for formats that support it', () => {
    const d = emptyDraft('jpeg')
    d.quality = 70
    expect(draftToRecipe(d, formats).steps).toEqual([
      { op: 'encode', format: 'jpeg', quality: 70 },
    ])
    d.format = 'png'
    expect(draftToRecipe(d, formats).steps).toEqual([
      { op: 'encode', format: 'png' },
    ])
  })

  it('drops steps that do not apply to the output kind', () => {
    const d = emptyDraft('mp3')
    d.fit = { ...d.fit, enabled: true, width: 100 }
    d.watermark.enabled = true
    d.audio = { ...d.audio, enabled: true, strip: true, mono: true }
    // Audio output: no fit or watermark, and strip only applies to video.
    expect(draftToRecipe(d, formats).steps).toEqual([
      { op: 'audio', mono: true },
      { op: 'encode', format: 'mp3' },
    ])
  })

  it('omits the pad color unless the mode is pad, and bitrate for lossless', () => {
    const d = emptyDraft('flac')
    d.audio = { ...d.audio, enabled: true, bitrate: '320k', mono: true }
    expect(draftToRecipe(d, formats).steps[0]).toEqual({
      op: 'audio',
      mono: true,
    })

    const v = emptyDraft('mp4')
    v.fit = { ...v.fit, enabled: true, mode: 'cover', width: 10, height: 10 }
    expect(draftToRecipe(v, formats).steps[0]).toEqual({
      op: 'fit',
      mode: 'cover',
      width: 10,
      height: 10,
    })
  })
})

describe('validateDraft', () => {
  it('accepts a minimal recipe', () => {
    expect(validateDraft(emptyDraft('png'), formats, 'image')).toEqual({})
  })

  it('rejects formats the source cannot reach', () => {
    expect(validateDraft(emptyDraft('mp4'), formats, 'image')).toEqual({
      format: 'incompatible_format',
    })
    expect(validateDraft(emptyDraft(''), formats, 'image')).toEqual({
      format: 'required',
    })
  })

  it('checks fit dimensions per mode', () => {
    const d = emptyDraft('jpeg')
    d.fit.enabled = true
    expect(validateDraft(d, formats, 'image')).toEqual({
      'fit.width': 'required',
    })
    d.fit.height = 300
    expect(validateDraft(d, formats, 'image')).toEqual({})
    d.fit.mode = 'cover'
    expect(validateDraft(d, formats, 'image')).toEqual({
      'fit.width': 'required',
    })
    d.fit.width = 9000
    expect(validateDraft(d, formats, 'image')).toEqual({
      'fit.width': 'out_of_range',
    })
    d.fit = { ...d.fit, mode: 'pad', width: 100, background: 'red' }
    expect(validateDraft(d, formats, 'image')).toEqual({
      'fit.background': 'invalid_color',
    })
  })

  it('requires a trim start or duration', () => {
    const d = emptyDraft('mp4')
    d.trim.enabled = true
    expect(validateDraft(d, formats, 'video')).toEqual({
      'trim.duration': 'required',
    })
    d.trim.start = 3
    expect(validateDraft(d, formats, 'video')).toEqual({})
  })

  it('flags an empty audio step, except when stripping video audio', () => {
    const d = emptyDraft('flac')
    d.audio = { ...d.audio, enabled: true, bitrate: '192k' }
    // Bitrate does not count for a lossless format.
    expect(validateDraft(d, formats, 'audio')).toEqual({ audio: 'empty_step' })
    d.audio.normalize = true
    d.audio.loudness = -80
    expect(validateDraft(d, formats, 'audio')).toEqual({
      'audio.loudness_lufs': 'out_of_range',
    })

    const v = emptyDraft('mp4')
    v.audio = { ...v.audio, enabled: true, strip: true }
    expect(validateDraft(v, formats, 'video')).toEqual({})
  })

  it('ignores disabled and inapplicable sections', () => {
    const d = emptyDraft('png')
    d.trim.enabled = true // not applicable to images
    d.fit.width = -1 // fit disabled
    expect(validateDraft(d, formats, 'image')).toEqual({})
  })
})

describe('parseRecipeError', () => {
  const sent: Recipe = {
    version: 1,
    steps: [
      { op: 'fit', mode: 'cover', width: 10 },
      { op: 'audio' },
      { op: 'encode', format: 'mp4', quality: 5 },
    ],
  }

  it.each([
    [
      'invalid_recipe: steps[0].height: required',
      { field: 'fit.height', code: 'required' },
    ],
    [
      'invalid_recipe: steps[1]: empty_step',
      { field: 'audio', code: 'empty_step' },
    ],
    [
      'invalid_recipe: steps[2].format: incompatible_format',
      { field: 'format', code: 'incompatible_format' },
    ],
    [
      'invalid_recipe: steps[2].quality: not_supported_for_format',
      { field: 'quality', code: 'not_supported_for_format' },
    ],
    [
      'invalid_recipe: steps[9].op: duplicate_op',
      { field: '', code: 'duplicate_op' },
    ],
    ['invalid_recipe: malformed', { field: '', code: 'malformed' }],
    [
      'invalid_recipe: version: unsupported_version',
      { field: 'version', code: 'unsupported_version' },
    ],
  ])('%s', (message, want) => {
    expect(parseRecipeError(message, sent)).toEqual(want)
  })

  it('ignores other errors', () => {
    expect(parseRecipeError('recipe_name_taken')).toBeNull()
  })
})

describe('summarizeRecipe', () => {
  it('describes each step', () => {
    const r: Recipe = {
      version: 1,
      steps: [
        { op: 'trim', start: 1, duration: 4 },
        { op: 'fit', mode: 'pad', width: 1080, height: 1920 },
        { op: 'audio', strip: true },
        { op: 'encode', format: 'mp4' },
      ],
    }
    expect(summarizeRecipe(r, formats)).toBe(
      '1s +4s · pad 1080×1920 · no audio · MP4'
    )
    expect(
      summarizeRecipe({
        version: 1,
        steps: [
          { op: 'fit', mode: 'contain', height: 720 },
          { op: 'encode', format: 'jpeg', quality: 80 },
        ],
      })
    ).toBe('contain 720h · JPEG q80')
  })
})
