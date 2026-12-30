import { createContext, useContext, type JSX, type ReactNode } from 'react';

type DivProps = JSX.IntrinsicElements['div'];

interface RowParts {
  readonly render: (item: never) => ReactNode;
  readonly attributes: ((item: never) => DivProps) | undefined;
}

// The render functions of the list around it; each list types its own items.
const RowContentContext = createContext<RowParts | null>(null);

export interface RowContentsProps<T extends object> {
  /** What a row shows. Called only for the rows in the page, again on every render of the list. */
  readonly render: (item: T) => ReactNode;
  /** What the element of a row says about itself, for a list whose rows are drawn by `RowElement`; called as `render`. */
  readonly attributes?: (item: T) => DivProps;
  readonly children: ReactNode;
}

/**
 * Around a long `GridList`: its rows show `<RowContent item={…} />`. React Aria builds the row of every item,
 * also of those outside the window, and keeps it as long as the item is the same object. With the content
 * here a row needs no `dependencies`, so a render of the page costs what is on screen, not the whole list.
 * What decides how a row is built (its class, whether a press does something) goes into a `listRow`.
 */
export function RowContents<T extends object>({ render, attributes, children }: RowContentsProps<T>) {
  return <RowContentContext.Provider value={{ render, attributes }}>{children}</RowContentContext.Provider>;
}

export function RowContent({ item }: { readonly item: object }) {
  return useContext(RowContentContext)?.render(item as never) ?? null;
}

/** The element of a row, for `render` of `GridListItem`: takes what the library filters, such as `aria-current`. */
export function RowElement({ item, ...props }: DivProps & { readonly item: object }) {
  return <div {...props} {...useContext(RowContentContext)?.attributes?.(item as never)} />;
}

/** An item in one state, for the `items` of a long `GridList`. */
export interface ListRow<T extends object> {
  readonly item: T;
  readonly state: number;
}

const rowsOf = new WeakMap<object, Map<number, ListRow<object>>>();

/** The row of an item in a state, the same object every time: another state of one song builds one row, not all. */
export function listRow<T extends object>(item: T, state: number): ListRow<T> {
  const states = rowsOf.get(item) ?? new Map<number, ListRow<object>>();
  rowsOf.set(item, states);
  const row = states.get(state) ?? { item, state };
  states.set(state, row);
  return row as ListRow<T>;
}
