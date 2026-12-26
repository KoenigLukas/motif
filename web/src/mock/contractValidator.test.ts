import { beforeAll, describe, expect, it } from 'vitest';
import { sampleBytes } from './libraryFiles';
import {
  contractRequestBodyOperations,
  findContractOperationId,
  prepareContractValidator,
  validateContractFetchResponse,
  validateContractRequest,
  validateContractResponse,
} from './contractValidator';

beforeAll(() => {
  prepareContractValidator();
});

// Verifies: FR-AUDIO-018 (the validator knows the raw body of uploadLibraryFile)
describe('request bodies', () => {
  it('accepts a binary body as application/octet-stream where the operation declares one', () => {
    for (const body of [sampleBytes('flac'), new ArrayBuffer(4), new Blob(['x'])]) {
      const result = validateContractRequest({
        operationId: 'uploadLibraryFile',
        contentType: 'application/octet-stream',
        body,
      });
      expect(result.errors).toEqual([]);
      expect(result.valid).toBe(true);
    }
  });

  it('refuses a media type the operation does not declare, a missing required body and a non-binary body', () => {
    const json = validateContractRequest({ operationId: 'uploadLibraryFile', contentType: 'application/json', body: {} });
    expect(json.valid).toBe(false);
    expect(json.errors.join()).toContain('application/octet-stream');
    expect(validateContractRequest({ operationId: 'uploadLibraryFile' }).valid).toBe(false);
    const notBytes = validateContractRequest({
      operationId: 'uploadLibraryFile',
      contentType: 'application/octet-stream',
      body: { a: 1 },
    });
    expect(notBytes.valid).toBe(false);
    // A string is no binary request body (it stays accepted for a response, such as SSE text).
    const text = validateContractRequest({ operationId: 'uploadLibraryFile', contentType: 'application/octet-stream', body: 'raw' });
    expect(text.valid).toBe(false);
    const answer = validateContractResponse({ operationId: 'getLibraryCover', status: 200, contentType: 'image/png', body: 'raw' });
    expect(answer.errors).toEqual([]);
  });

  it('still checks a JSON body against its schema', () => {
    const ok = validateContractRequest({
      operationId: 'createLibraryFolder',
      contentType: 'application/json',
      body: { parentFolderId: null, name: 'Live' },
    });
    expect(ok.errors).toEqual([]);
    const bad = validateContractRequest({
      operationId: 'createLibraryFolder',
      contentType: 'application/json',
      body: { name: 'Live', extra: 1 },
    });
    expect(bad.valid).toBe(false);
    expect(validateContractRequest({ operationId: 'getMe', contentType: 'application/json', body: {} }).valid).toBe(false);
  });
});

// Verifies: FR-AUDIO-018 (every request body of the contract is checked, not only the four library writes)
describe('request check coverage', () => {
  it('has a check path for every operation with a requestBody', () => {
    const operations = contractRequestBodyOperations();
    expect(operations.length).toBeGreaterThan(20);
    expect(operations.map((operation) => operation.operationId)).toEqual(
      expect.arrayContaining(['uploadLibraryFile', 'createLibraryFolder', 'setLibraryFolderOrder', 'createRoom']),
    );
    for (const { operationId, method, path, mediaTypes } of operations) {
      // The central check finds the operation of a request by method and path ...
      expect(findContractOperationId(method, path.replace(/\{[^}]+\}/g, 'x')), operationId).toBe(operationId);
      // ... and refuses a body that cannot match any media type the operation declares.
      expect(mediaTypes.length, operationId).toBeGreaterThan(0);
      expect(validateContractRequest({ operationId, contentType: 'application/x-nothing', body: 42 }).valid, operationId).toBe(false);
      for (const contentType of mediaTypes) {
        const body = contentType === 'application/json' ? 42 : { not: 'bytes' };
        expect(validateContractRequest({ operationId, contentType, body }).valid, `${operationId} ${contentType}`).toBe(false);
      }
    }
  });
});

// Verifies: FR-AUDIO-021 (getLibraryCover answers an image)
describe('binary responses', () => {
  it('accepts the declared image types and refuses others', async () => {
    const png = new Response(sampleBytes('png'), { status: 200, headers: { 'Content-Type': 'image/png' } });
    const { result, body } = await validateContractFetchResponse('getLibraryCover', png);
    expect(result.errors).toEqual([]);
    expect(body).toBeInstanceOf(Uint8Array);
    expect(
      validateContractResponse({ operationId: 'getLibraryCover', status: 200, body: sampleBytes('png'), contentType: 'image/gif' })
        .valid,
    ).toBe(false);
  });

  it('keeps checking the JSON errors of the same operation', () => {
    const notFound = { error: { code: 'not_found', message: 'x' } };
    expect(validateContractResponse({ operationId: 'getLibraryCover', status: 404, body: notFound }).errors).toEqual([]);
  });
});
