import { describe, expect, it } from 'vitest';
import { normalizeHttpError, normalizeNetworkError } from './catalogue';
import { isMissingError } from './isMissingError';

const failure = (status: number, code: string) =>
  normalizeHttpError({ status, body: { error: { code, message: code } } });

describe('isMissingError', () => {
  // Verifies: FR-PERM-004
  it('is true for not_found and for the invalid_request of a malformed ID', () => {
    expect(isMissingError(failure(404, 'not_found'))).toBe(true);
    expect(isMissingError(failure(400, 'invalid_request'))).toBe(true);
  });

  it('is false for other refusals, a network failure and no error', () => {
    expect(isMissingError(failure(403, 'forbidden'))).toBe(false);
    expect(isMissingError(failure(500, 'internal_error'))).toBe(false);
    expect(isMissingError(normalizeNetworkError())).toBe(false);
    expect(isMissingError(null)).toBe(false);
    expect(isMissingError(undefined)).toBe(false);
  });
});
