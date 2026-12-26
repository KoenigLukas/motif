import type { IntlShape } from 'react-intl';
import {
  apiErrorTexts,
  catalogueMessage,
  catalogueRecovery,
  type NormalizedApiError,
} from '../../errors';

/** A speaker the caller knows by name, to put a name into a node error message. */
export interface NamedSpeaker {
  readonly id: string;
  readonly name: string;
}

/**
 * The message of an error in the active language, naming the speakers of a node_refused or
 * node_timeout from details.speakerIds when the caller knows them (FR-APP-004). When no listed id
 * is known and exactly one speaker is passed, that speaker is named (the request was about it).
 */
export function errorMessageFor(
  intl: IntlShape,
  error: NormalizedApiError,
  speakers: readonly NamedSpeaker[] = [],
): string {
  const texts = apiErrorTexts(intl, error);
  if (error.kind === 'network' || (error.code !== 'node_refused' && error.code !== 'node_timeout')) {
    return texts.message;
  }
  const ids = error.details.speakerIds ?? [];
  let names = ids
    .map((id) => speakers.find((s) => s.id === id)?.name)
    .filter((name): name is string => name !== undefined);
  if (names.length === 0 && speakers.length === 1 && speakers[0]) {
    names = [speakers[0].name];
  }
  if (names.length === 0) {
    return texts.message;
  }
  return intl.formatMessage(
    { id: error.code === 'node_refused' ? 'errors.nodeRefused.named' : 'errors.nodeTimeout.named' },
    { names: intl.formatList(names, { type: 'conjunction' }), count: names.length },
  );
}

/**
 * Message and recovery as one text, for places that take a single string (a dialog alert).
 * A network failure shows its message only; the recovery of the catalogue does not fit a
 * lost connection. Pass the speakers the caller knows to name them in a node error.
 */
export function errorTextFor(
  intl: IntlShape,
  error: NormalizedApiError,
  speakers: readonly NamedSpeaker[] = [],
): string {
  const message = errorMessageFor(intl, error, speakers);
  const { recovery } = apiErrorTexts(intl, error);
  return recovery && error.kind !== 'network' ? `${message} ${recovery}` : message;
}

/**
 * The `blockedAlert` of a ConfirmDialog whose subject went away or lost its right while the dialog
 * is open: not found when it is gone, forbidden (with its recovery) when Manage was withdrawn,
 * otherwise null so the confirm button stays.
 */
export function blockedAlertFor(
  intl: IntlShape,
  state: { readonly isGone: boolean; readonly canManage: boolean },
): { title: string; body?: string } | null {
  if (state.isGone) {
    return { title: catalogueMessage(intl, 'not_found') };
  }
  if (!state.canManage) {
    return {
      title: catalogueMessage(intl, 'forbidden'),
      body: catalogueRecovery(intl, 'forbidden') ?? undefined,
    };
  }
  return null;
}

/** The `error` of a ConfirmDialog for a failed call: message with recovery, and the code details. */
export function dialogError(
  intl: IntlShape,
  error: NormalizedApiError,
): { message: string; details?: string } {
  return {
    message: errorTextFor(intl, error),
    details: apiErrorTexts(intl, error).detailsText ?? undefined,
  };
}

