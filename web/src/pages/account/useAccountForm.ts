import { createRef, useRef, useState, type RefObject } from 'react';
import { useFocusRequest } from '../../hooks/useFocusRequest';
import type { NormalizedApiError } from '../../errors';

export type FieldErrors<F extends string> = Partial<Record<F, string>>;

/** Field problems the server reported, with the recovery line and code of the form-level alert. */
export interface ServerFieldErrors<F extends string> {
  readonly errors: FieldErrors<F>;
  readonly body?: string;
  readonly details?: string;
}

/**
 * The form state signup and both recovery pages share: field values, touched fields, the
 * attempted flag, the server's field problems, the submit error, the submitting state, the
 * field and alert refs, and the focus moves after a submit (A15). `order` is the field order
 * for validation, the error count and the first-problem focus. The pages keep their own
 * validation rules, API calls and error branches.
 */
export function useAccountForm<F extends string>(order: readonly F[]) {
  const [fieldRefs] = useState(
    () =>
      Object.fromEntries(order.map((field) => [field, createRef<HTMLInputElement>()])) as Record<
        F,
        RefObject<HTMLInputElement | null>
      >,
  );
  const submitRef = useRef<HTMLButtonElement>(null);
  const formAlertRef = useRef<HTMLDivElement>(null);
  const submitAlertRef = useRef<HTMLDivElement>(null);
  const requestFocus = useFocusRequest();

  const [values, setValues] = useState(
    () => Object.fromEntries(order.map((field) => [field, ''])) as Record<F, string>,
  );
  const [touched, setTouched] = useState<Partial<Record<F, boolean>>>({});
  const [attempted, setAttempted] = useState(false);
  const [server, setServer] = useState<ServerFieldErrors<F> | null>(null);
  const [submitError, setSubmitError] = useState<NormalizedApiError | null>(null);
  const [isSubmitting, setIsSubmitting] = useState(false);

  const clearServerError = (field: F) => {
    setServer((previous) => {
      if (!previous?.errors[field]) {
        return previous;
      }
      const errors = { ...previous.errors, [field]: undefined };
      return order.some((key) => errors[key]) ? { ...previous, errors } : null;
    });
  };

  const focusField = (field: F) => requestFocus(() => fieldRefs[field].current);

  // The refs come apart from the state so a page never reads a ref through the form object.
  const refGroup = {
    field: fieldRefs,
    submit: submitRef,
    formAlert: formAlertRef,
    submitAlert: submitAlertRef,
  };

  const form = {
    values,
    touched,
    attempted,
    server,
    submitError,
    isSubmitting,
    /** Sets a value and drops the server's problem on that field. */
    setValue: (field: F, value: string) => {
      setValues((previous) => ({ ...previous, [field]: value }));
      clearServerError(field);
    },
    touch: (field: F) => setTouched((previous) => ({ ...previous, [field]: true })),
    focusField,
    focusSubmitAlert: () => requestFocus(() => submitAlertRef.current),
    /** The first field of `order` with a problem in `errors`. */
    firstProblem: (errors: FieldErrors<F>) => order.find((field) => errors[field]),
    /** The merged client and server problems, their count and whether the summary shows. */
    problems: (client: FieldErrors<F>) => {
      const shown: FieldErrors<F> = { ...client, ...(server?.errors ?? {}) };
      return {
        shown,
        count: order.filter((field) => shown[field]).length,
        showSummary: attempted || server !== null,
      };
    },
    /** Clears the previous submit's errors. */
    resetResult: () => {
      setSubmitError(null);
      setServer(null);
    },
    /** E1: nothing is sent; marks the form attempted and focuses the first invalid field. */
    rejectInvalid: (field: F) => {
      setAttempted(true);
      focusField(field);
    },
    /**
     * S1: clears the secret fields and the attempted state, resets the touched state of
     * `untouch` (all fields when omitted) and marks the form as submitting.
     */
    beginSend: (clear: readonly F[], untouch?: readonly F[]) => {
      setValues((previous) => ({
        ...previous,
        ...Object.fromEntries(clear.map((field) => [field, ''])),
      }));
      setAttempted(false);
      setTouched((previous) =>
        untouch ? { ...previous, ...Object.fromEntries(untouch.map((field) => [field, false])) } : {},
      );
      setIsSubmitting(true);
    },
    endSend: () => setIsSubmitting(false),
    /** A server problem on fields: shown inline, focus on a field or on the form alert. */
    showServerErrors: (value: ServerFieldErrors<F>, focus: F | 'alert') => {
      setServer(value);
      if (focus === 'alert') {
        requestFocus(() => formAlertRef.current);
      } else {
        focusField(focus);
      }
    },
    /** A failure for the inline alert above the form, focus on it. */
    failWith: (error: NormalizedApiError) => {
      setSubmitError(error);
      requestFocus(() => submitAlertRef.current);
    },
    /** For a caller that sets the submit error itself (the recover page's own alert text). */
    setSubmitError,
  };
  return [refGroup, form] as const;
}
