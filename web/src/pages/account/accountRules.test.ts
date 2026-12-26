import { describe, expect, it } from 'vitest';
import { codePointLength } from '../../api';
import { createAppIntl } from '../../i18n';
import {
  accountText,
  passwordRules,
  isUnusableLinkToken,
  newPasswordProblem,
  remainingText,
  waitMessage,
} from './accountRules';

// U+1F600, one code point and two UTF-16 code units.
const EMOJI = '\u{1F600}';
const en = createAppIntl('en');
const de = createAppIntl('de');

describe('account field rules', () => {
  // Verifies: FR-AUTH-010, FR-APP-010 (NewPassword minLength 8 / maxLength 256 count code points)
  it('counts code points, not UTF-16 code units, for the password bounds', () => {
    expect(EMOJI.length).toBe(2);
    expect(codePointLength(EMOJI)).toBe(1);

    // Four emoji are eight UTF-16 units but four code points: too short.
    expect(newPasswordProblem(en, EMOJI.repeat(4))).toBe(accountText(en).passwordPolicy);
    expect(passwordRules(en).find((rule) => rule.id === 'length')?.test(EMOJI.repeat(4))).toBe(false);
    expect(newPasswordProblem(en, EMOJI.repeat(8))).toBeUndefined();
    expect(passwordRules(en).find((rule) => rule.id === 'length')?.test(EMOJI.repeat(8))).toBe(true);

    // 256 emoji are 512 UTF-16 units but within maxLength 256; 257 are over it.
    expect(newPasswordProblem(en, EMOJI.repeat(256))).toBeUndefined();
    expect(newPasswordProblem(en, EMOJI.repeat(257))).toBe(accountText(en).passwordTooLong);
    expect(newPasswordProblem(en, 'a'.repeat(256))).toBeUndefined();
    expect(newPasswordProblem(en, 'a'.repeat(257))).toBe(accountText(en).passwordTooLong);
  });

  // Verifies: FR-APP-010 (LinkToken minLength 32 / maxLength 128 count code points)
  it('checks the link token bounds in code points', () => {
    expect(isUnusableLinkToken(null)).toBe(true);
    expect(isUnusableLinkToken('a'.repeat(31))).toBe(true);
    expect(isUnusableLinkToken('a'.repeat(32))).toBe(false);
    expect(isUnusableLinkToken(EMOJI.repeat(16))).toBe(true);
    expect(isUnusableLinkToken(EMOJI.repeat(128))).toBe(false);
    expect(isUnusableLinkToken('a'.repeat(129))).toBe(true);
  });

  // Verifies: NFR-AUTH-005, NFR-APP-001 (sign-in.md E3 and README C5 texts)
  it('words the fixed pause alert and the ticking remainder', () => {
    expect(waitMessage(en, 'throttled', 30)).toBe('Too many failed attempts. Try again in 30 seconds.');
    expect(waitMessage(en, 'rate_limited', 1)).toBe('Too many requests. Wait 1 second, then try again.');
    expect(remainingText(en, 28)).toBe('28 seconds left.');
    expect(remainingText(en, 1)).toBe('1 second left.');
  });

  // Verifies: NFR-APP-001 (D-165: validation texts and pauses follow the language)
  it('words the validation texts and the pause in German', () => {
    expect(newPasswordProblem(de, '')).toBe('Gib ein neues Passwort ein.');
    expect(newPasswordProblem(de, 'a'.repeat(257))).toBe(accountText(de).passwordTooLong);
    expect(passwordRules(de).map((rule) => rule.label)).toEqual([
      'Mindestens 8 Zeichen',
      'Keine Leerzeichen',
    ]);
    expect(waitMessage(de, 'throttled', 1)).toBe(
      'Zu viele fehlgeschlagene Versuche. Versuche es in 1 Sekunde erneut.',
    );
    expect(remainingText(de, 28)).toBe('Noch 28 Sekunden.');
  });
});
