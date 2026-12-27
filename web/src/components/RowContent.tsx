import { createContext, useContext, type ReactNode } from 'react';

// The render function of the list around it; each list types its own items.
const RowContentContext = createContext<((item: never) => ReactNode) | null>(null);

export interface RowContentsProps<T extends object> {
  /** What a row shows. Called only for the rows in the page, again on every render of the list. */
  readonly render: (item: T) => ReactNode;
  readonly children: ReactNode;
}

/**
 * Around a long `GridList`: its rows show `<RowContent item={…} />`. React Aria builds the row of every item,
 * also of those outside the window, and keeps it as long as the item is the same object. With the content
 * here a row needs no `dependencies`, so a render of the page costs what is on screen, not the whole list.
 */
export function RowContents<T extends object>({ render, children }: RowContentsProps<T>) {
  return <RowContentContext.Provider value={render}>{children}</RowContentContext.Provider>;
}

export function RowContent({ item }: { readonly item: object }) {
  return useContext(RowContentContext)?.(item as never) ?? null;
}
