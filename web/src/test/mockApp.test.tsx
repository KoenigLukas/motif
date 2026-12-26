import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { latestLocation, renderMotifApp, setupUser, mockServerLifecycle, WAIT } from './mockApp';

let listenCalls = 0;
let afterEachRuns = 0;
const { server, store, controls } = mockServerLifecycle('rooms', {
  beforeAll: () => {
    listenCalls += 1;
  },
  afterEach: () => {
    afterEachRuns += 1;
  },
});

// Verifies: FEAT-067 (the harness replaces the per-file lifecycle copies)
describe('the mock-app test harness', () => {
  it('listens once before the tests and starts on the scenario', () => {
    expect(listenCalls).toBe(1);
    expect(server.listHandlers().length).toBeGreaterThan(0);
    expect(controls.getScenario()).toBe('rooms');
    store.reset('signed-out');
    expect(controls.getScenario()).toBe('signed-out');
  });

  it('runs the afterEach callback and resets the store between tests', () => {
    expect(afterEachRuns).toBe(1);
    expect(controls.getScenario()).toBe('rooms');
  });

  it('renders the app at a path with the location tracked', async () => {
    renderMotifApp('/rooms', { track: true });
    expect(await screen.findByRole('heading', { level: 1, name: 'Home', hidden: true }, WAIT)).toBeInTheDocument();
    expect(latestLocation().pathname).toBe('/rooms');
  });

  it('resets to a scenario when asked, renders in German and sets up a user', async () => {
    store.reset('signed-out');
    renderMotifApp('/rooms', { scenario: 'rooms', locale: 'de' });
    expect(controls.getScenario()).toBe('rooms');
    expect(await screen.findByRole('heading', { level: 1, name: 'Start', hidden: true }, WAIT)).toBeInTheDocument();
    expect(setupUser()).toBeDefined();
  });
});
