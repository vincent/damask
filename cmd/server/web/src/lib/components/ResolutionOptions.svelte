<script lang="ts">
  import { m } from '$lib/paraglide/messages'
  import { variantCapabilities } from '$lib/stores/variantCapabilities.svelte'

  // Height-based presets (1080p…) are self-describing; platform names are translated.
  const LABELS: Record<string, () => string> = {
    tiktok: m.resolution_tiktok,
    instagram: m.resolution_instagram,
    youtube_shorts: m.resolution_youtube_shorts,
    youtube_standard: m.resolution_youtube_standard,
    linkedin: m.resolution_linkedin,
    facebook: m.resolution_facebook,
  }
</script>

<option value="">{m.resolution_original()}</option>
{#each variantCapabilities.resolutions as preset (preset.id)}
  <option
    data-wh="{preset.width || preset.nominal_width}x{preset.height}"
    value={preset.id}>{LABELS[preset.id]?.() ?? preset.id}</option
  >
{/each}
