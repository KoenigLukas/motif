import { useEffect, useRef, useState, type RefObject } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { codePointLength, type ApiResult, type EntitySymbol } from '../../api';
import type { NormalizedApiError } from '../../errors';
import { useFocusRequest } from '../../hooks/useFocusRequest';
import type { MessageId } from '../../i18n';
import { useSession } from '../../session/SessionContext';
import { dialogError } from './errorText';

export interface NameDescriptionValues {
  readonly name: string;
  readonly description: string;
  /**
   * A room's or speaker group's chosen symbol (ADR 0118), null while none is chosen; leave it out
   * for a dialog without the symbol picker (speakers).
   */
  readonly symbol?: EntitySymbol | null;
}

export interface NameDescriptionLimits {
  readonly nameMax: number;
  readonly descriptionMax: number;
}

/** The message ids a dialog uses; each dialog keeps its own table (their texts differ). */
export interface NameDescriptionMessages {
  /** The empty name; also the text of every server problem on the name except `too_long`. */
  readonly nameEmpty: MessageId;
  /** Takes `{max}`. */
  readonly nameTooLong: MessageId;
  /** Takes `{max}`. */
  readonly descriptionTooLong: MessageId;
  /** Takes `{name}`. */
  readonly nameTaken: MessageId;
}

export interface NameDescriptionFieldErrors {
  name?: string;
  description?: string;
  /** The server refused the chosen symbol (`/symbol`); shown at the symbol picker. */
  symbol?: string;
}

/** The request body: the changed fields of an update, or the name and a given description of a create. */
export interface NameDescriptionBody {
  name?: string;
  description?: string | null;
  /** A create sends a chosen symbol only; an update sends a changed one, null to go back to the suggestion. */
  symbol?: EntitySymbol | null;
}

/** The text of one problem on the name, the description or the symbol (a client check or a server problem). */
export function nameDescriptionProblem(
  intl: IntlShape,
  messages: NameDescriptionMessages,
  limits: NameDescriptionLimits,
  field: 'name' | 'description' | 'symbol',
  problem: string,
): string {
  if (field === 'symbol') {
    // Any refusal of a symbol (`unknown_value` from a server that knows fewer symbols) asks for another one.
    return intl.formatMessage({ id: 'common.symbol.unavailable' });
  }
  if (field === 'name') {
    return problem === 'too_long'
      ? intl.formatMessage({ id: messages.nameTooLong }, { max: limits.nameMax })
      : intl.formatMessage({ id: messages.nameEmpty });
  }
  return intl.formatMessage({ id: messages.descriptionTooLong }, { max: limits.descriptionMax });
}

/**
 * Maps the `details.fields` of a validation_failed error to texts per field key: `fields` names the
 * JSON pointer of each field (`{ '/name': 'name', '/description': 'description' }`), `text` makes
 * the message of one problem. Null when the error is not validation_failed or names none of them,
 * so the caller falls back to its general handling.
 */
export function mapFieldProblems<K extends string>(
  error: NormalizedApiError,
  fields: Readonly<Record<string, K>>,
  text: (key: K, problem: string) => string,
): Partial<Record<K, string>> | null {
  if (error.code !== 'validation_failed') {
    return null;
  }
  const mapped: Partial<Record<K, string>> = {};
  let any = false;
  for (const entry of error.details.fields ?? []) {
    const key = fields[entry.field];
    if (key !== undefined && Object.hasOwn(fields, entry.field)) {
      mapped[key] = text(key, entry.problem);
      any = true;
    }
  }
  return any ? mapped : null;
}

const NAME_DESCRIPTION_POINTERS = { '/name': 'name', '/description': 'description', '/symbol': 'symbol' } as const;

export interface NameDescriptionDialogOptions<Saved, Body extends NameDescriptionBody> {
  readonly isOpen: boolean;
  /** The item as shown now (empty values for a create); read when the dialog opens, never afterwards. */
  readonly initial: NameDescriptionValues;
  /** `create` sends the name and a non-empty description; `update` sends the changed fields only. */
  readonly mode: 'create' | 'update';
  /**
   * What "changed" is measured against in an update: the values the dialog opened with (default),
   * or the item as shown at the time of the save.
   */
  readonly compareWith?: 'opened' | 'live';
  readonly limits: NameDescriptionLimits;
  readonly messages: NameDescriptionMessages;
  /** The endpoint call; null while there is no client. */
  readonly update: ((body: Body) => Promise<ApiResult<Saved>>) | null;
  readonly onSaved: (saved: Saved, changed: { name: boolean }) => void;
  /** An update with nothing changed closes the dialog. */
  readonly onClose: () => void;
  /** The server answered not_found: the subject is gone. */
  readonly onGone?: () => void;
  /** The server answered forbidden (after Me is re-read); the dialog still shows the error. */
  readonly onForbidden?: () => void;
  /** More form state to reset whenever the dialog opens. */
  readonly onOpen?: () => void;
  /** Changed fields of the body the dialog keeps itself, for example a room's floor. */
  readonly more?: () => Partial<Body>;
  /** Extra client checks before the request; set the dialog's own errors and return true if any. */
  readonly checkMore?: () => boolean;
  /** First look at a failure the engine does not map; true when handled (it then shows its own text). */
  readonly onFailure?: (error: NormalizedApiError) => boolean;
}

export interface NameDescriptionDialog {
  readonly name: string;
  readonly setName: (value: string) => void;
  readonly description: string;
  readonly setDescription: (value: string) => void;
  /** The chosen symbol; null while the name's suggestion is shown. A new choice clears its error. */
  readonly symbol: EntitySymbol | null;
  readonly setSymbol: (value: EntitySymbol | null) => void;
  readonly fieldErrors: NameDescriptionFieldErrors;
  readonly formError: { message: string; details?: string } | null;
  readonly setFormError: (error: { message: string; details?: string } | null) => void;
  readonly isSaving: boolean;
  readonly nameRef: RefObject<HTMLInputElement | null>;
  readonly descriptionRef: RefObject<HTMLTextAreaElement | null>;
  readonly submit: () => Promise<void>;
}

/**
 * The form engine of the name and description dialogs of rooms, speakers and speaker groups: the
 * drafts, the prefill when the dialog opens (never afterwards, so a live re-read cannot overwrite
 * what the user types), the trim and length checks, the changed-fields-only body of an update,
 * and the mapping of not_found, name_taken, validation_failed and forbidden. The dialog keeps its
 * texts, its endpoint call, its blocked alert and what happens after a save.
 */
export function useNameDescriptionDialog<Saved, Body extends NameDescriptionBody>(
  options: NameDescriptionDialogOptions<Saved, Body>,
): NameDescriptionDialog {
  const { isOpen, initial, mode } = options;
  const intl = useIntl();
  const { refreshMe } = useSession();
  const requestFocus = useFocusRequest();
  const [name, setName] = useState(initial.name);
  const [description, setDescription] = useState(initial.description);
  const [symbol, setSymbol] = useState<EntitySymbol | null>(initial.symbol ?? null);
  const [fieldErrors, setFieldErrors] = useState<NameDescriptionFieldErrors>({});
  const [formError, setFormError] = useState<{ message: string; details?: string } | null>(null);
  const [isSaving, setIsSaving] = useState(false);
  const wasOpen = useRef(false);
  const nameRef = useRef<HTMLInputElement | null>(null);
  const descriptionRef = useRef<HTMLTextAreaElement | null>(null);
  const latestInitial = useRef(initial);
  const latest = useRef(options);
  const opened = useRef(initial);
  useEffect(() => {
    latestInitial.current = initial;
    latest.current = options;
  });

  // Prefill when the dialog opens, from the item as shown at that moment; never afterwards.
  useEffect(() => {
    if (isOpen && !wasOpen.current) {
      const start = latestInitial.current;
      opened.current = start;
      setName(start.name);
      setDescription(start.description);
      setSymbol(start.symbol ?? null);
      setFieldErrors({});
      setFormError(null);
      latest.current.onOpen?.();
    }
    wasOpen.current = isOpen;
  }, [isOpen]);

  function chooseSymbol(value: EntitySymbol | null) {
    setSymbol(value);
    setFieldErrors((errors) => (errors.symbol === undefined ? errors : { ...errors, symbol: undefined }));
  }

  function showFieldErrors(errors: NameDescriptionFieldErrors) {
    setFieldErrors(errors);
    // The first invalid text field takes focus once it is rendered (A15); a symbol error is announced at the picker.
    requestFocus(() => (errors.name ? nameRef.current : errors.description ? descriptionRef.current : null));
  }

  async function submit() {
    const { update, limits, messages } = latest.current;
    if (!update || isSaving) {
      return;
    }
    const trimmedName = name.trim();
    const errors: NameDescriptionFieldErrors = {};
    if (trimmedName === '') {
      errors.name = nameDescriptionProblem(intl, messages, limits, 'name', 'empty');
    } else if (codePointLength(trimmedName) > limits.nameMax) {
      errors.name = nameDescriptionProblem(intl, messages, limits, 'name', 'too_long');
    }
    if (codePointLength(description) > limits.descriptionMax) {
      errors.description = nameDescriptionProblem(intl, messages, limits, 'description', 'too_long');
    }
    const hasMore = latest.current.checkMore?.() ?? false;
    setFormError(null);
    setFieldErrors(errors);
    if (errors.name || errors.description || hasMore) {
      requestFocus(() => (errors.name ? nameRef.current : errors.description ? descriptionRef.current : null));
      return;
    }

    const trimmedDescription = description.trim();
    const body: NameDescriptionBody = {};
    let nameChanged = true;
    if (mode === 'create') {
      body.name = trimmedName;
      if (trimmedDescription !== '') {
        body.description = trimmedDescription;
      }
      if (symbol !== null) {
        body.symbol = symbol;
      }
      Object.assign(body, latest.current.more?.());
    } else {
      const base = latest.current.compareWith === 'live' ? latestInitial.current : opened.current;
      nameChanged = trimmedName !== base.name;
      if (nameChanged) {
        body.name = trimmedName;
      }
      if (trimmedDescription !== base.description) {
        body.description = trimmedDescription === '' ? null : trimmedDescription;
      }
      if (base.symbol !== undefined && symbol !== (base.symbol ?? null)) {
        body.symbol = symbol;
      }
      Object.assign(body, latest.current.more?.());
      if (Object.keys(body).length === 0) {
        latest.current.onClose();
        return;
      }
    }

    setIsSaving(true);
    const result = await update(body as Body);
    setIsSaving(false);
    const current = latest.current;
    if (result.ok) {
      current.onSaved(result.data, { name: nameChanged });
      return;
    }
    const { error } = result;
    if (error.code === 'not_found' && current.onGone) {
      current.onGone();
      return;
    }
    if (error.code === 'name_taken') {
      showFieldErrors({
        name: intl.formatMessage({ id: current.messages.nameTaken }, { name: trimmedName }),
      });
      return;
    }
    const mapped = mapFieldProblems(error, NAME_DESCRIPTION_POINTERS, (key, problem) =>
      nameDescriptionProblem(intl, current.messages, current.limits, key, problem),
    );
    if (mapped) {
      showFieldErrors(mapped);
      return;
    }
    if (current.onFailure?.(error)) {
      return;
    }
    if (error.code === 'forbidden') {
      // The right is gone: show it here and re-read Me (E4).
      void refreshMe();
      current.onForbidden?.();
    }
    setFormError(dialogError(intl, error));
  }

  return {
    name,
    setName,
    description,
    setDescription,
    symbol,
    setSymbol: chooseSymbol,
    fieldErrors,
    formError,
    setFormError,
    isSaving,
    nameRef,
    descriptionRef,
    submit,
  };
}
