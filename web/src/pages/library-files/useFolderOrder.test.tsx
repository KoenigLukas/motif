import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { localeWrapper } from '../../test/testingLibrary';
import { useFolderOrder } from './useFolderOrder';
import type { LibraryEntry, LibraryFolder } from '../../api';

const session = vi.hoisted(() => ({ api: null as unknown }));
vi.mock('../../session/SessionContext', () => ({ useSession: () => ({ api: session.api }) }));

const Wrapper = localeWrapper('en') as (props: { children: ReactNode }) => ReactNode;
const entries = [{ type: 'file', itemId: 'a', name: 'A' }, { type: 'file', itemId: 'b', name: 'B' }] as LibraryEntry[];
const folder = { id: null, entries } as unknown as LibraryFolder;
const options: Parameters<typeof useFolderOrder>[0] = { libraryId: 'lib', folderId: null, sort: 'default', folder, replace: vi.fn(), onReload: vi.fn() };

describe('FEAT-021.15a useFolderOrder guards', () => {
  // Verifies: FR-AUDIO-020 (reset without a session says the generic connection text)
  it('reset without an api answers with the connection text, not a rights text', async () => {
    session.api = null;
    const { result } = renderHook(() => useFolderOrder(options), { wrapper: Wrapper });
    let failure: Awaited<ReturnType<typeof result.current.reset>> = null;
    await act(async () => {
      failure = await result.current.reset();
    });
    expect(failure).not.toBeNull();
    expect(JSON.stringify(failure)).not.toMatch(/permission|allowed|read-only/i);
  });

  // Verifies: FR-AUDIO-020 (reset checks the saving guard)
  it('reset while a move is in flight is refused without a request', async () => {
    const put = vi.fn(() => new Promise<never>(() => undefined));
    session.api = { client: { PUT: put } };
    const { result } = renderHook(() => useFolderOrder(options), { wrapper: Wrapper });
    act(() => {
      void result.current.save([...entries].reverse(), vi.fn());
    });
    expect(put).toHaveBeenCalledTimes(1);
    expect(result.current.isSaving).toBe(true);
    let failure: Awaited<ReturnType<typeof result.current.reset>> = null;
    await act(async () => {
      failure = await result.current.reset();
    });
    expect(failure).toEqual({ message: 'The folder is still being saved. Try again in a moment.' });
    expect(put).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-AUDIO-020, FR-APP-006 (ADR 0145: the order shows at once; of the moves during a save only the last goes out)
  it('shows each move at once and sends the newest order after the running save', async () => {
    const three = [...entries, { type: 'file', itemId: 'c', name: 'C' }] as LibraryEntry[];
    const read = { ...folder, sort: 'default', entries: three } as LibraryFolder;
    const inOrder = (ids: string) => [...ids].map((id) => three.find((entry) => entry.itemId === id)!);
    const answers: ((ok: boolean) => void)[] = [];
    const put = vi.fn(
      (_path: string, { body }: { body: { itemIds: string[] } }) =>
        new Promise((resolve) => {
          answers.push((ok) =>
            resolve(
              ok
                ? { data: { ...read, entries: inOrder(body.itemIds.join('')) }, response: new Response(null, { status: 200 }) }
                : { error: { error: { code: 'internal_error', message: 'Broken.' } }, response: new Response(null, { status: 500 }) },
            ),
          );
        }),
    );
    session.api = { client: { PUT: put } };
    const { result } = renderHook(() => useFolderOrder({ ...options, folder: read }), { wrapper: Wrapper });
    const shown = () => result.current.folder?.entries.map((entry) => entry.itemId).join('');
    act(() => void result.current.save(inOrder('bac'), vi.fn()));
    expect(shown()).toBe('bac');
    act(() => void result.current.save(inOrder('bca'), vi.fn()));
    act(() => void result.current.save(inOrder('cba'), vi.fn()));
    expect(shown()).toBe('cba');
    expect(put).toHaveBeenCalledTimes(1);
    await act(async () => answers[0]!(true));
    expect(shown()).toBe('cba');
    expect(put.mock.calls.map(([, { body }]) => body.itemIds.join(''))).toEqual(['bac', 'cba']);
    // Refused: what was read shows again.
    await act(async () => answers[1]!(false));
    expect(shown()).toBe('abc');
    expect(result.current.isSaving).toBe(false);
    expect(result.current.error).not.toBeNull();
  });

  // Verifies: FR-AUDIO-020, FR-APP-006 (ADR 0145: a save goes on when the reader turns to another folder or sort)
  it('tells a late refusal outside its folder and leaves the rows of another sort alone', async () => {
    const answers: ((value: unknown) => void)[] = [];
    session.api = { client: { PUT: () => new Promise((resolve) => answers.push(resolve)) } };
    const replace = vi.fn();
    const read = { ...folder, sort: 'default' } as LibraryFolder;
    const { result, rerender } = renderHook((props: Parameters<typeof useFolderOrder>[0]) => useFolderOrder(props), {
      wrapper: Wrapper,
      initialProps: { ...options, replace, folder: read },
    });
    const onLateFailure = vi.fn();
    act(() => void result.current.save([...entries].reverse(), onLateFailure));
    const byName = { ...read, sort: 'name' } as LibraryFolder;
    rerender({ ...options, replace, sort: 'name', folder: byName });
    expect(result.current.folder).toBe(byName);
    await act(async () => answers[0]!({ data: read, response: new Response(null, { status: 200 }) }));
    expect(replace).not.toHaveBeenCalled();

    rerender({ ...options, replace, folder: read });
    act(() => void result.current.save([...entries].reverse(), onLateFailure));
    rerender({ ...options, replace, folderId: 'other', folder: read });
    await act(async () => answers[1]!({ error: { error: { code: 'internal_error', message: 'Broken.' } }, response: new Response(null, { status: 500 }) }));
    expect(onLateFailure).toHaveBeenCalledTimes(1);
    expect(result.current.error).toBeNull();
  });
});
