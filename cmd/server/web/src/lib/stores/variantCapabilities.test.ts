import { beforeEach, describe, expect, it, vi } from 'vitest'
import { capabilitiesFixture } from '../../test/variantCapabilitiesFixture'

const capabilities = vi.fn()
vi.mock('$lib/api', () => ({ variantApi: { capabilities } }))

const { variantCapabilities, resetVariantCapabilitiesForTest } =
  await import('./variantCapabilities.svelte')

describe('variantCapabilities', () => {
  beforeEach(() => {
    resetVariantCapabilitiesForTest()
    capabilities.mockReset()
  })

  it('returns formats for a variant type in registry order', async () => {
    capabilities.mockResolvedValue(capabilitiesFixture)
    await variantCapabilities.load()
    expect(variantCapabilities.status).toBe('ready')
    expect(
      variantCapabilities.formatsFor('image_resize').map((f) => f.id)
    ).toEqual(['jpeg', 'png', 'webp', 'tiff'])
    expect(variantCapabilities.formatsFor('custom_ffmpeg')).toEqual([])
    expect(variantCapabilities.resolutions).toHaveLength(2)
  })

  it('shares one request between concurrent loads and caches the result', async () => {
    capabilities.mockResolvedValue(capabilitiesFixture)
    await Promise.all([variantCapabilities.load(), variantCapabilities.load()])
    await variantCapabilities.load()
    expect(capabilities).toHaveBeenCalledTimes(1)
  })

  it('reports errors and retries on the next load', async () => {
    capabilities.mockRejectedValueOnce(new Error('boom'))
    await variantCapabilities.load()
    expect(variantCapabilities.status).toBe('error')
    expect(variantCapabilities.formatsFor('image_resize')).toEqual([])

    capabilities.mockResolvedValueOnce(capabilitiesFixture)
    await variantCapabilities.load()
    expect(variantCapabilities.status).toBe('ready')
  })
})
