import { describe, expect, it, vi } from 'vitest';
import { callWithApi, createMotifApiClient, noClient } from './index';

describe('noClient and callWithApi', () => {
  // Verifies: FR-APP-006
  it('noClient is a network failure', () => {
    const result = noClient();
    expect(result.ok).toBe(false);
    expect(result.error.kind).toBe('network');
  });

  it('answers noClient without running the operation while there is no client', async () => {
    const operation = vi.fn();
    const result = await callWithApi(null, operation);
    expect(operation).not.toHaveBeenCalled();
    expect(result).toEqual(noClient());
  });

  it('runs the operation with the client and returns its result', async () => {
    const api = createMotifApiClient({ fetch: () => Promise.reject(new Error('unused')) });
    const operation = vi.fn(async () => ({ ok: true as const, data: 7, status: 200 }));
    const result = await callWithApi(api, operation);
    expect(operation).toHaveBeenCalledWith(api);
    expect(result).toEqual({ ok: true, data: 7, status: 200 });
  });
});
