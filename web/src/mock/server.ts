import { setupServer, type SetupServer } from 'msw/node';
import { createMockHandlers, type MockHandlersOptions } from './handlers';
import type { MockScenarioName } from './scenarios';
import { createMockStore, type MockStore } from './store';
import { invalidRequestsAllowed } from './uncheckedRequests';

export interface MockServerSession {
  readonly server: SetupServer;
  readonly store: MockStore;
}

/**
 * Creates an MSW Node interception server and stateful MockStore for Vitest tests.
 * Call server.listen() / server.close() in test lifecycle hooks.
 */
export function createMockServer(
  initialScenario: MockScenarioName = 'user',
  options?: MockHandlersOptions,
): MockServerSession {
  const store = createMockStore(initialScenario);
  // Every request body is checked against the contract (the browser mock does not do this, see
  // `MockHandlersOptions.checkRequests`); a test that sends an invalid body on purpose opts out
  // with `allowInvalidRequests()`.
  const server = setupServer(
    ...createMockHandlers(store, { checkRequests: () => !invalidRequestsAllowed(), ...options }),
  );
  return { server, store };
}
