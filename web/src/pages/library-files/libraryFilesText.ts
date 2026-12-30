import type { IntlShape } from 'react-intl';
import { entryNameProblem, MAX_ENTRY_PATH_BYTES } from '../../api';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { errorTextFor } from '../shared/errorText';

export interface ActionErrorText {
  readonly message: string;
  readonly details?: string;
}

/** The error codes after which the page re-reads the library (rights or writability changed). */
export function rightsOrWritabilityLost(error: NormalizedApiError): boolean {
  return error.kind !== 'network' && (error.code === 'forbidden' || error.code === 'library_read_only');
}

/** The text of a failed write (design E5, E9, E10, E11, E16) as one alert text. */
export function actionErrorText(intl: IntlShape, error: NormalizedApiError): ActionErrorText {
  const details = apiErrorTexts(intl, error).detailsText ?? undefined;
  switch (error.kind === 'network' ? null : error.code) {
    case 'library_read_only':
      return { message: intl.formatMessage({ id: 'components.upload.error.readOnly' }) };
    case 'forbidden':
      return { message: intl.formatMessage({ id: 'components.upload.error.forbidden' }) };
    case 'library_unavailable':
      return {
        message: `${intl.formatMessage({ id: 'libraries.files.unavailableTitle' })} ${intl.formatMessage({ id: 'libraries.files.unavailableBody' })}`,
      };
    case 'not_found':
      return { message: intl.formatMessage({ id: 'libraries.files.itemGone' }) };
    default:
      return { message: errorTextFor(intl, error), details };
  }
}

/** The problem the server named for the entry name: the field is `name` (query) or `/name` (body). `invalid_format` and `required` are the name problems. */
export function nameErrorCode(error: NormalizedApiError): string | null {
  if (error.kind === 'network' || error.code !== 'validation_failed') {
    return null;
  }
  const field = error.details.fields?.find((entry) => entry.field.replace(/^\//, '') === 'name');
  return field ? field.problem : null;
}

/** The client check of an entry name (LF-10): the text to show, or null when the name may be sent. */
export function nameCheck(intl: IntlShape, value: string, folderPath: readonly string[] = []): string | null {
  const name = value.trim();
  if (name === '') {
    return intl.formatMessage({ id: 'libraries.files.nameEmpty' });
  }
  const problem = entryNameProblem(name);
  if (problem === 'characters') {
    return intl.formatMessage({ id: 'libraries.files.nameInvalid' });
  }
  // The server counts the path from the library root, the folders above and the name (E8).
  if (problem === 'tooLong' || new TextEncoder().encode([...folderPath, name].join('/')).length > MAX_ENTRY_PATH_BYTES) {
    return intl.formatMessage({ id: 'libraries.files.nameTooLong' });
  }
  return null;
}
