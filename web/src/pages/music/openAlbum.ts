import type { NavigateFunction } from 'react-router';
import { isCalm } from '../../hooks/useChosenInView';

/** What a pressed tile already knows of the album it opens; it travels with the way there (`location.state`). */
export interface AlbumAhead {
  readonly title: string;
  readonly cover: { readonly libraryId: string; readonly itemId: string };
}

const NAME = 'album-cover';
/** The page stands still while the cover is made ready; longer than this it does not wait. */
const WAIT_MS = 150;

/** The cover of the tile that was pressed, by mouse, finger or key. */
function pressedCover(): HTMLElement | null {
  const at = document.activeElement;
  const tile = at?.closest('[data-tile]') ?? at?.closest('[role="row"]')?.querySelector('[data-tile]');
  return tile?.querySelector<HTMLElement>('img[data-cover="image"]') ?? null;
}

/** Opens an album; the cover of its tile grows into the page where the browser can do that and motion is wanted. */
export function openAlbum(navigate: NavigateFunction, href: string, ahead: AlbumAhead): void {
  const go = (flushSync: boolean) => navigate(href, { state: { ahead }, flushSync });
  const tile = pressedCover();
  if (typeof document.startViewTransition !== 'function' || tile === null || isCalm()) {
    void go(false);
    return;
  }
  tile.style.viewTransitionName = NAME;
  let cover: HTMLImageElement | null = null;
  const { finished } = document.startViewTransition(async () => {
    tile.style.viewTransitionName = '';
    void go(true);
    cover = document.querySelector<HTMLImageElement>('main header img[data-cover="image"]');
    if (!cover) return;
    cover.style.viewTransitionName = NAME;
    cover.loading = 'eager';
    await Promise.race([cover.decode().catch(() => undefined), new Promise((resolve) => setTimeout(resolve, WAIT_MS))]);
  });
  void finished.catch(() => undefined).then(() => {
    if (cover) cover.style.viewTransitionName = '';
  });
}
