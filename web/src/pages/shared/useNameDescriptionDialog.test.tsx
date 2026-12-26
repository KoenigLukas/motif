import { act, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ApiResult } from '../../api';
import { normalizeHttpError, type NormalizedApiError } from '../../errors';
import { EN } from '../../test/englishText';
import {
  mapFieldProblems,
  useNameDescriptionDialog,
  type NameDescriptionBody,
  type NameDescriptionDialogOptions,
  type NameDescriptionMessages,
} from './useNameDescriptionDialog';

const refreshMe = vi.fn(() => Promise.resolve());
vi.mock('../../session/SessionContext', () => ({ useSession: () => ({ refreshMe }) }));

const LIMITS = { nameMax: 10, descriptionMax: 20 };
const MESSAGES: NameDescriptionMessages = {
  nameEmpty: 'rooms.form.nameEmpty',
  nameTooLong: 'rooms.form.tooLong',
  descriptionTooLong: 'rooms.form.tooLong',
  nameTaken: 'rooms.form.nameTaken',
};

function failure(status: number, code: string, fields?: { field: string; problem: string }[]) {
  return normalizeHttpError({
    status,
    body: { error: { code, message: 'x', ...(fields ? { details: { fields } } : {}) } },
  });
}

const ok = (): ApiResult<string> => ({ ok: true, data: 'saved', status: 200 });
const fail = (error: NormalizedApiError): ApiResult<string> => ({ ok: false, error });

function setup(
  initialProps: Partial<NameDescriptionDialogOptions<string, NameDescriptionBody>> = {},
  result: ApiResult<string> = ok(),
) {
  const mocks = {
    update: vi.fn<(body: NameDescriptionBody) => Promise<ApiResult<string>>>(() =>
      Promise.resolve(result),
    ),
    onSaved: vi.fn<(saved: string, changed: { name: boolean }) => void>(),
    onClose: vi.fn<() => void>(),
    onGone: vi.fn<() => void>(),
    onForbidden: vi.fn<() => void>(),
  };
  const view = renderHook(
    (props: Partial<NameDescriptionDialogOptions<string, NameDescriptionBody>>) =>
      useNameDescriptionDialog<string, NameDescriptionBody>({
        isOpen: true,
        initial: { name: 'Patio', description: 'Outside' },
        mode: 'update',
        limits: LIMITS,
        messages: MESSAGES,
        update: mocks.update,
        onSaved: mocks.onSaved,
        onClose: mocks.onClose,
        onGone: mocks.onGone,
        onForbidden: mocks.onForbidden,
        ...props,
      }),
    { initialProps },
  );
  return { ...mocks, ...view };
}

afterEach(() => {
  refreshMe.mockClear();
  document.body.replaceChildren();
});

describe('useNameDescriptionDialog', () => {

  // Verifies: FR-ROOM-002 (invalid names are refused before anything is sent)
  it('refuses an empty name, a long name and a long description without a request', async () => {
    const view = setup();
    const input = document.body.appendChild(document.createElement('input'));
    view.result.current.nameRef.current = input;
    act(() => view.result.current.setName('   '));
    await act(() => view.result.current.submit());
    expect(view.result.current.fieldErrors).toEqual({ name: EN.formatMessage({ id: 'rooms.form.nameEmpty' }) });
    expect(document.activeElement).toBe(input);

    act(() => view.result.current.setName('12345678901'));
    act(() => view.result.current.setDescription('x'.repeat(21)));
    await act(() => view.result.current.submit());
    expect(view.result.current.fieldErrors).toEqual({
      name: EN.formatMessage({ id: 'rooms.form.tooLong' }, { max: 10 }),
      description: EN.formatMessage({ id: 'rooms.form.tooLong' }, { max: 20 }),
    });
    expect(view.update).not.toHaveBeenCalled();
  });

  // Verifies: BUG-024 (L-01)
  it('counts code points: an emoji name and description at the limit are sent, one over is refused', async () => {
    const emoji = '\u{1F3B5}';
    const view = setup();
    act(() => view.result.current.setName(emoji.repeat(10)));
    act(() => view.result.current.setDescription(emoji.repeat(20)));
    await act(() => view.result.current.submit());
    expect(view.result.current.fieldErrors).toEqual({});
    expect(view.update).toHaveBeenCalledTimes(1);

    act(() => view.result.current.setName(emoji.repeat(11)));
    act(() => view.result.current.setDescription(emoji.repeat(21)));
    await act(() => view.result.current.submit());
    expect(Object.keys(view.result.current.fieldErrors).sort()).toEqual(['description', 'name']);
    expect(view.update).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-ROOM-002 (only the changed fields are sent)
  it('sends the changed fields of an update only, and null for a cleared description', async () => {
    const view = setup();
    act(() => view.result.current.setName('  Terrace '));
    await act(() => view.result.current.submit());
    expect(view.update).toHaveBeenLastCalledWith({ name: 'Terrace' });
    expect(view.onSaved).toHaveBeenCalledWith('saved', { name: true });

    act(() => view.result.current.setName('Patio'));
    act(() => view.result.current.setDescription('  '));
    await act(() => view.result.current.submit());
    expect(view.update).toHaveBeenLastCalledWith({ description: null });
    expect(view.onSaved).toHaveBeenLastCalledWith('saved', { name: false });
  });

  // Verifies: FR-ROOM-002, FR-GRP-002, DR-ROOM-001 (a create sends a chosen symbol only; an update a changed one, null to go back)
  it('sends the symbol of a create only when chosen and of an update only when changed', async () => {
    const create = setup({ mode: 'create', initial: { name: '', description: '', symbol: null } });
    act(() => create.result.current.setName('Garden'));
    await act(() => create.result.current.submit());
    expect(create.update).toHaveBeenLastCalledWith({ name: 'Garden' });
    act(() => create.result.current.setSymbol('sun'));
    await act(() => create.result.current.submit());
    expect(create.update).toHaveBeenLastCalledWith({ name: 'Garden', symbol: 'sun' });

    const edit = setup({ initial: { name: 'Patio', description: 'Outside', symbol: 'sun' } });
    act(() => edit.result.current.setName('Terrace'));
    await act(() => edit.result.current.submit());
    expect(edit.update).toHaveBeenLastCalledWith({ name: 'Terrace' });
    act(() => edit.result.current.setName('Patio'));
    act(() => edit.result.current.setSymbol(null));
    await act(() => edit.result.current.submit());
    expect(edit.update).toHaveBeenLastCalledWith({ symbol: null });
    act(() => edit.result.current.setSymbol('plant'));
    await act(() => edit.result.current.submit());
    expect(edit.update).toHaveBeenLastCalledWith({ symbol: 'plant' });
  });

  it('measures "changed" against the opened values or against the live item', async () => {
    const opened = setup({ compareWith: 'opened' });
    opened.rerender({ compareWith: 'opened', initial: { name: 'Terrace', description: 'Outside' } });
    await act(() => opened.result.current.submit());
    // The typed name is still "Patio", the one the dialog opened with: nothing changed.
    expect(opened.update).not.toHaveBeenCalled();
    expect(opened.onClose).toHaveBeenCalled();

    const live = setup({ compareWith: 'live' });
    live.rerender({ compareWith: 'live', initial: { name: 'Terrace', description: 'Outside' } });
    await act(() => live.result.current.submit());
    expect(live.update).toHaveBeenLastCalledWith({ name: 'Patio' });
  });

  // Verifies: FR-ROOM-002, DR-ROOM-001, DR-GRP-001 (server problems on the name, the description and the symbol)
  it('maps the validation_failed problems of /name, /description and /symbol', async () => {
    const view = setup(
      {},
      fail(
        failure(400, 'validation_failed', [
          { field: '/name', problem: 'too_long' },
          { field: '/description', problem: 'too_long' },
        ]),
      ),
    );
    act(() => view.result.current.setName('Kitchen'));
    await act(() => view.result.current.submit());
    expect(view.result.current.fieldErrors).toEqual({
      name: EN.formatMessage({ id: 'rooms.form.tooLong' }, { max: 10 }),
      description: EN.formatMessage({ id: 'rooms.form.tooLong' }, { max: 20 }),
    });
    expect(view.result.current.formError).toBeNull();

    // A refused symbol is shown at the picker before the dialog's own handling; a new choice clears it.
    const onFailure = vi.fn(() => true);
    const symbol = setup(
      { onFailure, initial: { name: 'Patio', description: '', symbol: null } },
      fail(failure(400, 'validation_failed', [{ field: '/symbol', problem: 'unknown_value' }])),
    );
    act(() => symbol.result.current.setSymbol('sun'));
    await act(() => symbol.result.current.submit());
    expect(symbol.result.current.fieldErrors).toEqual({ symbol: "This symbol isn't available. Choose another one." });
    expect(onFailure).not.toHaveBeenCalled();
    expect(symbol.result.current.formError).toBeNull();
    act(() => symbol.result.current.setSymbol('plant'));
    expect(symbol.result.current.fieldErrors.symbol).toBeUndefined();
  });

  // Verifies: FR-ROOM-005 (a refusal re-reads Me and shows the error)
  it('re-reads Me on forbidden, calls onForbidden and keeps the error in the dialog', async () => {
    const view = setup({}, fail(failure(403, 'forbidden')));
    act(() => view.result.current.setName('Kitchen'));
    await act(() => view.result.current.submit());
    expect(refreshMe).toHaveBeenCalledOnce();
    expect(view.onForbidden).toHaveBeenCalledOnce();
    expect(view.result.current.formError?.message).toBeTruthy();
  });

  it('lets onFailure handle an unmapped failure first', async () => {
    const handled = vi.fn(() => true);
    const view = setup({ onFailure: handled }, fail(failure(400, 'validation_failed')));
    act(() => view.result.current.setName('Kitchen'));
    await act(() => view.result.current.submit());
    expect(handled).toHaveBeenCalledOnce();
    expect(view.result.current.formError).toBeNull();
  });

  it('runs checkMore on every submit and stops when it reports a problem', async () => {
    const checkMore = vi.fn(() => true);
    const view = setup({ checkMore });
    act(() => view.result.current.setName('Kitchen'));
    await act(() => view.result.current.submit());
    expect(checkMore).toHaveBeenCalledOnce();
    expect(view.update).not.toHaveBeenCalled();
  });
});

describe('mapFieldProblems', () => {
  const fields = { '/name': 'name', '/description': 'description' } as const;
  const text = (key: string, problem: string) => `${key}:${problem}`;

  it('maps the named fields and ignores the others', () => {
    const error = failure(400, 'validation_failed', [
      { field: '/name', problem: 'too_long' },
      { field: '/other', problem: 'required' },
    ]);
    expect(mapFieldProblems(error, fields, text)).toEqual({ name: 'name:too_long' });
  });

  it('is null for another error code, for no fields and for fields it does not name', () => {
    expect(mapFieldProblems(failure(409, 'name_taken'), fields, text)).toBeNull();
    expect(mapFieldProblems(failure(400, 'validation_failed'), fields, text)).toBeNull();
    expect(
      mapFieldProblems(failure(400, 'validation_failed', [{ field: '/toString', problem: 'x' }]), fields, text),
    ).toBeNull();
  });
});
