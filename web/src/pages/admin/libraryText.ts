import type { IntlShape } from 'react-intl';
import { codePointLength, type Library } from '../../api';
import type { NormalizedApiError } from '../../errors';
import type { MessageId } from '../../i18n';

/** LB-2: the type line. */
export function libraryKindText(intl: IntlShape, kind: Library['kind']): string {
  return intl.formatMessage({
    id: kind === 'nas_mount' ? 'admin.libraries.kindNas' : 'admin.libraries.kindFolder',
  });
}

/** LB-2 / E10: why the server can't use the folder. */
function unavailableNote(intl: IntlShape, kind: Library['kind']): string {
  return intl.formatMessage({
    id: kind === 'nas_mount' ? 'admin.libraries.unavailableNas' : 'admin.libraries.unavailableFolder',
  });
}

/** The longest end of a path kept whole when the path line is shortened in the middle. */
const PATH_END_MAX = 24;

/**
 * LB-2: a path split for shortening in the middle. `end` is the last folder with its slash (at most
 * its last 24 characters) and always stays visible; `start` is the rest, which may end in "…".
 */
export function splitPathEnd(path: string): { start: string; end: string } {
  const slash = path.lastIndexOf('/');
  let cut = slash > 0 ? slash : path.length;
  if (path.length - cut > PATH_END_MAX) {
    cut = path.length - PATH_END_MAX;
    // Never between the two halves of a surrogate pair.
    const unit = path.charCodeAt(cut);
    if (unit >= 0xdc00 && unit <= 0xdfff) cut -= 1;
  }
  return { start: path.slice(0, cut), end: path.slice(cut) };
}

/** "Checked 21 Nov, 10:42", or that nobody has looked yet; `brief` keeps the day, or the time of today (LB-2). */
function checkedLine(intl: IntlShape, library: Library, brief: boolean): string {
  const date = new Date(library.availabilityCheckedAt ?? Number.NaN);
  if (library.availability === 'unknown' || Number.isNaN(date.getTime())) {
    return intl.formatMessage({ id: 'admin.libraries.availUnknown' });
  }
  const time = intl.formatTime(date, { hour: '2-digit', minute: '2-digit', hour12: false });
  const day = { day: intl.formatDate(date, { day: 'numeric' }), month: intl.formatDate(date, { month: 'short' }) };
  const when = !brief
    ? intl.formatMessage({ id: 'admin.libraries.checked' }, { ...day, time })
    : date.toDateString() === new Date().toDateString()
      ? time
      : intl.formatMessage({ id: 'admin.libraries.checkedDay' }, day);
  return intl.formatMessage({ id: 'admin.libraries.checkedAt' }, { when });
}

/** LB-2: the one line of a row. What is wrong or unusual comes first; a library in order says when it was checked. */
export function libraryStateText(intl: IntlShape, library: Library): string {
  if (library.enabled === false) return intl.formatMessage({ id: 'admin.libraries.disabled' });
  if (library.availability === 'unavailable') return unavailableNote(intl, library.kind);
  if (!library.published) return intl.formatMessage({ id: 'admin.libraries.unpublished' });
  return checkedLine(intl, library, true);
}

/** LB-8: everything the row leaves out, for the edit dialog: "Published · Checked 21 Nov, 10:42". */
export function libraryDetailText(intl: IntlShape, library: Library): string {
  return [
    intl.formatMessage({ id: library.published ? 'admin.libraries.published' : 'admin.libraries.unpublished' }),
    ...(library.enabled === false ? [intl.formatMessage({ id: 'admin.libraries.disabled' })] : []),
    ...(library.availability === 'unavailable' ? [intl.formatMessage({ id: 'admin.libraries.availUnavailable' })] : []),
    checkedLine(intl, library, false),
  ].join(' · ');
}

/** LB-10: the polite status after the server confirmed the switch. */
export function enabledStatusText(intl: IntlShape, name: string, enabled: boolean): string {
  return intl.formatMessage(
    { id: enabled ? 'admin.libraries.nowEnabled' : 'admin.libraries.nowDisabled' },
    { name },
  );
}

/** E5 (override of 5.3): names the library. */
export function libraryInUseText(intl: IntlShape, name: string): { title: string; body: string } {
  return {
    title: intl.formatMessage({ id: 'admin.libraries.inUseTitle' }, { name }),
    body: intl.formatMessage({ id: 'admin.libraries.inUseBody' }, { name }),
  };
}

/** The in-use title and body as one alert text. */
export function libraryInUseMessage(intl: IntlShape, name: string): string {
  const text = libraryInUseText(intl, name);
  return `${text.title} ${text.body}`;
}

export function libraryBlockedTexts(intl: IntlShape) {
  return {
    forbidden: intl.formatMessage({ id: 'admin.libraries.forbidden' }),
    forbiddenAction: intl.formatMessage({ id: 'admin.libraries.forbiddenAction' }),
    gone: intl.formatMessage({ id: 'admin.libraries.gone' }),
  };
}

export const LIBRARY_NAME_MAX = 100;
export const LIBRARY_PATH_MAX = 1024;

/** The dialog fields (LB-6). */
export interface LibraryFormValues {
  readonly name: string;
  readonly kind: NonNullable<Library['kind']>;
  readonly rootPath: string;
  readonly mountSource: string;
  /** FEAT-021: an empty path is allowed (a new folder on the server; motif creates the folder). */
  readonly pathOptional?: boolean;
}

export interface LibraryFieldErrors {
  name?: string;
  rootPath?: string;
  mountSource?: string;
}

export type LibraryFieldKey =
  | 'nameEmpty'
  | 'nameTooLong'
  | 'pathEmpty'
  | 'pathNotAbsolute'
  | 'pathTooLong'
  | 'insideDataRoot'
  | 'notChangeable'
  | 'deleteFilesRequired'
  | 'mountEmpty'
  | 'password'
  | 'unreadable'
  | 'fieldsBelow'
  | 'someFields';

export function libraryFieldText(intl: IntlShape, key: LibraryFieldKey): string {
  const max = key === 'nameTooLong' ? LIBRARY_NAME_MAX : LIBRARY_PATH_MAX;
  return intl.formatMessage({ id: `admin.libraries.field.${key}` as MessageId }, { max });
}

/** LB-7 / LB-15: a `user:secret@host` form, or `://` followed by credentials. */
export function looksLikeCredentials(value: string): boolean {
  return (
    /\/\/[^/\s]*@/.test(value) ||
    /[^\s/@:]+:[^\s/@]+@/.test(value) ||
    /(^|[,;\s])(password|passwd|pass|pwd|credentials)=/i.test(value)
  );
}

/** E2: names the clash. */
export function libraryNameTakenText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'admin.libraries.field.nameTaken' }, { name });
}

/**
 * LB-7: the client checks, field by field. `others` are the loaded libraries that may clash
 * with the name (the edited one excluded); the comparison is trimmed and case-insensitive.
 */
export function libraryFieldErrors(
  intl: IntlShape,
  values: LibraryFormValues,
  others: readonly Library[],
): LibraryFieldErrors {
  const errors: LibraryFieldErrors = {};
  const name = values.name.trim();
  if (name === '') {
    errors.name = libraryFieldText(intl, 'nameEmpty');
  } else if (codePointLength(name) > LIBRARY_NAME_MAX) {
    errors.name = libraryFieldText(intl, 'nameTooLong');
  } else if (others.some((other) => other.name.trim().toLowerCase() === name.toLowerCase())) {
    errors.name = libraryNameTakenText(intl, name);
  }
  const path = values.rootPath.trim();
  if (path === '') {
    if (!(values.pathOptional && values.kind === 'server_folder')) {
      errors.rootPath = libraryFieldText(intl, 'pathEmpty');
    }
  } else if (!path.startsWith('/')) {
    errors.rootPath = libraryFieldText(intl, 'pathNotAbsolute');
  } else if (codePointLength(path) > LIBRARY_PATH_MAX) {
    errors.rootPath = libraryFieldText(intl, 'pathTooLong');
  } else if (looksLikeCredentials(path)) {
    errors.rootPath = libraryFieldText(intl, 'password');
  }
  if (values.kind === 'nas_mount') {
    const mount = values.mountSource.trim();
    if (mount === '') {
      errors.mountSource = libraryFieldText(intl, 'mountEmpty');
    } else if (codePointLength(mount) > LIBRARY_PATH_MAX) {
      errors.mountSource = libraryFieldText(intl, 'pathTooLong');
    } else if (looksLikeCredentials(mount)) {
      errors.mountSource = libraryFieldText(intl, 'password');
    }
  }
  return errors;
}

/** The fields the library form owns (E1). */
export const LIBRARY_FORM_FIELDS = ['/name', '/rootPath', '/expectedMountSource'] as const;

function fieldKeyFor(field: string, problem: string): LibraryFieldKey | null {
  if (field === '/name') {
    if (problem === 'too_long') {
      return 'nameTooLong';
    }
    return problem === 'required' || problem === 'too_short' ? 'nameEmpty' : null;
  }
  if (field === '/rootPath') {
    switch (problem) {
      case 'contains_credentials':
      case 'credentials_not_allowed':
        return 'password';
      case 'invalid_format':
      case 'pattern':
        return 'pathNotAbsolute';
      case 'not_a_directory':
      case 'not_readable':
      case 'unavailable':
        return 'unreadable';
      case 'required':
      case 'too_short':
        return 'pathEmpty';
      case 'too_long':
        return 'pathTooLong';
      case 'inside_data_root':
        return 'insideDataRoot';
      case 'not_changeable':
        return 'notChangeable';
      default:
        return null;
    }
  }
  if (field === '/expectedMountSource') {
    switch (problem) {
      case 'contains_credentials':
      case 'credentials_not_allowed':
        return 'password';
      case 'required':
      case 'too_short':
        return 'mountEmpty';
      case 'too_long':
        return 'pathTooLong';
      default:
        return null;
    }
  }
  return null;
}

/**
 * E1: a `details.fields` entry of the server as field text, or null for a field the form does
 * not own or a `problem` it has no text for (the dialog then says "Some fields need attention."; Q3).
 */
export function serverFieldText(intl: IntlShape, field: string, problem: string): string | null {
  const key = fieldKeyFor(field, problem);
  return key ? libraryFieldText(intl, key) : null;
}

const OWN_ERROR_CODES: ReadonlySet<string> = new Set([
  'validation_failed',
  'name_taken',
  'library_in_use',
  'not_found',
  'forbidden',
  'invalid_request',
  'invalid_content_type',
  'unauthenticated',
  'access_expired',
  'rate_limited',
  'internal_error',
  'server_not_ready',
]);

/**
 * D-3 (E6, E8): a 4xx code outside the operation's set gets the status-class fallback, never
 * another area's catalogue text. Everything else keeps its own text.
 */
export function isForeignClientError(error: NormalizedApiError): boolean {
  if (error.kind === 'network' || error.status >= 500) {
    return false;
  }
  return error.code === null || !OWN_ERROR_CODES.has(error.code);
}

export function libraryRefusedText(intl: IntlShape): string {
  return intl.formatMessage(
    { id: 'admin.libraries.refused' },
    { message: intl.formatMessage({ id: 'errors.unknownClientError.message' }) },
  );
}

export type LibraryToastKind = 'created' | 'renamed' | 'updated' | 'published' | 'unpublished' | 'deleted';

export function libraryToast(intl: IntlShape, kind: LibraryToastKind, name: string): string {
  return intl.formatMessage({ id: `admin.libraries.toast.${kind}` as MessageId }, { name });
}

/** LB-11 (D-075): the audience, stated first. */
export function publishAudienceText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'admin.libraries.publishAudience' }, { name });
}

/** LB-11 / Q8: only for a Disabled or Not available library. */
export function publishExtraText(intl: IntlShape, library: Library): string | null {
  if (library.enabled === false) {
    return intl.formatMessage({ id: 'admin.libraries.publishDisabled' }, { name: library.name });
  }
  if (library.availability === 'unavailable') {
    return intl.formatMessage({ id: 'admin.libraries.publishUnavailable' }, { name: library.name });
  }
  return null;
}

export function unpublishText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'admin.libraries.unpublishBody' }, { name });
}

/** LB-13: a typed path keeps its files; a library motif created (FEAT-021) deletes them. */
export function deleteText(intl: IntlShape, name: string, serverCreated = false): string {
  return intl.formatMessage(
    { id: serverCreated ? 'admin.libraries.deleteBodyFiles' : 'admin.libraries.deleteBody' },
    { name },
  );
}

/** What `canUpload` says; a library that can't take uploads is Read-only. */
export function libraryUploadLabel(intl: IntlShape, canUpload: boolean): string {
  return intl.formatMessage({
    id: canUpload ? 'admin.libraries.uploadsPossible' : 'admin.libraries.readOnly',
  });
}
