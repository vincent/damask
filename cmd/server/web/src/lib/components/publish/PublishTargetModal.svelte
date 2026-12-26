<script lang="ts">
  import { CheckCircle, AlertCircle } from '@lucide/svelte'
  import { projectsStore } from '$lib/stores/projects.svelte'
  import {
    publishApi,
    type PublishMetaField,
    type PublishRendition,
    type PublishSelectionType,
    type PublishTarget,
    type PublishTargetRequest,
  } from '$lib/api/publish'
  import { ApiError } from '$lib/api/client'
  import { folderApi, type Folder } from '$lib/api/folders'
  import { collectionApi, type Collection } from '$lib/api/collections'
  import { tagApi, type Tag } from '$lib/api/tags'
  import {
    fieldDefinitionApi,
    type FieldDefinition,
  } from '$lib/api/custom_fields'
  import Modal from '$lib/components/ui/Modal.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import Hint from '$lib/components/ui/Hint.svelte'
  import Feedback from '$lib/components/ui/Feedback.svelte'

  interface Props {
    open?: boolean
    target: PublishTarget | null
    onSave: (target: PublishTarget) => void
    onClose: () => void
  }

  let {
    open = $bindable(false),
    target = null,
    onSave,
    onClose,
  }: Props = $props()

  const inputClass =
    'text-md w-full rounded-lg border border-gray-300 bg-white px-3 py-2 text-gray-900 shadow-sm focus:border-indigo-400 focus:ring-2 focus:ring-indigo-200 focus:outline-none disabled:opacity-60 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 dark:focus:border-indigo-500 dark:focus:ring-indigo-900'
  const labelClass =
    'text-md mb-1 block font-medium text-gray-700 dark:text-gray-300'

  const metaFields: { key: PublishMetaField; label: string }[] = [
    { key: 'title', label: 'Title' },
    { key: 'alt_text', label: 'Alt text' },
    { key: 'caption', label: 'Caption' },
    { key: 'description', label: 'Description' },
  ]

  const isEdit = $derived(target !== null)
  // The modal is re-created per open (see the page), so seeding from the
  // initial prop is intended.
  // svelte-ignore state_referenced_locally
  const initial = target

  let projectId = $state(initial?.project_id ?? '')
  let label = $state(initial?.label ?? '')
  let siteUrl = $state(initial?.target?.site_url ?? '')
  let username = $state(initial?.target?.username ?? '')
  let appPassword = $state('')
  let selectionType = $state<PublishSelectionType>(
    (initial?.selection_type as PublishSelectionType) ?? 'project'
  )
  let selectionValue = $state(initial?.selection_value ?? '')
  let rendition = $state(initial?.rendition ?? 'original')
  let fieldMap = $state<Record<string, string>>({ ...initial?.field_map })
  let deleteRemote = $state(initial?.delete_remote ?? false)
  let scheduleType = $state<'manual' | 'after_quiet'>(
    initial?.schedule_type === 'after_quiet' ? 'after_quiet' : 'manual'
  )
  let quietMinutes = $state(initial?.quiet_minutes ?? 15)

  let folders = $state<{ id: string; name: string }[]>([])
  // The project the folder list was loaded for ('' while loading).
  let foldersFor = $state('')
  let collections = $state<Collection[]>([])
  let tags = $state<Tag[]>([])
  let fields = $state<FieldDefinition[]>([])
  let renditions = $state<PublishRendition[]>([])
  let loadError = $state('')

  let validating = $state(false)
  let validateResult = $state<'ok' | 'error' | null>(null)
  let validateError = $state('')
  // Settings the shown result was obtained for; editing them hides it.
  let validatedKey = $state('')
  let saving = $state(false)
  let saveError = $state('')

  function flattenFolders(list: readonly Folder[], prefix = '') {
    const out: { id: string; name: string }[] = []
    for (const f of list) {
      const name = prefix ? `${prefix} / ${f.name}` : f.name
      out.push({ id: f.id, name })
      out.push(...flattenFolders(f.children ?? [], name))
    }
    return out
  }

  // Workspace-wide lists, loaded once.
  $effect(() => {
    Promise.all([
      collectionApi.list(),
      tagApi.list(),
      fieldDefinitionApi.list('asset'),
    ])
      .then(([c, t, f]) => {
        collections = c
        tags = t
        fields = f
      })
      .catch((e: unknown) => {
        loadError = e instanceof Error ? e.message : 'Failed to load options'
      })
  })

  // Project-scoped lists follow the selected project.
  $effect(() => {
    const pid = projectId
    foldersFor = ''
    if (!pid) {
      folders = []
      renditions = []
      return
    }
    let cancelled = false
    Promise.all([folderApi.list(pid), publishApi.renditions(pid)])
      .then(([f, r]) => {
        if (cancelled) return
        folders = flattenFolders(f)
        foldersFor = pid
        renditions = r
      })
      .catch((e: unknown) => {
        if (!cancelled)
          loadError = e instanceof Error ? e.message : 'Failed to load options'
      })
    return () => {
      cancelled = true
    }
  })

  // A user-initiated project change invalidates the chosen folder (folders
  // belong to a project; collections and tags are workspace-wide).
  function onProjectChange() {
    folders = []
    if (selectionType === 'folder') selectionValue = ''
  }

  // Credentials are bound to a site and user: changing either on an existing
  // target requires entering the application password again (the server
  // also refuses to reuse the stored one for another site).
  const destinationChanged = $derived(
    initial !== null &&
      (siteUrl.trim().replace(/\/+$/, '') !==
        (initial.target?.site_url ?? '') ||
        username.trim() !== (initial.target?.username ?? ''))
  )
  const passwordRequired = $derived(!isEdit || destinationChanged)

  const settingsKey = $derived(
    JSON.stringify([siteUrl.trim(), username.trim(), appPassword])
  )
  const shownResult = $derived(
    validatedKey === settingsKey ? validateResult : null
  )

  const needsValue = $derived(selectionType !== 'project')
  const selectionValid = $derived(
    !needsValue ||
      (selectionType === 'folder'
        ? foldersFor === projectId &&
          folders.some((f) => f.id === selectionValue)
        : selectionValue !== '')
  )
  const canSave = $derived(
    projectId !== '' &&
      label.trim() !== '' &&
      siteUrl.trim() !== '' &&
      username.trim() !== '' &&
      (!passwordRequired || appPassword !== '') &&
      selectionValid
  )

  function config() {
    return {
      site_url: siteUrl.trim(),
      username: username.trim(),
      application_password: appPassword,
    }
  }

  function payload(): PublishTargetRequest {
    const fm: Record<string, string> = {}
    for (const [k, v] of Object.entries(fieldMap)) if (v) fm[k] = v
    return {
      project_id: projectId,
      label: label.trim(),
      target_type: 'wordpress',
      target_config: config(),
      selection_type: selectionType,
      selection_value: needsValue ? selectionValue : undefined,
      rendition,
      field_map: fm,
      delete_remote: deleteRemote,
      schedule_type: scheduleType,
      quiet_minutes: scheduleType === 'after_quiet' ? quietMinutes : undefined,
      enabled: initial?.enabled ?? true,
    }
  }

  async function testConnection() {
    const key = settingsKey
    validating = true
    let result: 'ok' | 'error' = 'ok'
    let message = ''
    try {
      // Unchanged site and user without a new password: test the stored
      // credentials. Otherwise test exactly what was typed.
      if (initial && appPassword === '' && !destinationChanged)
        await publishApi.validate(initial.id)
      else await publishApi.validateConfig('wordpress', config())
    } catch (e: unknown) {
      result = 'error'
      message = e instanceof Error ? e.message : 'Connection failed'
    } finally {
      validating = false
    }
    // Ignore the answer if the settings were edited while it was in flight.
    if (key !== settingsKey) return
    validateResult = result
    validateError = message
    validatedKey = key
  }

  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (!canSave) return
    saving = true
    saveError = ''
    try {
      const saved = initial
        ? await publishApi.update(initial.id, payload())
        : await publishApi.create(payload())
      onSave(saved)
    } catch (err: unknown) {
      saveError =
        err instanceof ApiError || err instanceof Error
          ? err.message
          : 'Failed to save'
    } finally {
      saving = false
    }
  }
</script>

<Modal bind:open onclose={onClose} closeOnBackdrop={false}>
  <form onsubmit={save} class="flex max-h-[90vh] flex-col">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-gray-800">
      <h2 class="text-base font-semibold text-gray-900 dark:text-gray-50">
        {isEdit ? 'Edit publish target' : 'Publish to WordPress'}
      </h2>
      <Hint class="text-sm">
        Copies assets into a WordPress media library and keeps them in sync.
      </Hint>
    </div>

    <div class="space-y-5 overflow-y-auto px-6 py-5">
      {#if loadError}
        <Feedback error={loadError} class="mx-0 mt-0" />
      {/if}

      <div>
        <label for="pub-label" class={labelClass}>Label</label>
        <input
          id="pub-label"
          class={inputClass}
          bind:value={label}
          placeholder="e.g. Marketing site"
          required
        />
      </div>

      <div>
        <label for="pub-project" class={labelClass}>Project</label>
        <select
          id="pub-project"
          class={inputClass}
          bind:value={projectId}
          onchange={onProjectChange}
          disabled={isEdit}
          required
        >
          <option value="">Select a project</option>
          {#each projectsStore.projects as p (p.id)}
            <option value={p.id}>{p.name}</option>
          {/each}
        </select>
        {#if isEdit}
          <Hint class="mt-1 text-xs"
            >The project can't be changed once a target is created.</Hint
          >
        {/if}
      </div>

      <fieldset class="space-y-3">
        <legend class={labelClass}>WordPress site</legend>
        <div>
          <label
            for="pub-site"
            class="mb-1 block text-sm text-gray-600 dark:text-gray-400"
            >Site URL</label
          >
          <input
            id="pub-site"
            type="url"
            class={inputClass}
            bind:value={siteUrl}
            placeholder="https://example.com"
            autocomplete="url"
            required
          />
        </div>
        <div>
          <label
            for="pub-user"
            class="mb-1 block text-sm text-gray-600 dark:text-gray-400"
            >Username</label
          >
          <input
            id="pub-user"
            class={inputClass}
            bind:value={username}
            autocomplete="off"
            required
          />
        </div>
        <div>
          <label
            for="pub-pass"
            class="mb-1 block text-sm text-gray-600 dark:text-gray-400"
            >Application password</label
          >
          <input
            id="pub-pass"
            type="password"
            class={inputClass}
            bind:value={appPassword}
            autocomplete="new-password"
            placeholder={passwordRequired
              ? ''
              : 'Leave blank to keep the current one'}
            required={passwordRequired}
            aria-describedby="pub-pass-hint"
          />
          <p
            id="pub-pass-hint"
            class="mt-1 text-xs text-gray-500 dark:text-gray-400"
          >
            {#if destinationChanged}
              The site or user changed: enter that user's application password.
            {:else}
              Create one in WordPress under Users → Profile → Application
              Passwords. The user needs permission to upload files.
            {/if}
          </p>
        </div>
        <div
          class="flex items-center justify-between gap-3 rounded-lg border border-gray-100 bg-gray-50 p-3 dark:border-gray-800 dark:bg-gray-800/50"
        >
          <div class="text-sm" aria-live="polite">
            {#if shownResult === 'ok'}
              <span
                class="flex items-center gap-1.5 text-green-700 dark:text-green-400"
              >
                <CheckCircle class="size-4 shrink-0" /> Connected
              </span>
            {:else if shownResult === 'error'}
              <span
                class="flex items-center gap-1.5 text-red-600 dark:text-red-400"
              >
                <AlertCircle class="size-4 shrink-0" />
                {validateError}
              </span>
            {:else}
              <Hint class="text-sm">Verify credentials before saving</Hint>
            {/if}
          </div>
          <Button
            variant="secondary"
            size="sm"
            loading={validating}
            disabled={!siteUrl ||
              !username ||
              (passwordRequired && !appPassword)}
            onclick={testConnection}
          >
            Test connection
          </Button>
        </div>
      </fieldset>

      <div>
        <label for="pub-selection" class={labelClass}>Assets to publish</label>
        <div class="flex gap-2">
          <select
            id="pub-selection"
            class="{inputClass} w-40 shrink-0"
            bind:value={selectionType}
            onchange={() => (selectionValue = '')}
          >
            <option value="project">Whole project</option>
            <option value="folder">Folder</option>
            <option value="collection">Collection</option>
            <option value="tag">Tag</option>
          </select>
          {#if selectionType === 'folder'}
            <select
              class={inputClass}
              bind:value={selectionValue}
              aria-label="Folder"
              required
            >
              <option value=""
                >{foldersFor === projectId
                  ? 'Select a folder'
                  : 'Loading folders…'}</option
              >
              {#each folders as f (f.id)}
                <option value={f.id}>{f.name}</option>
              {/each}
            </select>
          {:else if selectionType === 'collection'}
            <select
              class={inputClass}
              bind:value={selectionValue}
              aria-label="Collection"
              required
            >
              <option value="">Select a collection</option>
              {#each collections as c (c.id)}
                <option value={c.id}>{c.name}</option>
              {/each}
            </select>
          {:else if selectionType === 'tag'}
            <select
              class={inputClass}
              bind:value={selectionValue}
              aria-label="Tag"
              required
            >
              <option value="">Select a tag</option>
              {#each tags as t (t.id)}
                <option value={t.name}>{t.name}</option>
              {/each}
            </select>
          {/if}
        </div>
        <Hint class="mt-1 text-xs">
          Folders include their subfolders. Only assets of the selected project
          are published.
        </Hint>
      </div>

      <div>
        <label for="pub-rendition" class={labelClass}>File to send</label>
        <select id="pub-rendition" class={inputClass} bind:value={rendition}>
          <option value="original">Original file</option>
          {#each renditions as r (r.key)}
            <option value={r.key}>{r.title || r.type} ({r.count} assets)</option
            >
          {/each}
        </select>
        <Hint class="mt-1 text-xs">
          With a variant, assets that don't have it ready are skipped.
        </Hint>
      </div>

      <fieldset>
        <legend class={labelClass}>Metadata</legend>
        <Hint class="mb-2 text-xs">
          Fill WordPress fields from custom fields. Unmapped fields are left as
          they are in WordPress; the title defaults to the file name.
        </Hint>
        <div class="grid grid-cols-[8rem_1fr] items-center gap-2">
          {#each metaFields as mf (mf.key)}
            <label
              for="pub-fm-{mf.key}"
              class="text-sm text-gray-600 dark:text-gray-400">{mf.label}</label
            >
            <select
              id="pub-fm-{mf.key}"
              class={inputClass}
              bind:value={fieldMap[mf.key]}
            >
              <option value=""
                >{mf.key === 'title' ? 'File name' : 'Not set'}</option
              >
              {#each fields as f (f.id)}
                <option value={f.key}>{f.name}</option>
              {/each}
            </select>
          {/each}
        </div>
      </fieldset>

      <fieldset>
        <legend class={labelClass}>Schedule</legend>
        <div class="space-y-2">
          <label
            class="flex items-center gap-2 text-sm text-gray-900 dark:text-gray-100"
          >
            <input
              type="radio"
              bind:group={scheduleType}
              value="manual"
              class="accent-indigo-600"
            />
            Manual only
          </label>
          <label
            class="flex flex-wrap items-center gap-2 text-sm text-gray-900 dark:text-gray-100"
          >
            <input
              type="radio"
              bind:group={scheduleType}
              value="after_quiet"
              class="accent-indigo-600"
            />
            Automatically, after
            <input
              type="number"
              min="1"
              max="10080"
              class="w-20 rounded-lg border border-gray-300 bg-white px-2 py-1 text-sm disabled:opacity-50 dark:border-gray-600 dark:bg-gray-800"
              bind:value={quietMinutes}
              disabled={scheduleType !== 'after_quiet'}
              aria-label="Quiet period in minutes"
            />
            minutes without changes in the project
          </label>
        </div>
      </fieldset>

      <label
        class="flex cursor-pointer items-start gap-3 rounded-lg border border-gray-100 p-3 dark:border-gray-800"
      >
        <input
          type="checkbox"
          bind:checked={deleteRemote}
          class="mt-0.5 accent-indigo-600"
        />
        <div>
          <p class="text-sm font-medium text-gray-900 dark:text-gray-100">
            Delete from WordPress when removed here
          </p>
          <Hint class="text-xs">
            Also removes the old media item when a file is replaced. Off: media
            stays in WordPress and new files are added alongside.
          </Hint>
        </div>
      </label>

      {#if saveError}
        <Feedback error={saveError} class="mx-0 mt-0" />
      {/if}
    </div>

    <div
      class="flex items-center justify-end gap-2 border-t border-gray-100 px-6 py-4 dark:border-gray-800"
    >
      <Button variant="secondary" onclick={onClose}>Cancel</Button>
      <Button
        variant="primary"
        type="submit"
        loading={saving}
        disabled={!canSave}
      >
        {isEdit ? 'Save' : 'Create'}
      </Button>
    </div>
  </form>
</Modal>
