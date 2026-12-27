import { useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { Label, Radio, RadioGroup } from 'react-aria-components';
import { type ApiResult, callApi, type EntitySymbol, type Library } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, FormAlert, Switch, TextField } from '../../components';
import { blockingSessionIds, LibraryInUseSessions } from './LibraryInUseSessions';
import { apiErrorTexts, catalogueMessage, catalogueRecovery, type NormalizedApiError } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import { SymbolPicker } from '../shared/SymbolPicker';
import styles from './LibraryDialogs.module.css';
import {
  isForeignClientError,
  LIBRARY_FORM_FIELDS,
  libraryBlockedTexts,
  libraryDetailText,
  libraryFieldText,
  libraryRefusedText,
  libraryToast,
  libraryInUseMessage,
  libraryFieldErrors,
  libraryKindText,
  libraryNameTakenText,
  libraryUploadLabel,
  serverFieldText,
  type LibraryFieldErrors,
} from './libraryText';

export type LibraryFormMode =
  | { readonly kind: 'create' }
  | {
      readonly kind: 'edit';
      /** The library as it was when the dialog opened. */
      readonly library: Library;
      /** The library as the list holds it now; undefined once it has left the list (E4). */
      readonly current: Library | undefined;
    };

export interface LibraryFormDialogProps {
  readonly mode: LibraryFormMode;
  /** The loaded libraries, for the duplicate-name check (LB-7). */
  readonly libraries: readonly Library[];
  readonly onClose: () => void;
  /** The server-confirmed library (201 or 200) and the toast text. */
  readonly onSaved: (library: Library, toast: string) => void;
  /** Re-reads the list after a refusal that leaves the outcome open. */
  readonly onReload: () => void;
}

const FIELD_ORDER: readonly (keyof LibraryFieldErrors)[] = ['name', 'rootPath', 'mountSource'];

interface ServerFields {
  readonly errors: LibraryFieldErrors;
  /** Problems on fields the form owns; 0 for a plain name_taken (its text sits beside the field). */
  readonly count: number;
  /** A problem the form has no text for: the alert says only that fields need attention. */
  readonly hasUnknown: boolean;
}

function serverFieldsOf(intl: IntlShape, error: NormalizedApiError, trimmedName: string): ServerFields | null {
  if (error.kind === 'network') {
    return null;
  }
  if (error.code === 'name_taken') {
    return { errors: { name: libraryNameTakenText(intl, trimmedName) }, count: 0, hasUnknown: false };
  }
  if (error.code !== 'validation_failed') {
    return null;
  }
  const errors: LibraryFieldErrors = {};
  let count = 0;
  let hasUnknown = false;
  for (const entry of error.details.fields ?? []) {
    if (!LIBRARY_FORM_FIELDS.includes(entry.field as (typeof LIBRARY_FORM_FIELDS)[number])) {
      continue;
    }
    count += 1;
    const text = serverFieldText(intl, entry.field, entry.problem);
    if (!text) {
      hasUnknown = true;
      continue;
    }
    const key =
      entry.field === '/name' ? 'name' : entry.field === '/rootPath' ? 'rootPath' : 'mountSource';
    errors[key] ??= text;
  }
  return count > 0 ? { errors, count, hasUnknown } : null;
}

/**
 * "Create library" (LB-6 to LB-8) and "Edit library" (LB-9). Mount it only while it is open, so
 * the draft and the "unchanged" comparison start from the values the dialog opened with, whatever
 * a live re-read does to the list behind it (E11).
 */
export function LibraryFormDialog({ mode, libraries, onClose, onSaved, onReload }: LibraryFormDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const isEdit = mode.kind === 'edit';
  const [opened] = useState(mode.kind === 'edit' ? mode.library : null);
  const [name, setName] = useState(opened?.name ?? '');
  const [kind, setKind] = useState<NonNullable<Library['kind']>>(opened?.kind ?? 'server_folder');
  const [rootPath, setRootPath] = useState(opened?.rootPath ?? '');
  const [mountSource, setMountSource] = useState(opened?.expectedMountSource ?? '');
  const [enabled, setEnabled] = useState(true);
  const [symbol, setSymbol] = useState<EntitySymbol | null>(opened?.symbol ?? null);
  const [errors, setErrors] = useState<LibraryFieldErrors>({});
  // Read by the focus effect, which must see the errors of the submit that triggered it.
  const errorsRef = useRef(errors);
  useEffect(() => {
    errorsRef.current = errors;
  });
  const [alertText, setAlertText] = useState<{ message: string; details?: string } | null>(null);
  const [fieldAlert, setFieldAlert] = useState<{ count: number; body: string } | null>(null);
  /** The last `library_in_use` refusal: the library's name and its blocking sessions (D-207). */
  const [inUse, setInUse] = useState<{ readonly name: string; readonly sessionIds: readonly string[] } | null>(null);
  const [forbidden, setForbidden] = useState(false);
  const [gone, setGone] = useState(false);
  const [isSaving, setIsSaving] = useState(false);
  const [errorRound, setErrorRound] = useState(0);
  const nameRef = useRef<HTMLInputElement>(null);
  const pathRef = useRef<HTMLInputElement>(null);
  const mountRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (errorRound === 0) {
      return;
    }
    const first = FIELD_ORDER.find((field) => errorsRef.current[field]);
    const target = first === 'name' ? nameRef : first === 'rootPath' ? pathRef : mountRef;
    if (first) {
      target.current?.focus();
    }
  }, [errorRound]);

  const current = mode.kind === 'edit' ? mode.current : undefined;
  const isGone = gone || (mode.kind === 'edit' && current === undefined);
  const changedNow =
    opened !== null &&
    current !== undefined &&
    (current.name !== opened.name ||
      current.rootPath !== opened.rootPath ||
      (current.expectedMountSource ?? '') !== (opened.expectedMountSource ?? ''));

  function clearField(field: keyof LibraryFieldErrors) {
    setErrors((existing) => {
      const next = { ...existing };
      delete next[field];
      return next;
    });
  }

  async function save() {
    if (isSaving || !api) {
      return;
    }
    const values = { name, kind, rootPath, mountSource, pathOptional: !isEdit };
    const others = libraries.filter((library) => library.id !== opened?.id);
    const problems = libraryFieldErrors(intl, values, others);
    setAlertText(null);
    setFieldAlert(null);
    setInUse(null);
    setErrors(problems);
    if (Object.keys(problems).length > 0) {
      setErrorRound((round) => round + 1);
      return;
    }
    const trimmedName = name.trim();
    const path = rootPath.trim();
    const mount = mountSource.trim();
    const isNas = kind === 'nas_mount';

    let request: () => Promise<ApiResult<Library>>;
    let toast: (saved: Library) => string;
    if (opened) {
      const body: { name?: string; rootPath?: string; expectedMountSource?: string; symbol?: EntitySymbol | null } = {};
      if (trimmedName !== opened.name) {
        body.name = trimmedName;
      }
      if (!opened.serverCreated && path !== opened.rootPath) {
        body.rootPath = path;
      }
      if (isNas && mount !== (opened.expectedMountSource ?? '')) {
        body.expectedMountSource = mount;
      }
      if (symbol !== (opened.symbol ?? null)) {
        body.symbol = symbol;
      }
      if (Object.keys(body).length === 0) {
        onClose();
        return;
      }
      const nameOnly = body.name !== undefined && Object.keys(body).length === 1;
      toast = (saved) => (nameOnly ? libraryToast(intl, 'renamed', saved.name) : libraryToast(intl, 'updated', saved.name));
      request = () =>
        callApi(() =>
          api.client.PATCH('/libraries/{libraryId}', {
            params: { path: { libraryId: opened.id } },
            body,
          }),
        );
    } else {
      toast = (saved) => libraryToast(intl, 'created', saved.name);
      request = () =>
        callApi(() =>
          api.client.POST('/libraries', {
            body: {
              name: trimmedName,
              kind,
              ...(path === '' ? {} : { rootPath: path }),
              ...(isNas ? { expectedMountSource: mount } : {}),
              enabled,
              ...(symbol === null ? {} : { symbol }),
            },
          }),
        );
    }

    setIsSaving(true);
    const result = await request();
    setIsSaving(false);
    if (result.ok) {
      onSaved(result.data, toast(result.data));
      return;
    }
    const { error } = result;
    const code = error.kind === 'network' ? undefined : error.code;
    if (code === 'not_found' && isEdit) {
      setGone(true);
      onReload();
      return;
    }
    const fields = serverFieldsOf(intl, error, trimmedName);
    if (fields) {
      setErrors(fields.errors);
      setErrorRound((round) => round + 1);
      if (fields.count > 0) {
        setFieldAlert({
          count: fields.count,
          body: libraryFieldText(intl, fields.hasUnknown ? 'someFields' : 'fieldsBelow'),
        });
      }
      return;
    }
    if (code === 'forbidden') {
      void refreshMe();
      setForbidden(true);
      onReload();
      return;
    }
    if (code === 'library_in_use') {
      setInUse({ name: opened?.name ?? trimmedName, sessionIds: blockingSessionIds(error) });
      return;
    }
    const details = apiErrorTexts(intl, error).detailsText ?? undefined;
    if (code === 'validation_failed' || code === 'invalid_request') {
      // A field the form does not own: treated as an interface defect (E7).
      setAlertText({
        message: `${catalogueMessage(intl, 'invalid_request')} ${catalogueRecovery(intl, 'invalid_request') ?? ''}`.trim(),
        details,
      });
      return;
    }
    onReload();
    setAlertText({
      message: isForeignClientError(error) ? libraryRefusedText(intl) : errorTextFor(intl, error),
      details,
    });
  }

  const blocked = libraryBlockedTexts(intl);
  const blockedAlert = isGone
    ? { title: blocked.gone, body: intl.formatMessage({ id: 'admin.libraries.closeBody' }) }
    : forbidden
      ? { title: blocked.forbidden, body: blocked.forbiddenAction }
      : null;
  const error = inUse ? { message: libraryInUseMessage(intl, inUse.name) } : alertText;

  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: isEdit ? 'admin.libraries.form.editTitle' : 'admin.libraries.create' })}
      description={intl.formatMessage({
        id: isEdit ? 'admin.libraries.form.editDescription' : 'admin.libraries.form.createDescription',
      })}
      confirmLabel={intl.formatMessage({
        id: isSaving
          ? isEdit
            ? 'admin.libraries.form.savingEdit'
            : 'admin.libraries.form.creating'
          : isEdit
            ? 'common.action.save'
            : 'common.action.create',
      })}
      cancelLabel={intl.formatMessage({ id: blockedAlert ? 'common.action.close' : 'common.action.cancel' })}
      confirmVariant="primary"
      isConfirming={isSaving}
      blockedAlert={blockedAlert}
      error={blockedAlert ? null : error}
      initialFocusRef={nameRef}
      onConfirm={() => void save()}
      onCancel={onClose}
    >
      <div className={styles.fields}>
        {fieldAlert && !blockedAlert ? <FormAlert count={fieldAlert.count} body={fieldAlert.body} /> : null}
        {inUse ? (
          <LibraryInUseSessions key={inUse.sessionIds.join()} name={inUse.name} sessionIds={inUse.sessionIds} />
        ) : null}
        {changedNow ? (
          <p role="status" className={styles.changed}>
            {intl.formatMessage(
              { id: 'admin.libraries.form.changed' },
              {
                name: current?.name ?? '',
                path: current?.rootPath ?? '',
                hasMount: String(current?.kind === 'nas_mount' && Boolean(current.expectedMountSource)),
                mount: current?.expectedMountSource ?? '',
              },
            )}
          </p>
        ) : null}
        <TextField
          ref={nameRef}
          label={intl.formatMessage({ id: 'common.field.name' })}
          value={name}
          onChange={(value) => {
            setName(value);
            clearField('name');
          }}
          isDisabled={isSaving}
          error={errors.name}
          help={intl.formatMessage({ id: 'admin.libraries.form.nameHelp' })}
          autoComplete="off"
        />
        <SymbolPicker kind="library" name={name} value={symbol} onChange={setSymbol} isDisabled={isSaving} />
        {isEdit ? (
          <div className={styles.typeText}>
            <span className={styles.typeLabel}>{intl.formatMessage({ id: 'admin.libraries.form.type' })}</span>
            <span>
              {opened ? `${libraryKindText(intl, kind)} · ${libraryUploadLabel(intl, opened.canUpload)}` : null}
            </span>
          </div>
        ) : (
          <RadioGroup
            value={kind}
            onChange={(value) => setKind(value as NonNullable<Library['kind']>)}
            isDisabled={isSaving}
            className={styles.radioGroup}
          >
            <Label className={styles.typeLabel}>{intl.formatMessage({ id: 'admin.libraries.form.type' })}</Label>
            <Radio value="server_folder" className={styles.radio}>
              <span className={styles.dot} aria-hidden="true" />
              {intl.formatMessage({ id: 'admin.libraries.kindFolder' })}
            </Radio>
            <Radio value="nas_mount" className={styles.radio}>
              <span className={styles.dot} aria-hidden="true" />
              {intl.formatMessage({ id: 'admin.libraries.kindNasMounted' })}
            </Radio>
          </RadioGroup>
        )}
        {opened ? (
          <div className={styles.typeText}>
            <span className={styles.typeLabel}>{intl.formatMessage({ id: 'admin.libraries.form.state' })}</span>
            <span>{libraryDetailText(intl, current ?? opened)}</span>
          </div>
        ) : null}
        {opened?.serverCreated ? (
          <div className={styles.typeText}>
            <span className={styles.typeLabel}>{intl.formatMessage({ id: 'admin.libraries.form.pathLabel' })}</span>
            <span>{intl.formatMessage({ id: 'admin.libraries.createdByMotif' })}</span>
            <p className={styles.note}>{intl.formatMessage({ id: 'admin.libraries.form.pathHelpServerCreated' })}</p>
          </div>
        ) : (
          <TextField
            ref={pathRef}
            label={intl.formatMessage({ id: 'admin.libraries.form.pathLabel' })}
            value={rootPath}
            onChange={(value) => {
              setRootPath(value);
              clearField('rootPath');
            }}
            isDisabled={isSaving}
            error={errors.rootPath}
            help={intl.formatMessage({
              id: isEdit
                ? 'admin.libraries.form.pathHelpEdit'
                : kind === 'server_folder'
                  ? 'admin.libraries.form.pathHelpCreateOptional'
                  : 'admin.libraries.form.pathHelpCreate',
            })}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck="false"
          />
        )}
        {kind === 'nas_mount' ? (
          <TextField
            ref={mountRef}
            label={intl.formatMessage({ id: 'admin.libraries.form.mountLabel' })}
            value={mountSource}
            onChange={(value) => {
              setMountSource(value);
              clearField('mountSource');
            }}
            isDisabled={isSaving}
            error={errors.mountSource}
            help={intl.formatMessage({ id: 'admin.libraries.form.mountHelp' })}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck="false"
          />
        ) : null}
        {isEdit ? null : (
          <>
            <Switch
              label={intl.formatMessage({ id: 'admin.libraries.form.enabled' })}
              isSelected={enabled}
              onChange={setEnabled}
              isDisabled={isSaving}
            />
            <p className={styles.note}>{intl.formatMessage({ id: 'admin.libraries.form.newNote' })}</p>
          </>
        )}
      </div>
    </ConfirmDialog>
  );
}
