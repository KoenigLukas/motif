import fs from 'node:fs';
import vm from 'node:vm';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { hasEarlyAnswer, takeEarlyAnswer, takeEarlyItems } from './earlyAnswers';

const get = (path: string) => new Request(`https://motif.test/api/v1${path}`);
const answer = (body: unknown, status = 200) => Promise.resolve(Response.json(body, { status }));

afterEach(() => {
  delete window.motifEarlyAnswers;
  vi.restoreAllMocks();
});

function early(answers: Record<string, Promise<Response>>) {
  window.motifEarlyAnswers = { since: performance.now(), answers };
}

describe('early answers', () => {
  // Verifies: FR-APP-006
  it('gives an early answer to one request of the same address', async () => {
    early({ '/me': answer({ id: 'anna' }), '/rooms': answer({ items: ['Kitchen'] }), '/speakers': answer({}, 403) });
    expect(takeEarlyAnswer(get('/me?limit=1'))).toBeUndefined();
    const me = await takeEarlyAnswer(get('/me'));
    expect(await me?.json()).toEqual({ id: 'anna' });
    expect(takeEarlyAnswer(get('/me'))).toBeUndefined();

    expect(hasEarlyAnswer('/rooms')).toBe(true);
    expect(await takeEarlyItems('/rooms')).toEqual(['Kitchen']);
    expect(hasEarlyAnswer('/rooms')).toBe(false);
    expect(await takeEarlyItems('/speakers')).toBeNull();
  });

  // Verifies: FR-AUTH-005
  it('forgets them once something is written, such as another sign-in, and ten seconds after the page opened', () => {
    early({ '/me': answer({ id: 'anna' }) });
    expect(takeEarlyAnswer(new Request('https://motif.test/api/v1/auth/login', { method: 'POST' }))).toBeUndefined();
    expect(takeEarlyAnswer(get('/me'))).toBeUndefined();

    early({ '/me': answer({ id: 'anna' }) });
    vi.spyOn(performance, 'now').mockReturnValue(performance.now() + 10_001);
    expect(takeEarlyAnswer(get('/me'))).toBeUndefined();
  });
});

describe('public/early-read.js', () => {
  const source = fs.readFileSync('public/early-read.js', 'utf8');
  /** The paths it asks for on a page, where `/me` is answered with this status. */
  async function asked(pathname: string, status = 200): Promise<string[]> {
    const paths: string[] = [];
    const context = {
      window: {},
      location: { pathname },
      Promise,
      performance,
      fetch: (path: string) => {
        paths.push(path.replace('/api/v1', ''));
        return answer({}, status);
      },
    };
    vm.runInNewContext(source, context);
    await new Promise((resolve) => setTimeout(resolve));
    return paths;
  }

  // Verifies: FR-APP-006
  it('asks for the lists of Home and Library once it knows that someone is signed in', async () => {
    const lists = ['/rooms', '/speaker-groups', '/speakers'];
    const first = ['/health/ready', '/me', '/playback/sessions'];
    expect(await asked('/rooms')).toEqual([...first, ...lists]);
    expect(await asked('/libraries')).toEqual([...first, ...lists, '/libraries']);
    expect(await asked('/profile')).toEqual(first);
    expect(await asked('/rooms', 401)).toEqual(['/health/ready', '/me']);
  });

  // Verifies: FR-AUTH-004
  it('asks for nobody on the pages of a visitor', async () => {
    expect(await asked('/signup')).toEqual(['/health/ready']);
    expect(await asked('/recover/link')).toEqual(['/health/ready']);
  });
});
