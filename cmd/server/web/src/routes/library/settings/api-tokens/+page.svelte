<script lang="ts">
  import { onMount } from 'svelte'
  import { formatDistanceToNow } from 'date-fns'
  import { KeyRound, Plus } from '@lucide/svelte'
  import {
    apiTokenApi,
    type ApiToken,
    type ApiTokenRole,
    type CreatedApiToken,
  } from '$lib/api/api_tokens'
  import { authStore } from '$lib/stores/auth.svelte'
  import PageHeader from '$lib/components/ui/PageHeader.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import ButtonCopy from '$lib/components/ui/ButtonCopy.svelte'
  import EmptyState from '$lib/components/ui/EmptyState.svelte'
  import GridSkeleton from '$lib/components/ui/GridSkeleton.svelte'
  import Feedback from '$lib/components/ui/Feedback.svelte'
  import Hint from '$lib/components/ui/Hint.svelte'
  import Modal from '$lib/components/ui/Modal.svelte'
  import ConfirmModal from '$lib/components/ui/ConfirmModal.svelte'
  import McpSetting from '$lib/components/settings/McpSetting.svelte'

  const inputClass =
    'text-md w-full rounded-lg border border-gray-300 bg-white px-3 py-2 text-gray-900 shadow-sm focus:border-indigo-400 focus:ring-2 focus:ring-indigo-200 focus:outline-none dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100'
  const labelClass =
    'text-md mb-1 block font-medium text-gray-700 dark:text-gray-300'

  const allRoles: { value: ApiTokenRole; label: string }[] = [
    { value: 'viewer', label: 'Viewer — read only' },
    { value: 'editor', label: 'Editor — read and write' },
    { value: 'owner', label: 'Owner — full access' },
  ]
  const rank: Record<string, number> = { viewer: 1, editor: 2, owner: 3 }
  // A token can't exceed the caller's role; the server enforces it too.
  const roles = $derived(
    allRoles.filter((r) => rank[r.value] <= (rank[authStore.role ?? ''] ?? 1))
  )

  let tokens = $state<ApiToken[]>([])
  let loading = $state(true)
  let error = $state('')

  let showCreate = $state(false)
  let name = $state('')
  let role = $state<ApiTokenRole>('viewer')
  let expiry = $state<'30' | '90' | '365' | 'never'>('90')
  let creating = $state(false)
  let createError = $state('')
  let created = $state<CreatedApiToken | null>(null)
  let copied = $state(false)

  let confirmRevoke = $state<ApiToken | null>(null)

  const activeTokens = $derived(tokens.filter((t) => !t.revoked_at))

  onMount(async () => {
    try {
      tokens = await apiTokenApi.list()
    } catch (e: unknown) {
      error = e instanceof Error ? e.message : 'Failed to load tokens'
    } finally {
      loading = false
    }
  })

  function openCreate() {
    name = ''
    role = 'viewer'
    expiry = '90'
    createError = ''
    created = null
    copied = false
    showCreate = true
  }

  function closeCreate() {
    showCreate = false
    // Drop the plaintext secret from memory once the dialog closes.
    created = null
  }

  async function create(e: SubmitEvent) {
    e.preventDefault()
    if (!name.trim()) return
    creating = true
    createError = ''
    try {
      const expires_at =
        expiry === 'never'
          ? undefined
          : new Date(Date.now() + Number(expiry) * 86_400_000).toISOString()
      created = await apiTokenApi.create({
        name: name.trim(),
        role,
        expires_at,
      })
      // The secret is shown only once: if the dialog was dismissed while the
      // request was in flight, bring it back.
      showCreate = true
      const { token: _secret, ...listed } = created
      tokens = [listed, ...tokens]
    } catch (err: unknown) {
      createError = err instanceof Error ? err.message : 'Failed to create'
    } finally {
      creating = false
    }
  }

  async function copySecret() {
    if (!created) return
    try {
      await navigator.clipboard.writeText(created.token)
      copied = true
    } catch {
      createError = 'Copy failed — select the token and copy it manually.'
    }
  }

  async function doRevoke() {
    const token = confirmRevoke
    confirmRevoke = null
    if (!token) return
    error = ''
    try {
      await apiTokenApi.revoke(token.id)
      tokens = tokens.filter((t) => t.id !== token.id)
    } catch (e: unknown) {
      error = e instanceof Error ? e.message : 'Failed to revoke'
    }
  }

  function relative(ts: string) {
    return formatDistanceToNow(new Date(ts), { addSuffix: true })
  }
</script>

<svelte:head>
  <title>API tokens — Damask</title>
</svelte:head>

<div class="flex flex-1 flex-col overflow-hidden">
  <PageHeader
    title="API tokens"
    description="Personal tokens let scripts and integrations call the Damask API as you, in this workspace."
  >
    <!-- Disabled until the list loads, so a late list response cannot drop a
         token created meanwhile. -->
    <Button variant="primary" onclick={openCreate} disabled={loading}>
      {#snippet icon()}<Plus class="h-4 w-4" />{/snippet}
      New token
    </Button>
  </PageHeader>

  <div class="flex-1 overflow-y-auto px-6 py-6">
    <div class="mb-6">
      <McpSetting />
    </div>
    {#if error}
      <Feedback {error} class="mx-0 mt-0 mb-4 max-w-2xl" />
    {/if}
    {#if loading}
      <GridSkeleton lines={3} />
    {:else if activeTokens.length === 0}
      <EmptyState
        title="No API tokens"
        description="Create a token to use Damask from a CMS plugin, a script or an automation tool."
      >
        {#snippet action()}
          <Button variant="primary" onclick={openCreate}>
            {#snippet icon()}<KeyRound class="h-4 w-4" />{/snippet}
            New token
          </Button>
        {/snippet}
      </EmptyState>
    {:else}
      <ul
        class="max-w-2xl divide-y divide-gray-100 rounded-xl border border-gray-100 bg-white dark:divide-gray-800 dark:border-gray-800 dark:bg-gray-900"
      >
        {#each activeTokens as token (token.id)}
          <li class="flex items-center gap-4 px-5 py-3">
            <div class="min-w-0 flex-1">
              <p class="font-medium text-gray-900 dark:text-gray-100">
                {token.name}
              </p>
              <p
                class="mt-0.5 flex flex-wrap gap-x-3 text-sm text-gray-500 dark:text-gray-400"
              >
                <code>{token.token_prefix}…</code>
                <span class="capitalize">{token.role}</span>
                <span>
                  {token.last_used_at
                    ? `Used ${relative(token.last_used_at)}`
                    : 'Never used'}
                </span>
                <span>
                  {#if token.expires_at}
                    {new Date(token.expires_at) < new Date()
                      ? 'Expired'
                      : `Expires ${relative(token.expires_at)}`}
                  {:else}
                    No expiry
                  {/if}
                </span>
              </p>
            </div>
            <Button
              variant="secondary"
              size="sm"
              onclick={() => (confirmRevoke = token)}
            >
              Revoke
            </Button>
          </li>
        {/each}
      </ul>
      <Hint class="mt-3 max-w-2xl text-xs">
        Send a token as <code>Authorization: Bearer &lt;token&gt;</code>. Tokens
        can't change passwords, emails or other tokens.
      </Hint>
    {/if}
  </div>
</div>

<Modal bind:open={showCreate} onclose={closeCreate}>
  {#if created}
    <div class="space-y-4 px-6 py-5">
      <h2 class="text-base font-semibold text-gray-900 dark:text-gray-50">
        Token created
      </h2>
      <p class="text-sm text-gray-600 dark:text-gray-300">
        Copy it now. You won't be able to see it again.
      </p>
      <div
        class="flex items-center gap-2 rounded-lg border border-gray-200 bg-gray-50 p-2 dark:border-gray-700 dark:bg-gray-800"
      >
        <input
          class="min-w-0 flex-1 bg-transparent font-mono text-sm text-gray-900 focus:outline-none dark:text-gray-100"
          readonly
          value={created.token}
          aria-label="API token"
          onfocus={(e) => e.currentTarget.select()}
        />
        <ButtonCopy
          class="h-8 w-8"
          title={copied ? 'Copied' : 'Copy token'}
          {copied}
          onclick={copySecret}
        />
      </div>
      {#if createError}
        <Feedback error={createError} class="mx-0 mt-0" />
      {/if}
      <div class="flex justify-end">
        <Button variant="primary" onclick={closeCreate}>Done</Button>
      </div>
    </div>
  {:else}
    <form onsubmit={create} class="space-y-4 px-6 py-5">
      <h2 class="text-base font-semibold text-gray-900 dark:text-gray-50">
        New API token
      </h2>
      <div>
        <label for="tok-name" class={labelClass}>Name</label>
        <input
          id="tok-name"
          class={inputClass}
          bind:value={name}
          placeholder="e.g. WordPress plugin"
          maxlength="100"
          required
        />
      </div>
      <div>
        <label for="tok-role" class={labelClass}>Access</label>
        <select id="tok-role" class={inputClass} bind:value={role}>
          {#each roles as r (r.value)}
            <option value={r.value}>{r.label}</option>
          {/each}
        </select>
        <Hint class="mt-1 text-xs"
          >Never more than your own role, even if your role changes later.</Hint
        >
      </div>
      <div>
        <label for="tok-expiry" class={labelClass}>Expires</label>
        <select id="tok-expiry" class={inputClass} bind:value={expiry}>
          <option value="30">In 30 days</option>
          <option value="90">In 90 days</option>
          <option value="365">In 1 year</option>
          <option value="never">Never</option>
        </select>
      </div>
      {#if createError}
        <Feedback error={createError} class="mx-0 mt-0" />
      {/if}
      <div class="flex justify-end gap-2">
        <Button variant="secondary" onclick={closeCreate}>Cancel</Button>
        <Button
          variant="primary"
          type="submit"
          loading={creating}
          disabled={!name.trim()}>Create token</Button
        >
      </div>
    </form>
  {/if}
</Modal>

<ConfirmModal
  open={confirmRevoke !== null}
  title="Revoke “{confirmRevoke?.name ?? ''}”?"
  message="Anything using this token stops working immediately."
  confirmLabel="Revoke"
  onConfirm={doRevoke}
  onCancel={() => (confirmRevoke = null)}
/>
