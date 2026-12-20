import type { SavedRecipe } from '$lib/api'
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { capabilitiesFixture } from '../../../test/variantCapabilitiesFixture'

const create = vi.fn()
const update = vi.fn()

vi.mock('$lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('$lib/api')>()),
  recipeApi: { create, update },
}))

const { default: RecipeFormModal } = await import('./RecipeFormModal.svelte')

const formats = capabilitiesFixture.formats

const saved: SavedRecipe = {
  id: 'r1',
  name: 'Thumb',
  description: 'square',
  source_kind: 'image',
  builtin: false,
  recipe: {
    version: 1,
    steps: [
      { op: 'fit', mode: 'cover', width: 256, height: 256 },
      { op: 'encode', format: 'jpeg', quality: 80 },
    ],
  },
}

beforeEach(() => {
  create.mockReset()
  update.mockReset()
})

describe('RecipeFormModal', () => {
  it('creates a recipe for the chosen source kind', async () => {
    const onsaved = vi.fn()
    create.mockImplementation(async (p) => ({ ...saved, ...p, id: 'new' }))
    render(RecipeFormModal, {
      open: true,
      editing: null,
      formats,
      onclose: vi.fn(),
      onsaved,
    })

    await fireEvent.input(screen.getByLabelText('Recipe name'), {
      target: { value: 'Audio only' },
    })
    await fireEvent.change(screen.getByLabelText('Applies to'), {
      target: { value: 'video' },
    })
    // Switching kind resets the image format to one the video can reach.
    expect(screen.getByLabelText('Output Format')).toHaveValue('mp4')
    await fireEvent.change(screen.getByLabelText('Output Format'), {
      target: { value: 'mp3' },
    })
    await fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(create).toHaveBeenCalledWith({
        name: 'Audio only',
        description: '',
        source_kind: 'video',
        recipe: { version: 1, steps: [{ op: 'encode', format: 'mp3' }] },
      })
    )
    expect(onsaved).toHaveBeenCalled()
  })

  it('edits a recipe without changing its source kind', async () => {
    update.mockResolvedValue(saved)
    render(RecipeFormModal, {
      open: true,
      editing: saved,
      formats,
      onclose: vi.fn(),
      onsaved: vi.fn(),
    })

    expect(screen.getByLabelText('Recipe name')).toHaveValue('Thumb')
    expect(screen.getByLabelText('Applies to')).toBeDisabled()
    expect(screen.getByLabelText('Width')).toHaveValue(256)

    await fireEvent.input(screen.getByLabelText('Width'), {
      target: { value: '512' },
    })
    await fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith('r1', {
        name: 'Thumb',
        description: 'square',
        recipe: {
          version: 1,
          steps: [
            { op: 'fit', mode: 'cover', width: 512, height: 256 },
            { op: 'encode', format: 'jpeg', quality: 80 },
          ],
        },
      })
    )
  })

  it('requires a name', async () => {
    render(RecipeFormModal, {
      open: true,
      editing: null,
      formats,
      onclose: vi.fn(),
      onsaved: vi.fn(),
    })
    await fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(
      await screen.findByText('Enter a name for the recipe.')
    ).toBeInTheDocument()
    expect(create).not.toHaveBeenCalled()
  })
})
