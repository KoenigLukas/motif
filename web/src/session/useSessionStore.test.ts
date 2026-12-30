import { act, renderHook } from '@testing-library/react';
import type { Location } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { Me } from '../api';
import { clearAllSessionData, setUser, useSessionStore } from './useSessionStore';

const user = (id: string) => ({ id, username: id, isAdmin: false }) as Me;

function openStore() {
  const location = { pathname: '/', search: '' } as Location;
  return renderHook(() =>
    useSessionStore({ apiClient: undefined, location, navigate: vi.fn(), readinessPollMs: undefined }),
  ).result;
}

describe('what a tab holds of its user (ADR 0170)', () => {
  // Verifies: FR-AUTH-005
  it('begins anew with another user, also for a read that was on its way', () => {
    const store = openStore();
    act(() => setUser(store.current.core, user('ann')));
    const ofAnn = store.current.state.held;
    ofAnn.list<string>('rooms').put('Kitchen');
    act(() => setUser(store.current.core, { ...user('ann'), isAdmin: true }));
    expect(store.current.state.held).toBe(ofAnn);
    expect(store.current.state.me?.isAdmin).toBe(true);

    act(() => setUser(store.current.core, user('ben')));
    ofAnn.list<string>('libraries').put('late answer');
    const ofBen = store.current.state.held;
    expect(ofBen).toBe(store.current.core.heldRef.current);
    expect(ofBen.list<string>('rooms').get()).toBeUndefined();
    expect(ofBen.list<string>('libraries').get()).toBeUndefined();
  });

  // Verifies: FR-AUTH-005
  it('holds nothing after the end of a session', () => {
    const store = openStore();
    act(() => setUser(store.current.core, user('ann')));
    store.current.state.held.list<string>('rooms').put('Kitchen');
    act(() => clearAllSessionData(store.current.core));
    expect(store.current.state.held.list<string>('rooms').get()).toBeUndefined();
    expect(store.current.state.me).toBeNull();
  });
});
