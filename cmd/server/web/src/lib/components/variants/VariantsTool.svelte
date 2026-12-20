<script lang="ts">
  import { onMount } from 'svelte'
  import { type Asset } from '$lib/api'
  import { m } from '$lib/paraglide/messages'
  import { variantCapabilities } from '$lib/stores/variantCapabilities.svelte'
  import VariantCreateImageResize from './VariantCreateImageResize.svelte'
  import VariantCreateImageWatermark from './VariantCreateImageWatermark.svelte'
  import VariantCreateImageConvert from './VariantCreateImageConvert.svelte'
  import VariantCreateImageCrop from './VariantCreateImageCrop.svelte'
  import VariantCreateImageRemoveBackground from './VariantCreateImageRemoveBackground.svelte'
  import VariantCreateImageWithPrompt from './VariantCreateImageWithPrompt.svelte'
  import VariantCreateImageSmartCrop from './VariantCreateImageSmartCrop.svelte'
  import VariantCreateVideoThumbnail from './VariantCreateVideoThumbnail.svelte'
  import VariantCreateVideoTranscode from './VariantCreateVideoTranscode.svelte'
  import VariantCreateVideoWatermark from './VariantCreateVideoWatermark.svelte'
  import VariantCreateVideoExtract from './VariantCreateVideoExtract.svelte'
  import VariantCreateAudioTranscode from './VariantCreateAudioTranscode.svelte'
  import VariantCreateAudioNormalize from './VariantCreateAudioNormalize.svelte'
  import VariantCreateCustomFFmpeg from './VariantCreateCustomFFmpeg.svelte'
  import VariantCreateRecipe from './VariantCreateRecipe.svelte'

  export type VariantTab =
    | 'all'
    | 'image_resize'
    | 'image_watermark'
    | 'image_convert'
    | 'image_smart_crop'
    | 'image_crop'
    | 'image_bg_remove'
    | 'image_with_prompt'
    | 'video_transcode'
    | 'video_watermark'
    | 'video_capture_image'
    | 'video_extract'
    | 'audio_transcode'
    | 'audio_normalize'
    | 'custom_ffmpeg'
    | 'recipe'
    | 'trigger_workflow'

  interface Props {
    asset: Asset
    tool: VariantTab
    creating?: boolean
    handleCreate: (type: string, params: object) => void
    onDone?: () => void
    onDraftStarted?: (nonce: string, meta?: Record<string, unknown>) => void
    sessionActive?: boolean
    initialParams?: Record<string, unknown> | null
  }
  let {
    asset,
    tool,
    creating = false,
    handleCreate,
    onDone,
    onDraftStarted,
    sessionActive,
    initialParams = null,
  }: Props = $props()

  // Tools whose format or resolution pickers come from the server registry.
  const REGISTRY_TOOLS = new Set<VariantTab>([
    'image_resize',
    'image_convert',
    'image_crop',
    'image_smart_crop',
    'video_transcode',
    'video_watermark',
    'video_extract',
    'audio_transcode',
    'audio_normalize',
    'recipe',
  ])
  const usesRegistry = $derived(REGISTRY_TOOLS.has(tool))

  onMount(() => {
    void variantCapabilities.load()
  })
</script>

{#if usesRegistry && variantCapabilities.status === 'error'}
  <div role="alert" class="caps-error">
    <span>{m.variant_formats_load_failed()}</span>
    <button
      type="button"
      class="caps-retry"
      onclick={() => variantCapabilities.load()}>{m.retry()}</button
    >
  </div>
{:else if usesRegistry && variantCapabilities.status !== 'ready'}
  <p role="status" class="caps-loading">{m.loading()}</p>
{:else if tool === 'image_resize'}
  <VariantCreateImageResize {asset} {creating} {handleCreate} {initialParams} />
{:else if tool === 'image_watermark'}
  <VariantCreateImageWatermark
    {asset}
    {onDone}
    {onDraftStarted}
    {sessionActive}
    {initialParams}
  />
{:else if tool === 'image_convert'}
  <VariantCreateImageConvert
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'image_crop'}
  <VariantCreateImageCrop {asset} {creating} {handleCreate} {initialParams} />
{:else if tool === 'image_bg_remove'}
  <VariantCreateImageRemoveBackground
    {asset}
    {onDone}
    {onDraftStarted}
    {sessionActive}
    {initialParams}
  />
{:else if tool === 'image_with_prompt'}
  <VariantCreateImageWithPrompt
    {asset}
    {onDone}
    {onDraftStarted}
    {sessionActive}
    {initialParams}
  />
{:else if tool === 'image_smart_crop'}
  <VariantCreateImageSmartCrop
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'video_transcode'}
  <VariantCreateVideoTranscode
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'video_watermark'}
  <VariantCreateVideoWatermark
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'video_capture_image'}
  <VariantCreateVideoThumbnail
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'video_extract'}
  <VariantCreateVideoExtract
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'audio_transcode'}
  <VariantCreateAudioTranscode
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'audio_normalize'}
  <VariantCreateAudioNormalize
    {asset}
    {creating}
    {handleCreate}
    {initialParams}
  />
{:else if tool === 'custom_ffmpeg'}
  <VariantCreateCustomFFmpeg
    {asset}
    {creating}
    {handleCreate}
    {onDraftStarted}
    {sessionActive}
    {initialParams}
  />
{:else if tool === 'recipe'}
  <VariantCreateRecipe {asset} {creating} {handleCreate} {initialParams} />
{/if}

<style>
  .caps-error {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 12px;
    padding: 8px 10px;
    border-radius: 8px;
    border: 1px solid var(--accent-danger);
    color: var(--text-primary);
    font-size: 0.8125rem;
  }
  .caps-retry {
    border-radius: 6px;
    border: 1px solid var(--border);
    background: var(--bg-surface);
    color: var(--text-primary);
    padding: 4px 10px;
    font-size: 0.8125rem;
  }
  .caps-retry:focus-visible {
    outline: 2px solid var(--accent-cta);
    outline-offset: 2px;
  }
  .caps-loading {
    margin-bottom: 12px;
    font-size: 0.8125rem;
    color: var(--text-secondary);
  }
</style>
