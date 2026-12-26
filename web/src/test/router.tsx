/**
 * The test router of the web unit tests (FEAT-022): a memory data router, so pages that call
 * `useBlocker` (the leave guards) render in tests as they do under the app's browser data router.
 * `useBlocker` throws outside a data router, so every test render that can reach a guarded page
 * goes through `TestRouter` (or `renderMotifApp` in `./mockApp`).
 */
import { createContext, useContext, useState, type ReactNode } from 'react';
import { createMemoryRouter } from 'react-router';
import { RouterProvider } from 'react-router/dom';
import { RouteErrorScreen } from '../app/RouteErrorScreen';

type MemoryRouterOptions = NonNullable<Parameters<typeof createMemoryRouter>[1]>;

/** The memory data router `TestRouter` creates. */
export type TestDataRouter = ReturnType<typeof createMemoryRouter>;

/** The start entries of a test router, as `MemoryRouter`'s `initialEntries` took them. */
export type TestRouterEntries = MemoryRouterOptions['initialEntries'];

export interface TestRouterProps {
  /** The history entries to start with (`['/']` by default). */
  readonly initialEntries?: TestRouterEntries;
  readonly children?: ReactNode;
}

/**
 * The children are read through a context, not baked into the route, so a `rerender` with new
 * children updates them under the same router (and the same history).
 */
const TestRouterChildren = createContext<ReactNode>(null);

function RouterChildren() {
  return <>{useContext(TestRouterChildren)}</>;
}

let latestRouter: TestDataRouter | undefined;

/**
 * Renders `children` under a memory data router with one splat route, as `App` renders `MotifApp`
 * under its browser data router, with the same error element. A drop-in for `MemoryRouter` in tests: the children may hold
 * their own `<Routes>`.
 */
export function TestRouter({ initialEntries = ['/'], children }: TestRouterProps) {
  const [router] = useState(() => {
    const created = createMemoryRouter(
      [{ path: '*', element: <RouterChildren />, errorElement: <RouteErrorScreen /> }],
      { initialEntries },
    );
    latestRouter = created;
    return created;
  });
  return (
    <TestRouterChildren.Provider value={children}>
      <RouterProvider router={router} />
    </TestRouterChildren.Provider>
  );
}

/**
 * The router of the `TestRouter` rendered last, for history moves the user makes outside the page
 * (`testRouter().navigate(-1)` is the browser Back button).
 */
export function testRouter(): TestDataRouter {
  if (latestRouter === undefined) {
    throw new Error('testRouter() needs a rendered TestRouter');
  }
  return latestRouter;
}
