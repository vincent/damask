<script lang="ts">
  import { longPress } from '$lib/actions/longPress'
  import { assetApi, formatBytes, mimeCategory, type Asset } from '$lib/api'
  import { customFieldsStore } from '$lib/stores/customFields.svelte'
  import { viewportStore } from '$lib/stores/viewport.svelte'
  import { Check, File, Loader, Play, TriangleAlert } from '@lucide/svelte'
  import {
    ASSET_BACKGROUND_COLORS,
    DOT_COLORS,
    libraryThumbnailClass,
  } from '$lib/stores/assetView'
  import { m } from '$lib/paraglide/messages'
  import { mount, unmount } from 'svelte'
  import DragGhost from '$lib/components/DragGhost.svelte'
  import AssetThumbnail from '$lib/components/asset/AssetThumbnail.svelte'

  interface Props {
    asset: Asset
    class?: string
    zoom?: number
    gridMode?: 'compact' | 'spaced' | 'table'
    onclick: (e: MouseEvent) => void
    /** Set to true when this asset was just uploaded and may be missing required fields */
    requiresFields?: boolean
    /** All selected IDs when this card is part of a multi-selection drag; empty for solo drag */
    draggedIds?: string[]
    isSelected?: boolean
    onLongPress?: () => void
  }

  let {
    asset,
    class: _extraClass = '',
    zoom = 5,
    gridMode = 'compact',
    onclick,
    requiresFields = false,
    draggedIds = [],
    isSelected = false,
    onLongPress,
  }: Props = $props()

  const hasRequiredFields = $derived(
    customFieldsStore.assetFields.some((f) => f.required)
  )
  const showRequiredNudge = $derived(requiresFields && hasRequiredFields)
  const category = $derived(mimeCategory(asset.mime_type))
  const isProcessing = $derived(!asset.thumbnail_key)
  const original_basename = $derived(
    asset.original_filename?.replace(/\.\w{3}$/, '') || asset.original_filename
  )

  function formatDate(iso: string) {
    return new Date(iso).toLocaleDateString()
  }
</script>

<div class="flex w-full flex-col {gridMode === 'spaced' ? 'gap-2' : ''}">
  <button
    type="button"
    draggable="true"
    use:longPress={viewportStore.isTouch && onLongPress
      ? {
          onLongPress,
        }
      : {
          onLongPress: () => {},
        }}
    class="asset-card group relative flex w-full flex-col {gridMode === 'spaced'
      ? 'rounded-xl'
      : 'rounded-lg'} bg-white text-left shadow-sm transition-shadow hover:shadow-md focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-400 dark:bg-[var(--bg-surface)] dark:shadow-none dark:ring-inset dark:hover:shadow-none dark:focus-visible:ring-indigo-500 {isSelected
      ? 'selected'
      : ''}"
    onclick={(e) => onclick(e)}
    ondragstart={(e) => {
      e.dataTransfer?.setData('text/plain', asset.id)
      e.dataTransfer?.setData(
        'application/json',
        JSON.stringify({ assetId: asset.id })
      )

      // Transparent 1×1 pixel suppresses the browser's default drag ghost
      const pixel = document.createElement('canvas')
      pixel.width = pixel.height = 1
      e.dataTransfer?.setDragImage(pixel, 0, 0)

      // Mount the visual ghost that follows the cursor
      const ids = draggedIds.length > 0 ? draggedIds : [asset.id]
      const wrapper = document.createElement('div')
      wrapper.style.cssText =
        'position:fixed;pointer-events:none;z-index:9999;top:0;left:0;transform:translate(-50%,-50%)'
      document.body.appendChild(wrapper)
      const app = mount(DragGhost, {
        target: wrapper,
        props: { assetIds: ids },
      })

      const onDragOver = (ev: DragEvent) => {
        wrapper.style.left = ev.clientX + 'px'
        wrapper.style.top = ev.clientY + 'px'
      }
      document.addEventListener('dragover', onDragOver)

      e.currentTarget?.addEventListener(
        'dragend',
        () => {
          document.removeEventListener('dragover', onDragOver)
          unmount(app)
          wrapper.remove()
        },
        { once: true }
      )
    }}
  >
    <!-- stack effect -->
    <div
      class="card-shadow {asset.variant_count > 0
        ? 'block'
        : 'hidden'} absolute top-[-3px] right-[-3px] z-0 h-full w-full rounded-lg rounded-br-lg border-t-2 border-r-2 border-gray-300 [transition:top_150ms_ease,right_150ms_ease] dark:border-gray-700"
    ></div>
    <div
      class="card-shadow {asset.variant_count > 2
        ? 'block'
        : 'hidden'} absolute top-[-3px] right-[-3px] z-0 h-full w-full rounded-lg rounded-br-lg border-t-2 border-r-2 border-gray-300 [transition:top_150ms_ease,right_150ms_ease] dark:border-gray-700"
    ></div>

    <!-- Thumbnail area -->
    <div
      class="damask-texture relative w-full overflow-hidden rounded-t-lg {ASSET_BACKGROUND_COLORS[
        category
      ]}"
      style="aspect-ratio: 4/3"
    >
      <!-- Status dot -->
      <div
        class="absolute top-2.5 left-2.5 h-3 w-3 rounded-full {DOT_COLORS[
          category
        ]}"
      ></div>

      <!-- Required fields nudge -->
      {#if showRequiredNudge}
        <div
          class="absolute top-2 right-2 flex items-center gap-1 rounded-full bg-orange-500 px-1.5 py-0.5 text-white shadow"
          title="Required fields missing"
        >
          <TriangleAlert class="h-3 w-3" />
          <span class="text-xs leading-none font-semibold">{m.fields()}</span>
        </div>
      {:else if asset.version_count > 1}
        <div
          class="absolute top-2 right-2 rounded-full bg-gray-900/60 px-1.5 py-0.5 text-white backdrop-blur-sm"
          title="{asset.version_count} versions"
        >
          <span class="text-xs leading-none font-bold"
            >v{asset.version_count}</span
          >
        </div>
      {/if}

      {#if (category === 'image' || category === 'video' || category === 'audio' || category === 'document') && !isProcessing}
        <AssetThumbnail
          src={assetApi.thumbUrl(asset.id)}
          contentType={asset.thumbnail_content_type
            ? asset.thumbnail_content_type
            : asset.thumbnail_key?.includes('.mp4')
              ? 'video/mp4'
              : 'image/jpeg'}
          alt={asset.original_filename}
          class={libraryThumbnailClass(asset.mime_type)}
          assetId={asset.id}
        />
      {:else}
        <!-- Centered icon -->
        <div class="flex h-full items-center justify-center">
          <div
            class="flex h-12 w-12 items-center justify-center rounded-lg bg-white/25"
          >
            {#if category === 'video' || category === 'audio'}
              <Play class="h-7 w-7 text-white" />
            {:else}
              <File class="h-7 w-7 text-white" />
            {/if}
          </div>
        </div>
      {/if}

      {#if isProcessing}
        <div
          class="absolute inset-0 flex items-center justify-center bg-black/25"
        >
          <div class="flex flex-col items-center gap-1.5 text-white">
            <Loader class="h-5 w-5 animate-spin" />
            <span class="text-sm font-medium">{m.processing()}</span>
          </div>
        </div>
      {/if}
    </div>

    <!-- Info -->
    {#if gridMode !== 'spaced'}
      <div
        class="flex flex-col gap-1.5 px-2 py-2 sm:px-3 sm:py-2.5 {zoom < 6
          ? 'hidden'
          : ''}"
      >
        <p
          class="truncate text-sm font-medium text-gray-900 dark:text-gray-100"
          title={asset.original_filename}
        >
          {original_basename}
        </p>
        <!-- Wraps (size above date) when the card is too narrow for both, e.g. 3 columns on a 320px phone -->
        <div
          class="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5"
        >
          <span class="text-xs text-[var(--text-muted)] tabular-nums"
            >{formatBytes(asset.size)}</span
          >
          <span class="text-xs text-[var(--text-muted)] tabular-nums"
            >{formatDate(asset.created_at)}</span
          >
        </div>
        {#if asset.tags && asset.tags.length > 0}
          <div class="flex flex-wrap gap-1">
            {#each asset.tags.slice(0, 3) as tag}
              <span
                class="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-xs text-[var(--text-muted)]"
                >{tag}</span
              >
            {/each}
          </div>
        {/if}
      </div>
    {/if}

    {#if isSelected}
      <div
        class="asset-selection-indicator pointer-events-none absolute top-1.5 right-1.5 z-20 flex h-11 w-11 items-start justify-end p-1"
      >
        <span
          class="flex h-5 w-5 items-center justify-center rounded-full bg-indigo-600"
        >
          <Check class="h-3 w-3 text-white" />
        </span>
      </div>
    {/if}
  </button>

  {#if gridMode === 'spaced'}
    <p
      class="text-md mt-3 truncate text-center text-[var(--text-primary)]"
      title={asset.original_filename}
    >
      {original_basename}
    </p>
  {/if}
</div>

<style>
  .asset-card {
    transition:
      transform 220ms cubic-bezier(0.22, 1, 0.36, 1),
      box-shadow 220ms ease-out;
  }
  :global(.group:hover) .asset-card,
  :global(.group.is-selected) .asset-card {
    transform: scale(1.04);
    box-shadow: 0 12px 32px -6px oklch(20% 0.03 264 / 0.32);
    position: relative;
    z-index: 10;
  }
  @media (prefers-reduced-motion: reduce) {
    .asset-card {
      transition: none !important;
      transform: none !important;
    }
  }

  :global(.asset-card img) {
    pointer-events: none;
  }

  .asset-card.selected {
    outline: 2px solid #6366f1;
    outline-offset: 0px;
  }

  .card-shadow + .card-shadow {
    top: -6px;
    right: -6px;
  }
  .asset-card:hover .card-shadow {
    top: -4px;
    right: -4px;
  }
  .asset-card:hover .card-shadow + .card-shadow {
    top: -8px;
    right: -8px;
  }

  /* Tap highlight: brief scale-up + brightness flash on card open */
  :global(.asset-card--opening) {
    animation: card-tap-open 280ms cubic-bezier(0.16, 1, 0.3, 1) forwards;
    will-change: transform, box-shadow;
    z-index: 20;
    position: relative;
  }

  @keyframes card-tap-open {
    0% {
      transform: scale(1);
      box-shadow: 0 1px 2px 0 rgb(0 0 0 / 0.05);
    }
    35% {
      transform: scale(1.06);
      box-shadow: 0 20px 40px -8px rgb(0 0 0 / 0.28);
    }
    100% {
      transform: scale(1.03);
      box-shadow: 0 8px 20px -4px rgb(0 0 0 / 0.18);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    :global(.asset-card--opening) {
      animation: none;
    }
  }
</style>
