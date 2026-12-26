import { describe, expect, it } from 'vitest';
import { prepareContractValidator } from './contractValidator';
import { createMockHandlers } from './handlers';
import { MOCK_IDS } from './scenarios';
import { createMockStore } from './store';
import { allowInvalidRequests } from './uncheckedRequests';
import { mockServerLifecycle } from '../test/mockApp';

const { server } = mockServerLifecycle('libraries-rights', {
  beforeAll: () => {
    prepareContractValidator();
  },
});

const BASE = 'http://localhost:3000/api/v1';

const postFolder = (body: unknown) =>
  globalThis.fetch(`${BASE}/libraries/${MOCK_IDS.uploadsLibrary}/folders`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });

// Verifies: FR-AUDIO-019 (the test server checks every request body against the contract)
describe('the central request check of the test server', () => {
  it('lets a request that matches the contract through', async () => {
    expect((await postFolder({ parentFolderId: null, name: 'Live' })).status).toBe(201);
  });

  it('answers 500 naming the operation for a body that does not match, without opting out', async () => {
    const response = await postFolder({ parentFolderId: null, name: 5 });
    expect(response.status).toBe(500);
    const body = (await response.json()) as { error: { message: string } };
    expect(body.error.message).toContain('createLibraryFolder');
    expect(body.error.message).toContain('does not match the contract');
  });

  it('refuses a Content-Type the operation does not declare and a body that is not JSON', async () => {
    const wrongType = await globalThis.fetch(`${BASE}/libraries/${MOCK_IDS.uploadsLibrary}/files?name=a.mp3`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    });
    expect(wrongType.status).toBe(500);
    const notJson = await globalThis.fetch(`${BASE}/libraries/${MOCK_IDS.uploadsLibrary}/folders`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{',
    });
    expect(notJson.status).toBe(500);
  });

  it('lets a test that sends an invalid body on purpose opt out, for that test only', async () => {
    allowInvalidRequests();
    const response = await postFolder({ parentFolderId: null, name: 5 });
    expect(response.status).toBe(400);
  });
});

// Verifies: FR-AUDIO-019 (the mock that runs in the browser never turns a request into a 500)
describe('the mock without the check', () => {
  it('does not check requests unless asked to', async () => {
    server.resetHandlers(...createMockHandlers(createMockStore('libraries-rights')));
    expect((await postFolder({ parentFolderId: null, name: 5 })).status).toBe(400);
  });
});
