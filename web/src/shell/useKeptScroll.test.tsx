import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useRef } from 'react';
import { useLocation } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AS_LEFT, VisitProvider } from '../components';
import { TestRouter, testRouter } from '../test/router';
import { useKeptScroll } from './useKeptScroll';

/** How far the page can be scrolled: as far as its list is read. */
let room = 0;
let top = 0;
/** As a browser, which never leaves a page beyond its end. */
function reachesTo(end: number) {
  room = end;
  top = Math.min(top, end);
}

/** Put back by hand: two spies on one property leave the first behind for the next file. */
const real = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTop')!;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame', 'setTimeout', 'clearTimeout'] });
  top = 0;
  Object.defineProperty(Element.prototype, 'scrollTop', { configurable: true, get: () => top, set: (next: number) => { top = Math.min(next, room); } });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  Object.defineProperty(Element.prototype, 'scrollTop', real);
});

function Shell() {
  const shell = useRef<HTMLDivElement>(null);
  useKeptScroll(shell);
  return <div ref={shell}><main>{useLocation().pathname}</main></div>;
}

const main = () => screen.getByRole('main');
const frames = (ms = 400) => act(() => vi.advanceTimersByTime(ms));
function scrollTo(top: number) {
  main().scrollTop = top;
  fireEvent.scroll(main());
}
/** Another page, whose list is not read yet. */
async function go(to: string | number, options?: typeof AS_LEFT) {
  reachesTo(0);
  await act(() => (typeof to === 'number' ? testRouter().navigate(to) : testRouter().navigate(to, options)));
  fireEvent.scroll(main());
}

/** Home, scrolled to 700, then a room. */
async function openRoom() {
  reachesTo(2000);
  render(<TestRouter initialEntries={['/rooms']}><VisitProvider><Shell /></VisitProvider></TestRouter>);
  scrollTo(700);
  await go('/rooms/kitchen');
  frames();
}

describe('the place in a page (ADR 0172)', () => {
  // Verifies: FR-APP-002
  it.each([
    ['Back', () => go(-1), 700],
    ['the link up to it', () => go('/rooms', AS_LEFT), 700],
    ['a new visit', () => go('/rooms'), 0],
  ])('opens with %s where it belongs, also when the list comes later', async (_name, open, top) => {
    await openRoom();
    expect(main().scrollTop).toBe(0);
    await open();
    frames();
    reachesTo(2000);
    frames();
    expect(main().scrollTop).toBe(top);
  });

  // Verifies: FR-APP-002
  it('leaves the page to a reader who moves it while it is read', async () => {
    await openRoom();
    await go(-1);
    fireEvent.wheel(main());
    reachesTo(2000);
    scrollTo(120);
    frames();
    expect(main().scrollTop).toBe(120);
    await go('/speakers');
    await go(-1);
    reachesTo(2000);
    frames();
    expect(main().scrollTop).toBe(120);
  });

  // Verifies: FR-APP-002
  it('gives up on a list that has become too short', async () => {
    await openRoom();
    await go(-1);
    reachesTo(300);
    frames(11_000);
    reachesTo(2000);
    frames();
    expect(main().scrollTop).toBe(300);
  });
});
