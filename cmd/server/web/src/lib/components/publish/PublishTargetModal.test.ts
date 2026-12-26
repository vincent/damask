import { fireEvent, render, screen } from '@testing-library/svelte'
import { describe, expect, it, vi } from 'vitest'

vi.mock('$lib/api/collections', () => ({
  collectionApi: { list: vi.fn().mockResolvedValue([]) },
}))
vi.mock('$lib/api/tags', () => ({
  tagApi: { list: vi.fn().mockResolvedValue([]) },
}))
vi.mock('$lib/api/custom_fields', () => ({
  fieldDefinitionApi: { list: vi.fn().mockResolvedValue([]) },
}))

const { default: PublishTargetModal } =
  await import('./PublishTargetModal.svelte')

function renderModal() {
  const onClose = vi.fn()
  render(PublishTargetModal, {
    // Nested because `target` is also a Svelte mount option.
    props: { open: true, target: null, onSave: vi.fn(), onClose },
  })
  return onClose
}

describe('PublishTargetModal', () => {
  it('keeps the form and its input on a backdrop click', async () => {
    const onClose = renderModal()
    const label = screen.getByLabelText('Label')
    await fireEvent.input(label, { target: { value: 'Marketing site' } })

    await fireEvent.click(label.closest('.fixed')!)

    expect(onClose).not.toHaveBeenCalled()
    expect(screen.getByLabelText('Label')).toHaveValue('Marketing site')
  })

  it('still closes on Escape', async () => {
    const onClose = renderModal()

    await fireEvent.keyDown(window, { key: 'Escape' })

    expect(onClose).toHaveBeenCalledOnce()
    expect(screen.queryByLabelText('Label')).not.toBeInTheDocument()
  })
})
