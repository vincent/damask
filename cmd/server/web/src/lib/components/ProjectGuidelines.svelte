<script lang="ts">
  import type { Project } from '$lib/api'
  import { projectsStore } from '$lib/stores/projects.svelte'
  import { authStore } from '$lib/stores/auth.svelte'
  import Button from '$lib/components/ui/Button.svelte'
  import Feedback from '$lib/components/ui/Feedback.svelte'
  import SubSectionTitle from './ui/SubSectionTitle.svelte'
  import { m } from '$lib/paraglide/messages'

  /** Keep in sync with service.MaxProjectGuidelinesLen. */
  const MAX_GUIDELINES = 1000

  interface Props {
    project: Project
  }

  let { project }: Props = $props()

  let description = $state('')
  let guidelines = $state('')
  let saving = $state(false)
  let error = $state<string | null>(null)
  let saved = $state(false)

  // Re-sync the form whenever a different project (or fresh server data) loads.
  $effect(() => {
    description = project.description ?? ''
    guidelines = project.guidelines ?? ''
  })

  const readOnly = $derived(authStore.role === 'viewer')
  const dirty = $derived(
    description.trim() !== (project.description ?? '').trim() ||
      guidelines.trim() !== (project.guidelines ?? '').trim()
  )
  const tooLong = $derived([...guidelines.trim()].length > MAX_GUIDELINES)

  async function save() {
    saving = true
    error = null
    saved = false
    try {
      await projectsStore.update(project.id, {
        description: description.trim(),
        guidelines: guidelines.trim(),
      })
      saved = true
    } catch (e: unknown) {
      error =
        e instanceof Error ? e.message : m.project_guidelines_save_failed()
    } finally {
      saving = false
    }
  }
</script>

<div class="space-y-4">
  <div>
    <SubSectionTitle>{m.project_guidelines_intro()}</SubSectionTitle>
  </div>

  <div>
    <label
      for="project-description-{project.id}"
      class="mb-1 block text-xs font-medium text-[var(--text-secondary)]"
    >
      {m.project_guidelines_description_label()}
    </label>
    <textarea
      id="project-description-{project.id}"
      bind:value={description}
      rows="2"
      disabled={readOnly || saving}
      placeholder={m.project_guidelines_description_placeholder()}
      class="w-full resize-y rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-2 text-sm text-[var(--text-primary)] outline-none focus:border-[var(--accent-cta)]"
    ></textarea>
  </div>

  <div>
    <label
      for="project-guidelines-{project.id}"
      class="mb-1 block text-xs font-medium text-[var(--text-secondary)]"
    >
      {m.project_guidelines_label()}
    </label>
    <textarea
      id="project-guidelines-{project.id}"
      bind:value={guidelines}
      rows="6"
      disabled={readOnly || saving}
      placeholder={m.project_guidelines_placeholder()}
      class="w-full resize-y rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2.5 py-2 text-sm text-[var(--text-primary)] outline-none focus:border-[var(--accent-cta)]"
    ></textarea>
    <p
      class="mt-1 text-right text-xs {tooLong
        ? 'text-red-600 dark:text-red-400'
        : 'text-[var(--text-muted)]'}"
    >
      {[...guidelines.trim()].length}/{MAX_GUIDELINES}
    </p>
  </div>

  <Feedback {error} success={saved ? m.project_guidelines_saved() : null} />

  {#if !readOnly}
    <Button
      onclick={save}
      loading={saving}
      disabled={saving || !dirty || tooLong}
    >
      {saving ? m.saving() : m.save()}
    </Button>
  {/if}
</div>
