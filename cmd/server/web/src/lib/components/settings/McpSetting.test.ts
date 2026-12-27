import type { User, Workspace } from '$lib/api'
import { workspaceApi } from '$lib/api'
import { authStore } from '$lib/stores/auth.svelte'
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import McpSetting from './McpSetting.svelte'

function makeWorkspace(mcpEnabled: boolean): Workspace {
  return {
    id: 'ws-1',
    name: 'Test workspace',
    version_retention_count: 5,
    event_log_retention_days: 365,
    download_log_retention_days: 30,
    exif_keep: true,
    exif_keep_gps: false,
    locked_taxonomy: false,
    auto_tag_enabled: false,
    mcp_enabled: mcpEnabled,
    auto_tag_mode: 'pending',
    duplicate_detection_mode: 'warn',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  }
}

const user = { id: 'u-1', email: 'owner@example.com', name: 'Owner' } as User

describe('McpSetting', () => {
  beforeEach(() => {
    authStore.login(user, makeWorkspace(true), 'owner')
  })

  afterEach(() => {
    authStore.logout()
    vi.restoreAllMocks()
  })

  it('reflects the current flag', () => {
    render(McpSetting)
    expect(screen.getByRole('switch')).toHaveAttribute('aria-checked', 'true')
  })

  it('sends the unchanged retention and EXIF settings with the new flag', async () => {
    const spy = vi
      .spyOn(workspaceApi, 'updateSettings')
      .mockResolvedValue(makeWorkspace(false))
    render(McpSetting)

    await fireEvent.click(screen.getByRole('switch'))

    expect(spy).toHaveBeenCalledWith({
      version_retention_count: 5,
      exif_keep: true,
      exif_keep_gps: false,
      mcp_enabled: false,
    })
    await waitFor(() =>
      expect(screen.getByRole('switch')).toHaveAttribute(
        'aria-checked',
        'false'
      )
    )
  })

  it('reverts the switch when saving fails', async () => {
    vi.spyOn(workspaceApi, 'updateSettings').mockRejectedValue(
      new Error('network error')
    )
    render(McpSetting)

    await fireEvent.click(screen.getByRole('switch'))

    await waitFor(() =>
      expect(screen.getByRole('switch')).toHaveAttribute('aria-checked', 'true')
    )
  })

  it('is disabled for non-owners', () => {
    authStore.login(user, makeWorkspace(true), 'editor')
    render(McpSetting)
    expect(screen.getByRole('switch')).toBeDisabled()
  })
})
