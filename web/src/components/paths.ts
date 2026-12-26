/** Whether the path is one of these pages or a page below one. */
export function isWithin(path: string, ...pages: readonly string[]): boolean {
  return pages.some((page) => path === page || path.startsWith(`${page}/`));
}
