import type { Page } from '@playwright/test';

export interface Answer {
  readonly status: number;
  readonly code: string;
  readonly details: unknown;
  readonly body: unknown;
  /** `status code details`, for the OBSERVED lines. */
  readonly text: string;
}

function describeAnswer(status: number, text: string): Answer {
  let body: unknown;
  try {
    body = JSON.parse(text) as unknown;
  } catch {
    body = undefined;
  }
  const error = (body as { error?: { code?: string; details?: unknown } } | undefined)?.error;
  const code = error?.code ?? '';
  const details = error?.details;
  const detailText = details === undefined ? '' : ` details=${JSON.stringify(details)}`;
  return { status, code, details, body, text: `${status}${code ? ` ${code}` : ''}${detailText}` };
}

/** A direct App API call as the signed-in page (same cookies, same origin). */
export async function api(page: Page, method: 'GET' | 'PUT' | 'POST' | 'DELETE', path: string, data?: unknown): Promise<Answer> {
  const origin = new URL(page.url()).origin;
  const response = await page.request.fetch(`/api/v1${path}`, { method, headers: { Origin: origin }, data });
  return describeAnswer(response.status(), await response.text());
}
