import { fireEvent, render, screen } from '@testing-library/svelte'
import { createRawSnippet } from 'svelte'
import { describe, expect, it, vi } from 'vitest'
import Modal from './Modal.svelte'

const children = createRawSnippet(() => ({
  render: () => '<p>Modal content</p>',
}))

function backdrop() {
  return screen.getByText('Modal content').closest('.fixed')!
}

describe('Modal', () => {
  it('closes on a backdrop click by default', async () => {
    const onclose = vi.fn()
    render(Modal, { open: true, onclose, children })

    await fireEvent.click(backdrop())

    expect(onclose).toHaveBeenCalledOnce()
    expect(screen.queryByText('Modal content')).not.toBeInTheDocument()
  })

  it('stays open on a click inside the panel', async () => {
    const onclose = vi.fn()
    render(Modal, { open: true, onclose, children })

    await fireEvent.click(screen.getByText('Modal content'))

    expect(onclose).not.toHaveBeenCalled()
    expect(screen.getByText('Modal content')).toBeInTheDocument()
  })
})
