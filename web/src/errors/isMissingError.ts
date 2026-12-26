import type { NormalizedApiError } from './catalogue';

/**
 * True when a read of one item says it does not exist for the caller: `not_found`, or
 * `invalid_request` for a malformed ID. The page then shows "Page not found" (FR-PERM-004).
 */
export function isMissingError(error: NormalizedApiError | null | undefined): boolean {
  if (!error || error.kind === 'network') {
    return false;
  }
  return error.code === 'not_found' || error.code === 'invalid_request';
}
