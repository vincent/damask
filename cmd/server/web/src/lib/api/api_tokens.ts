import { apiFetch } from './client'
import type { definitions } from './types.gen'

export type ApiToken = definitions['api.PersonalTokenResponse']
export type CreatedApiToken = definitions['api.CreatedPersonalTokenResponse']
export type ApiTokenRole = 'viewer' | 'editor' | 'owner'

/**
 * Personal API tokens — long-lived bearer credentials for integrations
 * (CMS plugins, scripts). These endpoints only accept a browser session.
 */
export const apiTokenApi = {
  /** GET /api/v1/api-tokens — the caller's tokens in the current workspace (no secrets). */
  list: () => apiFetch<ApiToken[]>('/api/v1/api-tokens'),

  /** POST /api/v1/api-tokens — the response is the only time the secret is returned. */
  create: (body: { name: string; role: ApiTokenRole; expires_at?: string }) =>
    apiFetch<CreatedApiToken>('/api/v1/api-tokens', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  /** DELETE /api/v1/api-tokens/:id — revoke immediately. */
  revoke: (id: string) =>
    apiFetch<void>(`/api/v1/api-tokens/${id}`, { method: 'DELETE' }),
}
