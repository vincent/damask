<script lang="ts">
  import { m } from '$lib/paraglide/messages'
  import ConfirmModal from '$lib/components/ui/ConfirmModal.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import DuplicateBadge from './DuplicateBadge.svelte'
  import type { DuplicateOf } from '$lib/api/assets'

  interface Props {
    duplicate: DuplicateOf
    onKeepBoth: () => void
    onDeleteThisCopy: () => Promise<void>
  }

  let { duplicate, onKeepBoth, onDeleteThisCopy }: Props = $props()

  let showConfirm = $state(false)
  let deleting = $state(false)

  async function handleConfirmDelete() {
    deleting = true
    try {
      await onDeleteThisCopy()
    } finally {
      deleting = false
    }
  }
</script>

<div
  role="status"
  class="flex flex-col items-start gap-2 rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm dark:border-amber-800/60 dark:bg-amber-900/20"
>
  <DuplicateBadge
    isDeletedVersion={duplicate.is_deleted_version}
    storageAvailable={duplicate.storage_available}
  />
  <p class="leading-snug break-words text-amber-900 dark:text-amber-100">
    {duplicate.is_deleted_version
      ? m.duplicate_banner_matches_deleted({
          filename: duplicate.original_filename,
        })
      : m.duplicate_banner_matches_existing({
          filename: duplicate.original_filename,
        })}
  </p>

  {#if duplicate.storage_available}
    <a
      href="/library/assets/{duplicate.asset_id}"
      class="rounded-sm font-medium text-amber-900 underline underline-offset-2 hover:no-underline focus-visible:ring-2 focus-visible:ring-amber-500 focus-visible:outline-none dark:text-amber-100"
    >
      {m.duplicate_banner_view_existing()}
    </a>
  {/if}

  <div class="mt-0.5 flex flex-wrap items-center gap-2">
    <Button variant="secondary" size="sm" onclick={onKeepBoth}>
      {m.duplicate_banner_keep_both()}
    </Button>
    <Button
      variant="ghost"
      size="sm"
      class="text-red-700! hover:bg-red-100! dark:text-red-300! dark:hover:bg-red-900/30!"
      disabled={deleting}
      loading={deleting}
      onclick={() => (showConfirm = true)}
    >
      {m.duplicate_banner_delete_copy()}
    </Button>
  </div>
</div>

{#if showConfirm}
  <ConfirmModal
    open={showConfirm}
    title={m.duplicate_banner_confirm_title()}
    message={m.duplicate_banner_confirm_message()}
    confirmLabel={m.duplicate_banner_delete_copy()}
    onConfirm={handleConfirmDelete}
    onCancel={() => (showConfirm = false)}
  />
{/if}
