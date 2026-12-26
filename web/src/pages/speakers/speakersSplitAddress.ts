import { matchesMedia } from '../../hooks/useMediaQuery';

/** The width from which the list and the chosen speaker stand side by side (SK-32); the same in SpeakersSplitPage.module.css. */
export const SPLIT_QUERY = '(min-width: 1280px)';

/** Whether the address belongs to the one page that holds the list and the chosen speaker, at the width of now. */
export function isInSpeakersSplit(pathname: string): boolean {
  return /^\/speakers(\/[^/]+(\/play)?)?\/?$/.test(pathname) && matchesMedia(SPLIT_QUERY);
}
