import { useEffect, useState } from 'react';

/** The setup page of the server, on which a device learns to trust motif (ADR 0149). */
export const SETUP_PATH = '/trust';

const CERTIFICATE_PATH = '/trust/motif.crt';

const HOME_NAME = /^(?:.+\.)?(?:local|localhost|home\.arpa|internal|lan|home)$/;
const HOME_IPV4 = /^(?:10|127|192\.168|169\.254|172\.(?:1[6-9]|2\d|3[01]))\.[\d.]+$/;
const HOME_IPV6 = /^\[(?:::1|f[cd][\da-f]{2}:.*|fe[89ab][\da-f]:.*)\]$/;

/** Whether motif's own certificate may name the host (ADR 0149 point 2). Elsewhere the warning stays. */
export function isHomeHost(hostname: string): boolean {
  return [HOME_NAME, HOME_IPV4, HOME_IPV6].some((home) => home.test(hostname));
}

/**
 * Whether trusting motif removes the warning of the address that the page was opened with. A server with a
 * certificate from elsewhere has no setup page; the app answers there with its own page, so the type decides.
 */
export function useSetupPage(): boolean {
  const [exists, setExists] = useState(false);
  useEffect(() => {
    const { hostname, origin } = window.location;
    if (!isHomeHost(hostname)) {
      return;
    }
    const abort = new AbortController();
    fetch(new URL(CERTIFICATE_PATH, origin), { method: 'HEAD', signal: abort.signal }).then(
      (response) => {
        if (!abort.signal.aborted) {
          setExists(response.ok && response.headers.get('Content-Type') === 'application/x-x509-ca-cert');
        }
      },
      () => undefined, // Unknown is shown like absent.
    );
    return () => abort.abort();
  }, []);
  return exists;
}
