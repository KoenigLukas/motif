import { readNewerPage } from '../api';

const ASK_MS = 5000;

/**
 * Loads a part of the interface that has a file of its own (ADR 0184). A build has only its own files, so a tab that
 * was open during an update cannot load a part it had not used yet (BUG-189): then the address is loaded anew, with
 * the program of the new version. Unsaved input asks first, as for every reload. Any other failure is passed on.
 */
export async function loadLater<T>(load: () => Promise<T>): Promise<T> {
  try {
    return await load();
  } catch (error) {
    if ((await readNewerPage(AbortSignal.timeout(ASK_MS))) === null) throw error;
    window.location.reload();
    // What is on the screen stays until the new page is there.
    return new Promise<T>(() => undefined);
  }
}
