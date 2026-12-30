import { API_BASE_PATH } from './base';

declare global {
  interface Window {
    /** What `public/early-read.js` asked for while the program was still loading (ADR 0171). */
    motifEarlyAnswers?: {
      /** `performance.now()` when it began. */
      readonly since: number;
      /** By path below the API. */
      readonly answers: Record<string, Promise<Response> | undefined>;
    };
  }
}

/** So long after the page was opened an answer is no longer one of the first. */
const FIRST_MS = 10_000;

function answersOf(): Record<string, Promise<Response> | undefined> {
  const early = window.motifEarlyAnswers;
  if (early && performance.now() - early.since > FIRST_MS) delete window.motifEarlyAnswers;
  return window.motifEarlyAnswers?.answers ?? {};
}

function take(path: string): Promise<Response> | undefined {
  const answers = answersOf();
  const answer = answers[path];
  delete answers[path];
  return answer;
}

/** The answer to a request that was sent early, once: the next request of the same kind goes to the server. */
export function takeEarlyAnswer(request: Request): Promise<Response> | undefined {
  if (request.method !== 'GET') {
    // Whoever signs in or out, or changes something, gets answers from after it.
    delete window.motifEarlyAnswers;
    return undefined;
  }
  const { pathname, search } = new URL(request.url);
  return search === '' ? take(pathname.slice(API_BASE_PATH.length)) : undefined;
}

/** The items of a list that was asked for early, once; null when there are none or the server refused. */
export async function takeEarlyItems<T>(path: string): Promise<readonly T[] | null> {
  try {
    const response = await take(path);
    return response?.ok ? ((await response.json()) as { readonly items: readonly T[] }).items : null;
  } catch {
    return null;
  }
}

export const hasEarlyAnswer = (path: string): boolean => answersOf()[path] !== undefined;
