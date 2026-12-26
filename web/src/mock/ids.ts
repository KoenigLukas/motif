/** Identifier and secret generators for the stateful mock. Mock-only; not security relevant. */

// Crockford's base32 alphabet, as the server's reset codes use (server/internal/auth/random.go).
const RESET_CODE_ALPHABET = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

function randomBytes(length: number): Uint8Array {
  const bytes = new Uint8Array(length);
  globalThis.crypto.getRandomValues(bytes);
  return bytes;
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
}

/** Generates a UUIDv7-shaped identifier (time-ordered prefix, version 7, RFC 4122 variant). */
export function newId(nowMs: number = Date.now()): string {
  const timestamp = Math.max(0, Math.floor(nowMs)).toString(16).padStart(12, '0').slice(-12);
  const random = randomBytes(10);
  random[0] = (random[0]! & 0x0f) | 0x70;
  random[2] = (random[2]! & 0x3f) | 0x80;
  const hex = toHex(random);
  return [
    timestamp.slice(0, 8),
    timestamp.slice(8, 12),
    hex.slice(0, 4),
    hex.slice(4, 8),
    hex.slice(8, 20),
  ].join('-');
}

/** Generates a 43-character base64url link token (256 bits), matching LinkToken (32..128). */
export function newLinkToken(): string {
  const bytes = randomBytes(32);
  let binary = '';
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

/** Generates a grouped base32 reset code such as K7MP-4W9X-2QRN-8VBT (80 bits). */
export function newResetCode(): string {
  const bytes = randomBytes(16);
  const chars = Array.from(bytes, (byte) => RESET_CODE_ALPHABET[byte % 32]!);
  const groups: string[] = [];
  for (let index = 0; index < 16; index += 4) {
    groups.push(chars.slice(index, index + 4).join(''));
  }
  return groups.join('-');
}

/** Normalizes a reset code for comparison: case-insensitive, ignoring dashes and spaces. */
export function normalizeResetCode(code: string): string {
  return code.replace(/[-\s]/g, '').toUpperCase();
}

/** A contract `Timestamp` (RFC 3339, whole seconds, UTC) from epoch milliseconds. */
export function toIso(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
}
