import { describe, expect, it } from 'vitest';
import { EN, en, errMessage } from '../test/englishText';
import {
  ERROR_DISPLAY_CLASS,
  ERROR_CODES,
  ERROR_CODE_STATUS,
  catalogueRecovery,
  isErrorCode,
  normalizeHttpError,
  normalizeNetworkError,
  parseErrorEnvelope,
  type ErrorCode,
} from './index';

describe('error catalogue completeness and wording (M1-M4)', () => {
  // Verifies: IR-SEC-002
  it('maps every generated ErrorCode in ERROR_CODES with exact totality', () => {
    expect(ERROR_CODES).toHaveLength(61);

    const catalogueKeys = Object.keys(ERROR_DISPLAY_CLASS).sort();
    const expectedKeys = [...ERROR_CODES].sort();
    expect(catalogueKeys).toEqual(expectedKeys);

    for (const code of ERROR_CODES) {
      const entry = { message: errMessage(code), recovery: catalogueRecovery(EN, code) };
      expect(entry.message.trim().length).toBeGreaterThan(0);
      expect(entry.message).not.toBe(code);
      expect(entry.message).not.toContain('`');
      if (entry.recovery !== null) {
        expect(entry.recovery.trim().length).toBeGreaterThan(0);
        expect(entry.recovery).not.toContain('`');
      }
    }
  });

  // Verifies: IR-SEC-003
  it('maps every generated ErrorCode to a single HTTP error status in valid ranges', () => {
    const allowedStatuses = new Set([400, 401, 403, 404, 409, 413, 429, 500, 502, 503, 504, 507]);
    for (const code of ERROR_CODES) {
      const status = ERROR_CODE_STATUS[code];
      expect(Number.isInteger(status)).toBe(true);
      expect(allowedStatuses.has(status)).toBe(true);
    }

    expect(ERROR_CODE_STATUS.invalid_request).toBe(400);
    expect(ERROR_CODE_STATUS.unauthenticated).toBe(401);
    expect(ERROR_CODE_STATUS.access_expired).toBe(401);
    expect(ERROR_CODE_STATUS.forbidden).toBe(403);
    expect(ERROR_CODE_STATUS.not_found).toBe(404);
    expect(ERROR_CODE_STATUS.speaker_busy).toBe(409);
    expect(ERROR_CODE_STATUS.body_too_large).toBe(413);
    expect(ERROR_CODE_STATUS.rate_limited).toBe(429);
    expect(ERROR_CODE_STATUS.internal_error).toBe(500);
    expect(ERROR_CODE_STATUS.node_refused).toBe(502);
    expect(ERROR_CODE_STATUS.database_unavailable).toBe(503);
    expect(ERROR_CODE_STATUS.node_timeout).toBe(504);
  });

  // Verifies: NFR-APP-001
  it('contains English glossary text only and no German terms or raw error codes as messages', () => {
    const forbiddenGermanTerms = /\b(Raum|Gruppe|Lautsprecher)\b/i;

    for (const code of ERROR_CODES) {
      const entry = { message: errMessage(code), recovery: catalogueRecovery(EN, code) };
      expect(entry.message).not.toMatch(forbiddenGermanTerms);
      if (entry.recovery !== null) {
        expect(entry.recovery).not.toMatch(forbiddenGermanTerms);
      }
      // Rule M2: internal error code never appears as the plain-English message.
      expect(entry.message.toLowerCase()).not.toContain(code);
    }

    const nonCatalogueTexts: string[] = [
      en('errors.networkError.message'),
      en('errors.networkError.recovery'),
      en('errors.networkError.details'),
      en('errors.serverNotReady.heading'),
      en('errors.offlineSignOut.title'),
      en('errors.offlineSignOut.body'),
      en('errors.offlineSignOut.recovery'),
      en('errors.unknownClientError.message'),
      en('errors.unknownClientError.recovery'),
      en('errors.unknownServerError.message'),
      en('errors.unknownServerError.recovery'),
    ];
    for (const text of nonCatalogueTexts) {
      expect(text.trim().length).toBeGreaterThan(0);
      expect(text).not.toMatch(forbiddenGermanTerms);
    }

    // Glossary checks on group terms in the error catalogue.
    expect(errMessage('group_empty')).toBe('This speaker group has no speakers.');
    expect(errMessage('default_group_protected')).toBe(
      'The default user group cannot be deleted.',
    );
  });

  // Verifies: NFR-APP-001
  it('preserves accessibility.md section 5.2 display classes and verbatim 5.3 wording', () => {
    expect(ERROR_DISPLAY_CLASS.username_taken).toBe('validation');
    expect(ERROR_DISPLAY_CLASS.name_taken).toBe('validation');
    expect(ERROR_DISPLAY_CLASS.invalid_credentials).toBe('validation');
    expect(errMessage('origin_rejected')).toBe(
      "This page was opened from an address the server doesn't accept. Open motif at its normal address and try again.",
    );
    expect(catalogueRecovery(EN, 'origin_rejected')).toBeNull();
    expect(ERROR_DISPLAY_CLASS.origin_rejected).toBe('interface_defect');
    expect(ERROR_DISPLAY_CLASS.forbidden).toBe('permission_denied');
    expect(ERROR_DISPLAY_CLASS.database_unavailable).toBe('server_not_ready');
    expect(ERROR_DISPLAY_CLASS.node_timeout).toBe('node_fault');
    expect(ERROR_DISPLAY_CLASS.rate_limited).toBe('rate_or_size');

    expect(en('errors.networkError.message')).toBe("Can't reach the motif server.");
    expect(en('errors.networkError.recovery')).toBe('Retry.');
    expect(en('errors.networkError.details')).toBe(
      'No answer from the server (network failure).',
    );
    expect(en('errors.serverNotReady.heading')).toBe('Server not ready');
    expect(en('errors.offlineSignOut.recovery')).toBe('Sign out again');
  });

  it('validates ErrorCode membership via isErrorCode', () => {
    for (const code of ERROR_CODES) {
      expect(isErrorCode(code)).toBe(true);
    }
    expect(isErrorCode('unknown_code')).toBe(false);
    expect(isErrorCode('')).toBe(false);
    expect(isErrorCode(null)).toBe(false);
    expect(isErrorCode(404)).toBe(false);
  });
});

describe('error envelope parsing and normalization', () => {
  // Verifies: IR-SEC-001
  it('parses valid error envelopes with structured details safely', () => {
    const envelope = {
      error: {
        code: 'validation_failed',
        message: 'Raw backend explanation that must not become primary UI message',
        details: {
          fields: [
            { field: '/name', problem: 'too_long' },
            { field: 123, problem: 'ignored_invalid_entry' },
          ],
          speakerIds: ['0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b'],
          sessionId: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8c',
          retryAfterSeconds: 15,
          currentIncarnation: 4,
          currentQueueRevision: 7,
        },
      },
    };

    const parsedObj = parseErrorEnvelope(envelope);
    expect(parsedObj).toEqual({
      code: 'validation_failed',
      details: {
        fields: [{ field: '/name', problem: 'too_long' }],
        speakerIds: ['0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b'],
        sessionId: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8c',
        retryAfterSeconds: 15,
        currentIncarnation: 4,
        currentQueueRevision: 7,
      },
    });

    const parsedStr = parseErrorEnvelope(JSON.stringify(envelope));
    expect(parsedStr).toEqual(parsedObj);
  });

  // Verifies: IR-SEC-001
  it('returns null without throwing on malformed, HTML, empty, or unexpected bodies', () => {
    expect(parseErrorEnvelope('')).toBeNull();
    expect(parseErrorEnvelope('<html><body>502 Bad Gateway</body></html>')).toBeNull();
    expect(parseErrorEnvelope('{not valid json')).toBeNull();
    expect(parseErrorEnvelope(null)).toBeNull();
    expect(parseErrorEnvelope([])).toBeNull();
    expect(parseErrorEnvelope({ message: 'missing error wrapper' })).toBeNull();
    expect(parseErrorEnvelope({ error: { code: '' } })).toBeNull();
    expect(parseErrorEnvelope({ error: { code: 'bad code with spaces' } })).toBeNull();
  });

  // Verifies: IR-SEC-001, IR-SEC-003, NFR-APP-001
  it('normalizes known catalogue responses using catalogue text instead of server message', () => {
    const normalized = normalizeHttpError({
      status: 409,
      body: {
        error: {
          code: 'speaker_busy',
          message: 'Speaker uuid-123 is busy in Gruppe Wohnzimmer',
          details: {
            speakerIds: ['0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b'],
            sessionId: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8c',
          },
        },
      },
    });

    expect(normalized).toEqual({
      kind: 'catalogue',
      status: 409,
      code: 'speaker_busy',
      displayClass: 'conflict',
      detailsText: 'Code: speaker_busy',
      details: {
        speakerIds: ['0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b'],
        sessionId: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8c',
      },
    });
  });

  // Verifies: IR-SEC-003
  it('extracts retryAfterSeconds from Retry-After header when omitted from JSON details', () => {
    const fromHeadersInstance = normalizeHttpError({
      status: 503,
      headers: new Headers({ 'Retry-After': '12' }),
      body: {
        error: {
          code: 'database_unavailable' satisfies ErrorCode,
          message: 'db down',
        },
      },
    });
    expect(fromHeadersInstance.details.retryAfterSeconds).toBe(12);
    expect(fromHeadersInstance.displayClass).toBe('server_not_ready');
    expect(fromHeadersInstance.detailsText).toBe('Code: database_unavailable');

    const fromJsonPreferred = normalizeHttpError({
      status: 429,
      headers: { 'retry-after': '99' },
      body: {
        error: {
          code: 'rate_limited',
          message: 'slow down',
          details: { retryAfterSeconds: 7 },
        },
      },
    });
    expect(fromJsonPreferred.details.retryAfterSeconds).toBe(7);
  });

  // Verifies: IR-SEC-001, IR-SEC-002
  it('falls back cleanly for unknown 4xx/5xx error codes and non-JSON responses', () => {
    const unknown4xx = normalizeHttpError({
      status: 422,
      body: {
        error: {
          code: 'future_validation_variant',
          message: 'Internal backend wording',
        },
      },
    });
    expect(unknown4xx).toEqual({
      kind: 'unknown_http',
      status: 422,
      code: 'future_validation_variant',
      displayClass: 'interface_defect',
      detailsText: 'Code: future_validation_variant',
      details: {},
    });

    const unknown5xx = normalizeHttpError({
      status: 502,
      body: {
        error: {
          code: 'future_node_code',
          message: 'Raw trace',
        },
      },
    });
    expect(unknown5xx).toEqual({
      kind: 'unknown_http',
      status: 502,
      code: 'future_node_code',
      displayClass: 'server_fault',
      detailsText: 'Code: future_node_code',
      details: {},
    });

    const malformed502 = normalizeHttpError({
      status: 502,
      body: '<html>Bad Gateway</html>',
    });
    expect(malformed502).toEqual({
      kind: 'unknown_http',
      status: 502,
      code: null,
      displayClass: 'server_fault',
      detailsText: null,
      details: {},
    });
  });

  // Verifies: IR-SEC-001, NFR-APP-001
  it('normalizes network failures with exact M2 detailsText and no raw Error leak', () => {
    const rawErr = new TypeError('Failed to fetch https://internal.secret.local:8443/api/v1/me');
    const normalized = normalizeNetworkError(rawErr);

    expect(normalized).toEqual({
      kind: 'network',
      status: null,
      code: null,
      displayClass: 'network_failure',
      detailsText: 'No answer from the server (network failure).',
      details: {},
    });
    expect(normalized.detailsText).not.toContain('Failed to fetch');
  });

  // Verifies: IR-SEC-003
  it('parses HTTP-date Retry-After headers and discards out-of-range detail fields', () => {
    const futureDate = new Date(Date.now() + 10_000).toUTCString();
    const withHttpDate = normalizeHttpError({
      status: 429,
      headers: new Headers({ 'Retry-After': futureDate }),
      body: {
        error: {
          code: 'throttled',
          message: 'Wait',
          details: {
            retryAfterSeconds: 0,
            currentIncarnation: -1,
            currentQueueRevision: 1.5,
            speakerIds: ['', 42],
          },
        },
      },
    });

    expect(withHttpDate.details.retryAfterSeconds).toBeGreaterThanOrEqual(1);
    expect(withHttpDate.details.retryAfterSeconds).toBeLessThanOrEqual(11);
    expect(withHttpDate.details.currentIncarnation).toBeUndefined();
    expect(withHttpDate.details.currentQueueRevision).toBeUndefined();
    expect(withHttpDate.details.speakerIds).toBeUndefined();
  });
});

describe('design annotations', () => {
  // Verifies: FR-APP-004 (the page never shows a design note such as "(Names it.)")
  it('has no design annotation such as "(Names it.)" or a details field in a message or recovery', () => {
    const annotation = /\([A-Z][^)]*\)|details\./;
    for (const code of ERROR_CODES) {
      const { message, recovery } = { message: errMessage(code), recovery: catalogueRecovery(EN, code) };
      expect(message).not.toMatch(annotation);
      expect(recovery ?? '').not.toMatch(annotation);
    }
  });
});
