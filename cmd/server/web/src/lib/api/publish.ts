import { apiFetch } from './client'
import type { definitions } from './types.gen'

export type PublishTarget = definitions['api.PublishTargetResponse']
export type PublishTargetRequest = definitions['api.PublishTargetRequest']
export type PublishRun = definitions['api.PublishRunResponse']
export type PublishItem = definitions['api.PublishItemResponse']
export type PublishRendition = definitions['api.PublishRenditionResponse']

export type PublishSelectionType = 'project' | 'folder' | 'collection' | 'tag'
export type PublishMetaField = 'title' | 'alt_text' | 'caption' | 'description'

export interface WordPressConfig {
  site_url: string
  username: string
  /** Empty on update keeps the stored password. */
  application_password: string
}

const base = '/api/v1/publish-targets'

/** Publish targets — push project assets into a CMS media library (WordPress). */
export const publishApi = {
  list: () => apiFetch<PublishTarget[]>(base),

  get: (id: string) => apiFetch<PublishTarget>(`${base}/${id}`),

  /** Owner only. */
  create: (body: PublishTargetRequest) =>
    apiFetch<PublishTarget>(base, {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  /** Owner only. Full update; empty secret values keep the stored ones. */
  update: (id: string, body: PublishTargetRequest) =>
    apiFetch<PublishTarget>(`${base}/${id}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),

  /** Owner only. Remote media is not deleted. */
  delete: (id: string) => apiFetch<void>(`${base}/${id}`, { method: 'DELETE' }),

  /** Owner only. Tests unsaved settings against the remote. */
  validateConfig: (targetType: string, targetConfig: WordPressConfig) =>
    apiFetch<{ ok: boolean }>(`${base}/validate`, {
      method: 'POST',
      body: JSON.stringify({
        target_type: targetType,
        target_config: targetConfig,
      }),
    }),

  /** Tests a saved target's connection. */
  validate: (id: string) =>
    apiFetch<{ ok: boolean }>(`${base}/${id}/validate`, { method: 'POST' }),

  /** Editor+. Enqueues a run; 409 when one is already active. */
  run: (id: string) =>
    apiFetch<PublishRun>(`${base}/${id}/run`, { method: 'POST' }),

  listRuns: (id: string, limit = 10) =>
    apiFetch<PublishRun[]>(`${base}/${id}/runs?limit=${limit}`),

  getRun: (id: string, runId: string) =>
    apiFetch<PublishRun>(`${base}/${id}/runs/${runId}`),

  listItems: (id: string) => apiFetch<PublishItem[]>(`${base}/${id}/items`),

  renditions: (projectId: string) =>
    apiFetch<PublishRendition[]>(
      `${base}/renditions?project_id=${encodeURIComponent(projectId)}`
    ),
}
