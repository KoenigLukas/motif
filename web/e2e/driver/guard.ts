import { test } from '@playwright/test';

const INTEGRATED_PROJECT = 'integrated';

/** True for the projects that run against the real stack (`integrated`, `integrated-stack-control`). */
export function isIntegratedProjectName(name: string): boolean {
  return name === INTEGRATED_PROJECT || name.startsWith(`${INTEGRATED_PROJECT}-`);
}

/** True when the running test belongs to the `integrated` project. */
function inIntegratedProject(): boolean {
  try {
    return isIntegratedProjectName(test.info().project.name);
  } catch {
    return false;
  }
}

/** Throws in the `integrated` project: mock-only controls are not allowed there (docs/integration.md). */
export function assertMockAllowed(what: string): void {
  if (inIntegratedProject()) {
    throw new Error(`${what} is mock-only and not allowed in the integrated project.`);
  }
}

export const isMockUrl = (url: string): boolean => url.includes('mockScenario=');
