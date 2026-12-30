/** The files a page of the release bundle names, by address: a build with other content has other names. */
function builtFiles(page: Document): string[] {
  return [...page.querySelectorAll('script[src], link[rel="stylesheet"][href]')]
    .map((element) => element.getAttribute('src') ?? element.getAttribute('href') ?? '')
    .filter((address) => address.startsWith('/assets/'));
}

/**
 * The files of the page that the server gives out now, when this tab runs an older one; null when it is the same, or
 * when that cannot be told: the server does not answer, or this is the development server, which names no built files.
 */
export async function readNewerPage(signal: AbortSignal): Promise<string | null> {
  const own = builtFiles(document);
  if (own.length === 0) return null;
  try {
    const response = await fetch('/', { cache: 'no-store', signal });
    if (!response.ok) return null;
    const served = builtFiles(new DOMParser().parseFromString(await response.text(), 'text/html'));
    return served.some((address) => !own.includes(address)) ? served.join(' ') : null;
  } catch {
    return null;
  }
}
