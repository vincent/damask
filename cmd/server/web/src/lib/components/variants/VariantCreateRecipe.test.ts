import type { Asset, SavedRecipe } from '$lib/api'
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

const list = vi.fn()
const create = vi.fn()
const generate = vi.fn()

vi.mock('$lib/api', async (importOriginal) => {
  const { capabilitiesFixture } =
    await import('../../../test/variantCapabilitiesFixture')
  return {
    ...(await importOriginal<typeof import('$lib/api')>()),
    variantApi: {
      capabilities: vi.fn().mockResolvedValue(capabilitiesFixture),
    },
    recipeApi: { list, create, generate },
  }
})

const { ApiError } = await import('$lib/api')
const { variantCapabilities } =
  await import('$lib/stores/variantCapabilities.svelte')
const { default: VariantCreateRecipe } =
  await import('./VariantCreateRecipe.svelte')

const video: Asset = {
  id: 'asset-1',
  workspace_id: 'workspace-1',
  original_filename: 'clip.mp4',
  mime_type: 'video/mp4',
  size: 1024,
  width: 1920,
  height: 1080,
  tags: [],
  version_count: 1,
  variant_count: 0,
  variants_rebuilding: false,
  created_at: '2026-05-19T00:00:00Z',
  updated_at: '2026-05-19T00:00:00Z',
}

const tiktok: SavedRecipe = {
  id: 'builtin:tiktok',
  name: 'TikTok',
  description: '',
  source_kind: 'video',
  builtin: true,
  recipe: {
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
  },
}

const mine: SavedRecipe = {
  id: 'r1',
  name: 'Podcast audio',
  description: '',
  source_kind: 'video',
  builtin: false,
  recipe: {
    version: 1,
    steps: [
      { op: 'audio', mono: true },
      { op: 'encode', format: 'mp3' },
    ],
  },
}

function renderTool(handleCreate = vi.fn()) {
  render(VariantCreateRecipe, { asset: video, creating: false, handleCreate })
  return handleCreate
}

beforeAll(async () => {
  await variantCapabilities.load()
})

beforeEach(() => {
  list.mockReset().mockResolvedValue([tiktok, mine])
  create.mockReset()
})

describe('VariantCreateRecipe', () => {
  it('loads recipes for the asset kind and groups them', async () => {
    renderTool()
    await waitFor(() => expect(list).toHaveBeenCalledWith('video'))
    const select = screen.getByLabelText('Start from')
    await waitFor(() =>
      expect(select.querySelectorAll('optgroup')).toHaveLength(2)
    )
    expect(screen.getByRole('option', { name: 'TikTok' })).toBeInTheDocument()
    expect(
      screen.getByRole('option', { name: 'Podcast audio' })
    ).toBeInTheDocument()
  })

  it('applies a built-in recipe and submits it as recipe params', async () => {
    const handleCreate = renderTool()
    const select = await screen.findByLabelText('Start from')
    await waitFor(() => screen.getByRole('option', { name: 'TikTok' }))
    await fireEvent.change(select, { target: { value: 'builtin:tiktok' } })

    expect(screen.getByLabelText('Width')).toHaveValue(1080)
    await fireEvent.click(
      screen.getByRole('button', { name: 'Create variant' })
    )
    expect(handleCreate).toHaveBeenCalledWith('recipe', tiktok.recipe)
  })

  it('offers audio-only output for videos and hides visual steps', async () => {
    renderTool()
    const select = await screen.findByLabelText('Start from')
    await waitFor(() => screen.getByRole('option', { name: 'Podcast audio' }))
    await fireEvent.change(select, { target: { value: 'r1' } })
    expect(screen.getByLabelText('Output Format')).toHaveValue('mp3')
    expect(screen.queryByText('Resize')).not.toBeInTheDocument()
    expect(screen.queryByText('Watermark')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Mix down to mono')).toBeChecked()
  })

  it('blocks submission and shows field errors for an invalid draft', async () => {
    const handleCreate = renderTool()
    await fireEvent.click(screen.getByLabelText('Resize'))
    await fireEvent.click(screen.getByRole('radio', { name: 'Fill' }))
    await fireEvent.click(
      screen.getByRole('button', { name: 'Create variant' })
    )

    expect(handleCreate).not.toHaveBeenCalled()
    expect(screen.getAllByText('This field is required.')).toHaveLength(2)
    expect(screen.getByLabelText('Width')).toHaveAttribute(
      'aria-invalid',
      'true'
    )
  })

  it('saves the current draft as a recipe', async () => {
    create.mockResolvedValue({ ...mine, id: 'r2', name: 'Vertical' })
    renderTool()
    await fireEvent.click(
      screen.getByRole('button', { name: 'Save as a recipe…' })
    )
    await fireEvent.input(screen.getByLabelText('Recipe name'), {
      target: { value: '  Vertical ' },
    })
    await fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(create).toHaveBeenCalledWith({
        name: 'Vertical',
        source_kind: 'video',
        recipe: { version: 1, steps: [{ op: 'encode', format: 'mp4' }] },
      })
    )
    await waitFor(() =>
      expect(screen.getByLabelText('Start from')).toHaveValue('r2')
    )
  })

  it('shows a translated error when the name is taken', async () => {
    create.mockRejectedValue(new ApiError(409, 'recipe_name_taken'))
    renderTool()
    await fireEvent.click(
      screen.getByRole('button', { name: 'Save as a recipe…' })
    )
    await fireEvent.input(screen.getByLabelText('Recipe name'), {
      target: { value: 'Dup' },
    })
    await fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(
      await screen.findByText('A recipe with this name already exists.')
    ).toBeInTheDocument()
  })

  it('maps server field errors back to the editor', async () => {
    create.mockRejectedValue(
      new ApiError(422, 'invalid_recipe: steps[0].height: out_of_range')
    )
    renderTool()
    await fireEvent.click(screen.getByLabelText('Resize'))
    await fireEvent.input(screen.getByLabelText(/Height/), {
      target: { value: '720' },
    })
    await fireEvent.click(
      screen.getByRole('button', { name: 'Save as a recipe…' })
    )
    await fireEvent.input(screen.getByLabelText('Recipe name'), {
      target: { value: 'X' },
    })
    await fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(
      await screen.findByText('This value is out of range.')
    ).toBeInTheDocument()
    expect(screen.getByLabelText(/Height/)).toHaveAttribute(
      'aria-invalid',
      'true'
    )
  })

  it('loads an AI-generated recipe into the editor', async () => {
    generate.mockResolvedValue({ recipe: tiktok.recipe, notes: '' })
    const handleCreate = renderTool()
    await fireEvent.click(
      screen.getByRole('button', { name: 'Describe it with AI' })
    )
    await fireEvent.input(
      screen.getByLabelText('Describe the output you want'),
      { target: { value: 'vertical for tiktok' } }
    )
    await fireEvent.click(
      screen.getByRole('button', { name: 'Generate recipe' })
    )
    await waitFor(() =>
      expect(screen.getByLabelText('Width')).toHaveValue(1080)
    )
    // The current draft (blank MP4 recipe) is sent for modification.
    expect(generate).toHaveBeenCalledWith({
      prompt: 'vertical for tiktok',
      source_kind: 'video',
      recipe: { version: 1, steps: [{ op: 'encode', format: 'mp4' }] },
    })
    await fireEvent.click(
      screen.getByRole('button', { name: 'Create variant' })
    )
    expect(handleCreate).toHaveBeenCalledWith('recipe', tiktok.recipe)
  })
})
