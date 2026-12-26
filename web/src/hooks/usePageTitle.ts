import { useEffect } from 'react';

/**
 * Sets the document title while a page (or one of its states) is shown. The shell sets the
 * default title of each route; a page overrides it for its own states ("Page not found", the
 * name of the loaded item). `null` leaves the title as it is.
 */
export function usePageTitle(title: string | null): void {
  useEffect(() => {
    if (title !== null) {
      document.title = title;
    }
  }, [title]);
}
