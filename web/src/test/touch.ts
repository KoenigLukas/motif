import { createEvent, fireEvent } from '@testing-library/react';

/**
 * Fires a touch event with the fingers that are down after it. JSDOM hands the page a plain array as
 * `touches`; browsers give a list with `item`.
 */
export function touch(
  element: Element,
  type: 'touchStart' | 'touchMove' | 'touchEnd',
  ...fingers: readonly { readonly x?: number; readonly y: number }[]
): void {
  const event = createEvent[type](element);
  const list = fingers.map(({ x = 100, y }, identifier) => ({ identifier, clientX: x, clientY: y }));
  Object.defineProperty(event, 'touches', { value: Object.assign(list, { item: (index: number) => list[index] ?? null }) });
  fireEvent(element, event);
}
