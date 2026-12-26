import { describe, expect, it } from 'vitest';
import { normalizeHttpError } from '../../errors';
import { blockedAlertFor, dialogError, errorTextFor } from './errorText';
import { EN, errMessage, errRecovery } from '../../test/englishText';

function nodeError(status: 502 | 504, code: string, speakerIds?: string[]) {
  return normalizeHttpError({
    status,
    body: { error: { code, message: 'x', ...(speakerIds ? { details: { speakerIds } } : {}) } },
  });
}

const KITCHEN = { id: 'k', name: 'Kitchen' };
const DECK = { id: 'd', name: 'Deck' };

describe('errorTextFor for node errors', () => {
  // Verifies: FR-APP-004, NFR-PLAY-002
  it('names the speaker from details.speakerIds', () => {
    expect(errorTextFor(EN, nodeError(502, 'node_refused', ['k']), [KITCHEN, DECK])).toBe(
      'Kitchen refused the request. Try again or check the speaker.',
    );
    expect(errorTextFor(EN, nodeError(504, 'node_timeout', ['d']), [KITCHEN, DECK])).toBe(
      'Deck did not answer in time. Check that it is online and try again.',
    );
  });

  it('joins two or more names', () => {
    expect(errorTextFor(EN, nodeError(502, 'node_refused', ['k', 'd']), [KITCHEN, DECK])).toBe(
      'Kitchen and Deck refused the request. Try again or check the speaker.',
    );
  });

  it('names the one speaker the request was about when no id is given', () => {
    expect(errorTextFor(EN, nodeError(502, 'node_refused'), [KITCHEN])).toContain('Kitchen refused the request.');
  });

  it('falls back to "A speaker" without known names, and never shows the annotation', () => {
    expect(errorTextFor(EN, nodeError(502, 'node_refused', ['zzz']), [KITCHEN, DECK])).toBe(
      'A speaker refused the request. Try again or check the speaker.',
    );
    expect(errorTextFor(EN, nodeError(504, 'node_timeout'))).toBe(
      'A speaker did not answer in time. Check that it is online and try again.',
    );
  });
});

describe('blockedAlertFor', () => {
  // Verifies: FR-ROOM-005, FR-APP-003 (a dialog whose subject is gone or no longer manageable cannot save)
  it('says not found when the subject is gone, even if Manage is held', () => {
    expect(blockedAlertFor(EN, { isGone: true, canManage: true })).toEqual({
      title: errMessage('not_found'),
    });
  });

  it('says forbidden with its recovery when Manage was withdrawn', () => {
    expect(blockedAlertFor(EN, { isGone: false, canManage: false })).toEqual({
      title: errMessage('forbidden'),
      body: errRecovery('forbidden'),
    });
  });

  it('is null while the dialog may still save', () => {
    expect(blockedAlertFor(EN, { isGone: false, canManage: true })).toBeNull();
  });
});

describe('dialogError', () => {
  it('gives the message with its recovery and the code details', () => {
    const error = normalizeHttpError({
      status: 403,
      body: { error: { code: 'forbidden', message: 'x' } },
    });
    const shown = dialogError(EN, error);
    expect(shown.message).toBe(errorTextFor(EN, error));
    expect(shown.details).toContain('forbidden');
  });
});
