import { act, render, renderHook, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { normalizeNetworkError } from '../../errors';
import { useAccountForm } from './useAccountForm';

type Field = 'a' | 'b' | 'c';
const ORDER: readonly Field[] = ['a', 'b', 'c'];

function setup() {
  return renderHook(() => { const [refs, form] = useAccountForm(ORDER); return { ...form, refs }; });
}

describe('useAccountForm (FEAT-072)', () => {
  it('starts empty and sets a value', () => {
    const { result } = setup();
    expect(result.current.values).toEqual({ a: '', b: '', c: '' });
    act(() => result.current.setValue('a', 'x'));
    expect(result.current.values.a).toBe('x');
  });

  it('merges client and server problems, counts them in field order and drops a field on edit', () => {
    const { result } = setup();
    act(() => result.current.showServerErrors({ errors: { b: 'taken' }, details: 'd' }, 'alert'));
    let p = result.current.problems({ c: 'client' });
    expect(p.shown).toEqual({ c: 'client', b: 'taken' });
    expect(p.count).toBe(2);
    expect(p.showSummary).toBe(true);
    expect(result.current.firstProblem(p.shown)).toBe('b');

    act(() => result.current.setValue('a', 'x'));
    expect(result.current.server).not.toBeNull();
    act(() => result.current.setValue('b', 'y'));
    expect(result.current.server).toBeNull();
    p = result.current.problems({});
    expect(p.count).toBe(0);
    expect(p.showSummary).toBe(false);
  });

  it('rejectInvalid marks the form attempted; beginSend clears secrets and touched state', () => {
    const { result } = setup();
    act(() => {
      result.current.setValue('a', 'name');
      result.current.setValue('b', 'secret');
      result.current.touch('a');
      result.current.touch('b');
      result.current.rejectInvalid('b');
    });
    expect(result.current.attempted).toBe(true);
    expect(result.current.touched).toEqual({ a: true, b: true });

    act(() => result.current.beginSend(['b'], ['b']));
    expect(result.current.values).toEqual({ a: 'name', b: '', c: '' });
    expect(result.current.attempted).toBe(false);
    expect(result.current.touched).toEqual({ a: true, b: false });
    expect(result.current.isSubmitting).toBe(true);

    act(() => result.current.beginSend([]));
    expect(result.current.touched).toEqual({});
    act(() => result.current.endSend());
    expect(result.current.isSubmitting).toBe(false);
  });

  it('resetResult clears the submit error and the server problems', () => {
    const { result } = setup();
    act(() => {
      result.current.showServerErrors({ errors: { a: 'x' } }, 'alert');
      result.current.setSubmitError(normalizeNetworkError());
    });
    act(() => result.current.resetResult());
    expect(result.current.server).toBeNull();
    expect(result.current.submitError).toBeNull();
  });

  it('focuses the named field, the form alert and the submit alert after the commit', () => {
    function Probe() {
      const [refs, form] = useAccountForm(ORDER);
      return (
        <>
          <input aria-label="a" ref={refs.field.a} />
          <input aria-label="b" ref={refs.field.b} />
          <div tabIndex={-1} ref={refs.formAlert} data-testid="form-alert" />
          <div tabIndex={-1} ref={refs.submitAlert} data-testid="submit-alert" />
          <button onClick={() => form.rejectInvalid('b')}>invalid</button>
          <button onClick={() => form.showServerErrors({ errors: { a: 'x' } }, 'alert')}>alert</button>
          <button onClick={() => form.focusSubmitAlert()}>submit</button>
        </>
      );
    }
    render(<Probe />);
    act(() => screen.getByText('invalid').click());
    expect(document.activeElement).toBe(screen.getByLabelText('b'));
    act(() => screen.getByText('alert').click());
    expect(document.activeElement).toBe(screen.getByTestId('form-alert'));
    act(() => screen.getByText('submit').click());
    expect(document.activeElement).toBe(screen.getByTestId('submit-alert'));
  });
});
