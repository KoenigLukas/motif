import { useCallback, useContext, useEffect, useRef } from 'react';
import type { ApiResult } from '../../api';
import { useLiveRead } from '../../hooks/useLiveRead';
import { type Resource, useResource } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import { MusicChangesContext } from './musicContext';

/** So many entries come with the first answer, and with each one after it. */
const FIRST = 100;
const MORE = 500;
/** So many parts are read side by side. */
const ATONCE = 4;

/**
 * One view of the music. It shows what it last had at once and reads anew; again after a change to a library, and after
 * one the reader made here. Give the component another `key` for another view.
 */
export function useMusicRead<T>(key: string, load: (signal: AbortSignal) => Promise<ApiResult<T>>): Resource<T> {
  const { held } = useSession();
  const resource = useResource<T>(load, held.music<T>(key));
  const { refresh } = resource;
  useLiveRead({ resourceTypes: ['library', 'rights'], read: refresh });
  const changes = useContext(MusicChangesContext);
  const seen = useRef(changes);
  useEffect(() => {
    if (seen.current === changes) return;
    seen.current = changes;
    void refresh();
  }, [changes, refresh]);
  return resource;
}

export interface Page<T> {
  readonly items: readonly T[];
  readonly total: number;
}

export interface MusicPages<P extends Page<unknown>> extends Resource<P> {
  /** Reads the next entries; nothing while it reads or when all are there. */
  readonly more: () => void;
  /** Reads until so many are there; the same as `more` otherwise. */
  readonly reach: (count: number) => void;
  /** Reads the whole list, also what is not shown yet. */
  readonly all: () => Promise<ApiResult<P['items']>>;
}

/** A long list, read in parts as the reader comes near its end. */
export function useMusicPages<T, P extends Page<T>>(
  key: string,
  read: (page: { readonly limit: number; readonly offset: number }, signal?: AbortSignal) => Promise<ApiResult<P>>,
): MusicPages<P> {
  const { held } = useSession();
  const count = useRef(held.music<P>(key).get()?.items.length ?? 0);
  const resource = useMusicRead<P>(key, async (signal) => {
    const first = await read({ limit: count.current > FIRST ? MORE : FIRST, offset: 0 }, signal);
    if (!first.ok) return first;
    let { data } = first;
    // As far as the reader had come, so the list keeps its place.
    while (data.items.length < Math.min(count.current, data.total)) {
      const next = await read({ limit: MORE, offset: data.items.length }, signal);
      if (!next.ok || next.data.items.length === 0) break;
      data = { ...data, items: [...data.items, ...next.data.items] };
    }
    count.current = data.items.length;
    return { ...first, data };
  });
  const { state, setData } = resource;
  const isReading = useRef(false);
  const wanted = useRef(0);
  const reach = useCallback((least: number) => {
    if (state.status !== 'ready') return;
    const { data } = state;
    const from = data.items.length;
    const to = Math.min(least, data.total);
    if (from >= to) return;
    wanted.current = to;
    if (isReading.current) return;
    isReading.current = true;
    // A jump far down reads several parts at once, but leaves the server some air.
    const offsets = Array.from({ length: Math.min(ATONCE, Math.ceil((to - from) / MORE)) }, (_, part) => from + part * MORE);
    void Promise.all(offsets.map((offset) => read({ limit: MORE, offset }))).then((parts) => {
      isReading.current = false;
      const items = [...data.items];
      for (const part of parts) {
        if (!part.ok || part.data.items.length === 0) break;
        items.push(...part.data.items);
      }
      if (items.length === from) {
        wanted.current = 0;
        return;
      }
      count.current = items.length;
      setData({ ...data, items });
    });
  }, [state, read, setData]);
  // The rest of a jump, once a part of it is drawn.
  useEffect(() => reach(wanted.current), [reach]);
  const more = useCallback(() => {
    if (state.status === 'ready') reach(state.data.items.length + 1);
  }, [state, reach]);
  const all = useCallback(async (): Promise<ApiResult<readonly T[]>> => {
    const items: T[] = [];
    for (;;) {
      const part = await read({ limit: MORE, offset: items.length });
      if (!part.ok) return part;
      items.push(...part.data.items);
      if (part.data.items.length === 0 || items.length >= part.data.total) return { ...part, data: items };
    }
  }, [read]);
  return { ...resource, more, reach, all };
}
