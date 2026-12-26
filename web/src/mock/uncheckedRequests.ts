import { expect } from 'vitest';

/**
 * The opt-out of the central request check (`createMockServer` checks the body of every request
 * against the contract). A test that sends an invalid body on purpose, to see the refusal of the
 * mock, calls `allowInvalidRequests()` first; it holds for that test only.
 */
const allowed = new Set<string>();

export function allowInvalidRequests(): void {
  const name = expect.getState().currentTestName;
  if (name !== undefined) {
    allowed.add(name);
  }
}

/** Whether the running test has opted out. */
export function invalidRequestsAllowed(): boolean {
  const name = expect.getState().currentTestName;
  return name !== undefined && allowed.has(name);
}
