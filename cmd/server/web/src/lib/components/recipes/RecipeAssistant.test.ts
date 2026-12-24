import type { Recipe } from '$lib/api'
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const generate = vi.fn()

vi.mock('$lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('$lib/api')>()),
  recipeApi: { generate },
}))

const { ApiError } = await import('$lib/api')
const { default: RecipeAssistant } = await import('./RecipeAssistant.svelte')

const current: Recipe = {
  version: 1,
  steps: [{ op: 'encode', format: 'webm' }],
}
const generated: Recipe = {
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

async function openAndType(text: string) {
  await fireEvent.click(
    screen.getByRole('button', { name: 'Describe it with AI' })
  )
  await fireEvent.input(screen.getByLabelText('Describe the output you want'), {
    target: { value: text },
  })
}

beforeEach(() => {
  generate.mockReset()
})

describe('RecipeAssistant', () => {
  it('is collapsed until opened', async () => {
    render(RecipeAssistant, { source: 'video', onGenerated: vi.fn() })
    const toggle = screen.getByRole('button', { name: 'Describe it with AI' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(
      screen.queryByLabelText('Describe the output you want')
    ).not.toBeInTheDocument()
    await fireEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(
      screen.getByRole('button', { name: 'Generate recipe' })
    ).toBeDisabled()
  })

  it('sends the prompt with the current recipe and returns the result', async () => {
    generate.mockResolvedValue({ recipe: generated, notes: 'Audio kept.' })
    const onGenerated = vi.fn()
    render(RecipeAssistant, {
      source: 'video',
      current: () => current,
      onGenerated,
    })
    await openAndType('  vertical for tiktok ')
    await fireEvent.click(
      screen.getByRole('button', { name: 'Generate recipe' })
    )

    await waitFor(() =>
      expect(onGenerated).toHaveBeenCalledWith(generated, 'Audio kept.')
    )
    expect(generate).toHaveBeenCalledWith({
      prompt: 'vertical for tiktok',
      source_kind: 'video',
      recipe: current,
    })
    expect(
      screen.getByText('Recipe updated from your description. Review it below.')
    ).toBeInTheDocument()
    expect(screen.getByText('Audio kept.')).toBeInTheDocument()
  })

  it('discards the result when the recipe changed meanwhile', async () => {
    let resolve!: (v: { recipe: Recipe; notes: string }) => void
    generate.mockReturnValue(new Promise((r) => (resolve = r)))
    let live: Recipe = current
    const onGenerated = vi.fn()
    render(RecipeAssistant, {
      source: 'video',
      current: () => live,
      onGenerated,
    })
    await openAndType('vertical')
    await fireEvent.click(
      screen.getByRole('button', { name: 'Generate recipe' })
    )
    live = { version: 1, steps: [{ op: 'encode', format: 'mp4' }] }
    resolve({ recipe: generated, notes: '' })

    expect(
      await screen.findByText(/The recipe changed while the AI was working/)
    ).toBeInTheDocument()
    expect(onGenerated).not.toHaveBeenCalled()
  })

  it('ignores a result that arrives after unmount', async () => {
    let resolve!: (v: { recipe: Recipe; notes: string }) => void
    generate.mockReturnValue(new Promise((r) => (resolve = r)))
    const onGenerated = vi.fn()
    const { unmount } = render(RecipeAssistant, {
      source: 'video',
      current: () => current,
      onGenerated,
    })
    await openAndType('vertical')
    await fireEvent.click(
      screen.getByRole('button', { name: 'Generate recipe' })
    )
    unmount()
    resolve({ recipe: generated, notes: '' })
    await new Promise((r) => setTimeout(r, 0))
    expect(onGenerated).not.toHaveBeenCalled()
  })

  it('submits with Ctrl+Enter', async () => {
    generate.mockResolvedValue({ recipe: generated, notes: '' })
    render(RecipeAssistant, { source: 'image', onGenerated: vi.fn() })
    await openAndType('square thumbnail')
    await fireEvent.keyDown(
      screen.getByLabelText('Describe the output you want'),
      { key: 'Enter', ctrlKey: true }
    )
    await waitFor(() => expect(generate).toHaveBeenCalledTimes(1))
  })

  it.each([
    ['ai_not_configured', 'No AI provider is set up for this workspace.', 409],
    [
      'ai_unavailable',
      'The AI service did not respond. Try again in a moment.',
      502,
    ],
    [
      'ai_recipe_invalid',
      'The AI could not turn that into a valid recipe. Try rephrasing.',
      422,
    ],
  ])('explains %s', async (code, message, status) => {
    generate.mockRejectedValue(new ApiError(status, code))
    const onGenerated = vi.fn()
    render(RecipeAssistant, { source: 'audio', onGenerated })
    await openAndType('podcast')
    await fireEvent.click(
      screen.getByRole('button', { name: 'Generate recipe' })
    )
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(message)
    expect(onGenerated).not.toHaveBeenCalled()
    const link = screen.queryByRole('link', { name: 'Set up an AI provider' })
    if (code === 'ai_not_configured') {
      expect(link).toHaveAttribute('href', '/library/settings/integrations')
    } else {
      expect(link).not.toBeInTheDocument()
    }
  })
})
