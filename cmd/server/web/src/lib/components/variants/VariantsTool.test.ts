import type { Asset } from '$lib/api'
import { fireEvent, render, screen } from '@testing-library/svelte'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { capabilitiesFixture } from '../../../test/variantCapabilitiesFixture'

const capabilities = vi.fn()
vi.mock('$lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('$lib/api')>()),
  variantApi: { capabilities, previewUrl: () => '' },
}))

vi.mock('$lib/stores/assets.svelte', () => ({
  assetsStore: { assets: [] },
}))

vi.mock('$app/navigation', () => ({
  goto: vi.fn(),
}))

const { default: VariantsTool } = await import('./VariantsTool.svelte')
const { resetVariantCapabilitiesForTest } =
  await import('$lib/stores/variantCapabilities.svelte')

const imageAsset = {
  id: 'asset-1',
  workspace_id: 'workspace-1',
  original_filename: 'image.jpg',
  mime_type: 'image/jpeg',
  size: 1024,
  width: 1200,
  height: 800,
  tags: [],
  version_count: 1,
  variant_count: 0,
  variants_rebuilding: false,
  created_at: '2026-05-19T00:00:00Z',
  updated_at: '2026-05-19T00:00:00Z',
} as Asset

const videoAsset = { ...imageAsset, mime_type: 'video/mp4' } as Asset

describe('VariantsTool format registry', () => {
  beforeEach(() => {
    resetVariantCapabilitiesForTest()
    capabilities.mockReset()
  })

  it('renders image formats from the server registry, including WebP', async () => {
    capabilities.mockResolvedValue(capabilitiesFixture)
    render(VariantsTool, {
      props: { asset: imageAsset, tool: 'image_resize', handleCreate: vi.fn() },
    })
    expect(
      await screen.findByRole('button', { name: 'WebP' })
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'TIFF' })).toBeInTheDocument()
  })

  it('sends the selected registry format on create', async () => {
    capabilities.mockResolvedValue(capabilitiesFixture)
    const handleCreate = vi.fn()
    render(VariantsTool, {
      props: { asset: videoAsset, tool: 'video_transcode', handleCreate },
    })
    await fireEvent.click(await screen.findByRole('button', { name: 'WebM' }))
    const resolution = screen.getByLabelText(/Resolution/) as HTMLSelectElement
    expect([...resolution.options].map((o) => o.value)).toEqual([
      '',
      '1080p',
      'tiktok',
    ])
    expect(screen.getByRole('option', { name: 'TikTok' })).toHaveAttribute(
      'data-wh',
      '1080x1920'
    )
    await fireEvent.change(resolution, { target: { value: 'tiktok' } })
    const buttons = screen.getAllByRole('button')
    await fireEvent.click(buttons[buttons.length - 1])
    expect(handleCreate).toHaveBeenCalledWith(
      'video_transcode',
      expect.objectContaining({ format: 'webm', resolution: 'tiktok' })
    )
  })

  it('shows an error with a working retry when the registry fails to load', async () => {
    capabilities.mockRejectedValueOnce(new Error('boom'))
    render(VariantsTool, {
      props: { asset: imageAsset, tool: 'image_resize', handleCreate: vi.fn() },
    })
    expect(await screen.findByRole('alert')).toBeInTheDocument()

    capabilities.mockResolvedValueOnce(capabilitiesFixture)
    await fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(
      await screen.findByRole('button', { name: 'WebP' })
    ).toBeInTheDocument()
  })
})
