import { createContext, useContext, useMemo, type ReactNode } from 'react';
import { callApi, noClient, type EntitySymbol, type SymbolBearer } from '../api';
import { useSession } from '../session/SessionContext';
import { useLiveRead } from '../hooks/useLiveRead';
import { useResource } from '../hooks/useResource';

const NO_PLACES: readonly string[] = [];

/** The IDs of the listed rooms and speaker groups, in ascending order; null until both lists were answered. */
const PlacesContext = createContext<readonly string[] | null>(NO_PLACES);

const NO_SYMBOLS: ReadonlyMap<string, EntitySymbol | null> = new Map();

/** The chosen symbol of each listed room and speaker group (ADR 0118), null where none is chosen. */
const SymbolContext = createContext<ReadonlyMap<string, EntitySymbol | null>>(NO_SYMBOLS);

interface Listed {
  readonly id: string;
  readonly symbol?: EntitySymbol | null;
}

/**
 * The rooms and speaker groups of the household: their IDs share the own colours of places out evenly
 * (theme/light), and their symbols belong to every surface that knows only an ID and a name. Reads
 * listRooms and listSpeakerGroups with the live-read pattern; a failed read leaves the colours of the
 * hash and the suggested symbols (colour is identity only, never state).
 */
export function HouseholdProvider({ children }: { readonly children: ReactNode }) {
  const { api } = useSession();

  const rooms = useResource<readonly Listed[]>(async (signal) => {
    if (!api) return noClient();
    const result = await callApi(() => api.client.GET('/rooms', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const groups = useResource<readonly Listed[]>(async (signal) => {
    if (!api) return noClient();
    const result = await callApi(() => api.client.GET('/speaker-groups', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });

  // Failures are silent: the shell's own reads show the connection state.
  useLiveRead({ resourceTypes: ['room'], read: rooms.refresh });
  useLiveRead({ resourceTypes: ['speakerGroup'], read: groups.refresh });

  const roomList = rooms.state.status === 'ready' ? rooms.state.data : null;
  const groupList = groups.state.status === 'ready' ? groups.state.data : null;
  // By value: a re-read that lists the same places changes nothing.
  const isRead = rooms.state.status !== 'loading' && groups.state.status !== 'loading';
  const key = [...(roomList ?? []), ...(groupList ?? [])].map(({ id }) => id).sort().join('\n');
  const places = useMemo(() => (key === '' ? NO_PLACES : key.split('\n')), [key]);

  // The symbols come with the same two reads: a session's origin and a room reference know only an ID and a name.
  const symbols = useMemo(() => {
    const listed = [...(roomList ?? []), ...(groupList ?? [])];
    return listed.length === 0 ? NO_SYMBOLS : new Map(listed.map((item) => [item.id, item.symbol ?? null]));
  }, [roomList, groupList]);

  return (
    <PlacesContext.Provider value={isRead ? places : null}>
      <SymbolContext.Provider value={symbols}>{children}</SymbolContext.Provider>
    </PlacesContext.Provider>
  );
}

/**
 * The IDs of the listed rooms and speaker groups; empty outside the provider. Null until both lists were
 * answered: colours shared out over the first list alone would change when the second one arrives.
 */
export function usePlaceIds(): readonly string[] | null {
  return useContext(PlacesContext);
}

/**
 * A room or speaker group known only by ID and name (a session's origin, a room reference) as
 * EntityIcon takes it (ADR 0118): the chosen symbol from the loaded room and group lists, so the
 * suggestion from the name until those lists are known. Undefined for any other origin kind.
 */
export function useOriginEntity(
  origin: { readonly kind: string; readonly id: string } | null | undefined,
  name: string,
): SymbolBearer | undefined {
  const symbols = useContext(SymbolContext);
  if (origin?.kind !== 'room' && origin?.kind !== 'speakerGroup') return undefined;
  return { name, symbol: symbols.get(origin.id) };
}
