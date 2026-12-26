import { useCallback, useLayoutEffect, useState } from 'react';

/**
 * Moves focus after the next commit, once the element that should take it is rendered:
 * the first invalid field or the form-level alert after a submit (A15), or the password
 * field after invalid_credentials (sign-in.md E2).
 */
export function useFocusRequest(): (target: () => HTMLElement | null) => void {
  const [request, setRequest] = useState<{ readonly target: () => HTMLElement | null } | null>(
    null,
  );
  useLayoutEffect(() => {
    request?.target()?.focus();
  }, [request]);
  return useCallback((target: () => HTMLElement | null) => setRequest({ target }), []);
}
