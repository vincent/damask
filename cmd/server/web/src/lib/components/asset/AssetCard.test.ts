import type { Asset } from '$lib/api'
import { render } from '@testing-library/svelte'
import { describe, expect, it, vi } from 'vitest'
import AssetCard from './AssetCard.svelte'

vi.mock('$lib/stores/viewport.svelte', () => ({
  viewportStore: { isTouch: false, isMobile: false },
}))

describe('AssetCard previews', () => {
  it.each([
    ['compact', 'image/png', 'img'],
    ['spaced', 'image/svg+xml', 'img'],
    ['spaced', 'video/mp4', 'video'],
  ] as const)(
    'fits the entire %s preview inside the tile',
    (gridMode, mime, tag) => {
      const { container } = render(AssetCard, {
        asset: {
          id: 'preview',
          original_filename: 'wide-preview',
          mime_type: mime,
          thumbnail_key: 'thumb',
          thumbnail_content_type: mime === 'image/svg+xml' ? 'image/png' : mime,
        } as Asset,
        gridMode,
        onclick: vi.fn(),
      })

      expect(container.querySelector(tag)).toHaveClass('object-contain')
    }
  )
})
