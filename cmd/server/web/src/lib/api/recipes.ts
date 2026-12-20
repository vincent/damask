import { apiFetch } from './client'
import type { definitions } from './types.gen'

/** A saved or built-in recipe as returned by the API. */
export type SavedRecipe = definitions['api.RecipeResponse']
/** A transform recipe: {version: 1, steps: [...]}. */
export type Recipe = definitions['transform.Recipe']
export type RecipeStep = definitions['transform.RecipeStep']
export type RecipeSourceKind = SavedRecipe['source_kind']
export type GeneratedRecipe = definitions['api.GeneratedRecipeResponse']

export interface CreateRecipeParams {
  name: string
  description?: string
  source_kind: RecipeSourceKind
  recipe: Recipe
}

/** Partial update: omitted fields are left unchanged. */
export interface UpdateRecipeParams {
  name?: string
  description?: string
  recipe?: Recipe
}

/** Workspace recipe endpoints. Built-in recipes (id "builtin:…") are read-only. */
export const recipeApi = {
  /** GET /api/v1/recipes — built-ins first, then workspace recipes by name. */
  list: (sourceKind?: RecipeSourceKind) => {
    const qs = sourceKind
      ? `?source_kind=${encodeURIComponent(sourceKind)}`
      : ''
    return apiFetch<definitions['api.ListRecipesResponse']>(
      `/api/v1/recipes${qs}`
    ).then((r) => [...r.recipes])
  },

  /** GET /api/v1/recipes/:id */
  get: (id: string) =>
    apiFetch<SavedRecipe>(`/api/v1/recipes/${encodeURIComponent(id)}`),

  /** POST /api/v1/recipes (editor+) */
  create: (params: CreateRecipeParams) =>
    apiFetch<SavedRecipe>('/api/v1/recipes', {
      method: 'POST',
      body: JSON.stringify(params),
    }),

  /** PUT /api/v1/recipes/:id (editor+) */
  update: (id: string, params: UpdateRecipeParams) =>
    apiFetch<SavedRecipe>(`/api/v1/recipes/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(params),
    }),

  /**
   * POST /api/v1/recipes/generate (editor+) — turns a description into a
   * validated, unsaved recipe. Pass the recipe being edited to modify it.
   * Errors: ai_not_configured (409), ai_recipe_invalid (422), ai_unavailable (502).
   */
  generate: (params: {
    prompt: string
    source_kind: RecipeSourceKind
    recipe?: Recipe
  }) =>
    apiFetch<GeneratedRecipe>('/api/v1/recipes/generate', {
      method: 'POST',
      body: JSON.stringify(params),
    }),

  /** DELETE /api/v1/recipes/:id (editor+) */
  delete: (id: string) =>
    apiFetch<void>(`/api/v1/recipes/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
}
