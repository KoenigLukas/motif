/**
 * The session is one for all tabs of the browser, and so are its cookies. The server takes each refresh credential
 * once and ends the session when it comes a second time (FR-AUTH-004), so the tabs renew one after the other, and
 * each knows when another one did (ADR 0173).
 */
const LOCK = 'motif.session.renewal';
/** When a tab last renewed the session: a time, never a credential. */
const RENEWED_KEY = 'motif.session.renewed.v1';
/** When the renewal under way began, for the tabs that wait for it. */
const STARTED_KEY = 'motif.session.renewing.v1';
/** So long a tab waits for the renewal of another one. Then its request fails as without an answer. */
const LOCK_WAIT_MS = 10_000;
/**
 * No renewal takes longer: the server gives up an answer after two minutes. A tab put to sleep in the middle of one
 * holds nobody up after that.
 */
const RENEWAL_LIMIT_MS = 130_000;

let ownRenewal = 0;

export function noteRenewal(): void {
  ownRenewal = Date.now();
  try {
    window.localStorage.setItem(RENEWED_KEY, String(ownRenewal));
  } catch {
    /* without storage the other tabs renew once more, which does no harm */
  }
}

/** Whether the session was renewed after a request was sent at `time`: its 401 then speaks of the credential before. */
export function isRenewedSince(time: number): boolean {
  let last = ownRenewal;
  try {
    last = Math.max(last, Number(window.localStorage.getItem(RENEWED_KEY)));
  } catch {
    /* this tab's own renewal counts */
  }
  // A time to come is from before the clock was set back.
  return last >= time && last <= Date.now();
}

/** Whether another tab may still have a renewal under way, which has sent the credential this tab would send. */
function mayBeUnderWay(): boolean {
  try {
    const age = Date.now() - Number(window.localStorage.getItem(STARTED_KEY));
    return age >= 0 && age < RENEWAL_LIMIT_MS;
  } catch {
    return true;
  }
}

function noteStart(time: number | null): void {
  try {
    if (time === null) window.localStorage.removeItem(STARTED_KEY);
    else window.localStorage.setItem(STARTED_KEY, String(time));
  } catch {
    /* without storage a waiting tab cannot tell how long this one takes */
  }
}

/**
 * Runs `task` while no other tab renews the session. Rejects when another tab does so for too long: a second renewal
 * would send the credential that is already used, and end the session.
 */
export async function aloneAmongTabs<T>(task: () => Promise<T>): Promise<T> {
  // Only a secure page has locks.
  const locks = (navigator as Partial<Navigator>).locks;
  if (!locks) return task();
  const run = async (): Promise<T> => {
    noteStart(Date.now());
    try {
      return await task();
    } finally {
      noteStart(null);
    }
  };
  let isRunning = false;
  try {
    return await locks.request(LOCK, { signal: AbortSignal.timeout(LOCK_WAIT_MS) }, () => {
      isRunning = true;
      return run();
    });
  } catch (error) {
    if (isRunning || mayBeUnderWay()) throw error;
    return run();
  }
}
