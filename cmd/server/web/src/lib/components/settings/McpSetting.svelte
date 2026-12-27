<script lang="ts">
  import { workspaceApi } from '$lib/api'
  import { authStore } from '$lib/stores/auth.svelte'
  import { toastStore } from '$lib/stores/toast.svelte'
  import { m } from '$lib/paraglide/messages'

  const isOwner = $derived(authStore.role === 'owner')

  let enabled = $state(authStore.workspace?.mcp_enabled ?? true)
  let saving = $state(false)

  $effect(() => {
    enabled = authStore.workspace?.mcp_enabled ?? true
  })

  async function toggle() {
    const ws = authStore.workspace
    if (!isOwner || !ws) return
    const previous = enabled
    enabled = !previous
    saving = true
    try {
      // PUT replaces the retention and EXIF settings, so send them back unchanged.
      const updated = await workspaceApi.updateSettings({
        version_retention_count: ws.version_retention_count,
        exif_keep: ws.exif_keep,
        exif_keep_gps: ws.exif_keep_gps,
        mcp_enabled: enabled,
      })
      authStore.patchWorkspace({ mcp_enabled: updated.mcp_enabled })
    } catch (e) {
      enabled = previous
      toastStore.show(
        e instanceof Error ? e.message : m.mcp_settings_save_failed(),
        'error'
      )
    } finally {
      saving = false
    }
  }
</script>

<div
  class="max-w-2xl space-y-3 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] p-6 shadow-sm"
>
  <div class="flex items-start justify-between gap-4">
    <div class="flex-1">
      <p class="text-md font-medium text-[var(--text-primary)]">
        {m.mcp_settings_title()}
      </p>
      <p class="mt-0.5 text-sm text-[var(--text-muted)]">
        {m.mcp_settings_description()}
      </p>
    </div>
    <button
      type="button"
      role="switch"
      aria-checked={enabled}
      aria-label={m.mcp_settings_enabled_label()}
      disabled={!isOwner || saving}
      onclick={toggle}
      class="relative mt-0.5 inline-flex h-6 w-11 shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-300 focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:focus-visible:ring-indigo-500
        {enabled
        ? 'bg-indigo-600 hover:bg-indigo-700'
        : 'bg-[var(--border)] hover:bg-[var(--border-subtle)] dark:hover:bg-[var(--bg-hover)]'}"
    >
      <span
        class="pointer-events-none inline-block h-5 w-5 rounded-full bg-white shadow ring-0 transition-transform
          {enabled ? 'translate-x-5' : 'translate-x-0'}"
      ></span>
    </button>
  </div>
  {#if !isOwner}
    <p class="text-xs text-[var(--text-muted)]">
      {m.mcp_settings_owner_only()}
    </p>
  {/if}
</div>
