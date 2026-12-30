import { describe, expect, it } from 'vitest';
import type { LibraryFolder, Queue } from '../api';
import { createHeldAnswers } from './heldAnswers';

const song = (id: string, title: string) => ({ itemId: id, name: `${id}.flac`, type: 'file' as const, title });
const folder = (...entries: ReturnType<typeof song>[]): LibraryFolder => ({
  libraryId: 'music', folderId: null, order: 'name', sort: 'default', entries,
});

describe('createHeldAnswers', () => {
  // Verifies: FR-APP-006
  it('keeps every row that says the same, also one that moved, so a list draws only what changed', () => {
    const { folders } = createHeldAnswers();
    const first = folders.put('music', folder(song('a', 'One'), song('b', 'Two'), song('c', 'Three')));
    expect(folders.put('music', folder(song('a', 'One'), song('b', 'Two'), song('c', 'Three')))).toBe(first);

    const next = folders.put('music', folder(song('c', 'Three'), song('a', 'One'), song('b', 'Second'), song('d', 'Four')));
    expect(next.entries.map(({ title }) => title)).toEqual(['Three', 'One', 'Second', 'Four']);
    expect(next.entries[0]).toBe(first.entries[2]);
    expect(next.entries[1]).toBe(first.entries[0]);
    expect(first.entries).not.toContain(next.entries[2]);
    expect(folders.get('music')).toBe(next);
  });

  // Verifies: FR-APP-006
  it('takes what is new beside the rows, and a field that is gone', () => {
    const { folders } = createHeldAnswers();
    const first = folders.put('music', { ...folder(song('a', 'One')), coversIncomplete: true });
    const next = folders.put('music', folder(song('a', 'One')));
    expect(next.coversIncomplete).toBeUndefined();
    expect(next.entries).toBe(first.entries);
  });

  // Verifies: FR-APP-006
  it('keeps the answers used last and forgets a refused one', () => {
    const { queues } = createHeldAnswers();
    const queue = (sessionId: string) => ({ sessionId, items: [] }) as unknown as Queue;
    for (const id of ['a', 'b', 'c']) queues.put(id, queue(id));
    expect(queues.get('a')).toBeDefined();
    queues.put('d', queue('d'));
    expect(['a', 'b', 'c', 'd'].filter((id) => queues.get(id) !== undefined)).toEqual(['a', 'c', 'd']);
    queues.drop('c');
    expect(queues.get('c')).toBeUndefined();
  });

  // Verifies: FR-APP-006
  it('tells two lists with names in a map apart', () => {
    const places = createHeldAnswers().list<{ readonly names: ReadonlyMap<string, string> }>('places');
    const first = places.put({ names: new Map([['s1', 'Kitchen']]) });
    expect(places.put({ names: new Map([['s1', 'Kitchen']]) })).toBe(first);
    const renamed = { names: new Map([['s1', 'Studio']]) };
    expect(places.put(renamed)).toBe(renamed);
    expect(places.get()).toBe(renamed);
  });
});
