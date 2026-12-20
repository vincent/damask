import type { Recipe } from '$lib/api'
import { m } from '$lib/paraglide/messages'
import { parseRecipeError, type RecipeServerError } from './recipeSchema'

/** Translated message for a recipe validation code (field-level or whole recipe). */
export function recipeErrorMessage(code: string): string {
  switch (code) {
    case 'required':
      return m.recipe_error_required()
    case 'out_of_range':
      return m.recipe_error_out_of_range()
    case 'invalid_color':
      return m.recipe_error_invalid_color()
    case 'empty_step':
      return m.recipe_error_empty_step()
    case 'incompatible_format':
    case 'invalid_format':
      return m.errors_invalid_format()
    default:
      return m.errors_invalid_recipe()
  }
}

/** Translated message for errors returned by the recipe and variant endpoints. */
export function recipeApiErrorMessage(message: string): string {
  switch (message) {
    case 'name_required':
      return m.recipe_error_name_required()
    case 'name_too_long':
      return m.recipe_error_name_too_long()
    case 'description_too_long':
      return m.recipe_error_description_too_long()
    case 'recipe_name_taken':
      return m.recipe_error_name_taken()
    case 'builtin_recipe_readonly':
      return m.recipe_error_builtin_readonly()
    case 'no_watermark_asset':
      return m.recipe_error_no_watermark()
    default:
      return message.startsWith('invalid_recipe')
        ? m.errors_invalid_recipe()
        : message
  }
}

/**
 * Splits a server error into a field error (shown next to the input) and a
 * form-level message. Non-recipe errors only produce a form-level message.
 */
export function splitRecipeApiError(
  message: string,
  sent?: Recipe
): { field: RecipeServerError | null; message: string } {
  const field = parseRecipeError(message, sent)
  if (field && field.field) {
    return { field, message: m.errors_invalid_recipe() }
  }
  return {
    field: null,
    message: field
      ? recipeErrorMessage(field.code)
      : recipeApiErrorMessage(message),
  }
}
