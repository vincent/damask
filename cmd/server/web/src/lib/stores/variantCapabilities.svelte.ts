import {
  variantApi,
  type OutputFormat,
  type ResolutionPreset,
  type VariantCapabilities,
} from '$lib/api'

type Status = 'idle' | 'loading' | 'ready' | 'error'

let status = $state<Status>('idle')
let data = $state<VariantCapabilities | null>(null)
let inflight: Promise<void> | null = null

/**
 * Loads the variant output-format registry from the server once. Concurrent
 * callers share the in-flight request; after an error, calling load() retries.
 */
function load(): Promise<void> {
  if (status === 'ready') return Promise.resolve()
  if (inflight) return inflight
  status = 'loading'
  inflight = variantApi
    .capabilities()
    .then((c) => {
      data = c
      status = 'ready'
    })
    .catch(() => {
      status = 'error'
    })
    .finally(() => {
      inflight = null
    })
  return inflight
}

/** Server-provided output formats and video resolution presets (single source of truth). */
export const variantCapabilities = {
  get status() {
    return status
  },
  /** Every output format in the registry, in display order. Empty until loaded. */
  get formats(): readonly OutputFormat[] {
    return data?.formats ?? []
  },
  get resolutions(): readonly ResolutionPreset[] {
    return data?.video_resolutions ?? []
  },
  /** Formats accepted by a variant type, in display order. Empty until loaded. */
  formatsFor(variantType: string): readonly OutputFormat[] {
    if (!data) return []
    const ids = data.variant_formats[variantType] ?? []
    return ids
      .map((id) => data?.formats.find((f) => f.id === id))
      .filter((f): f is OutputFormat => f !== undefined)
  },
  load,
}

/** Test-only: reset module state between tests. */
export function resetVariantCapabilitiesForTest(): void {
  status = 'idle'
  data = null
  inflight = null
}
