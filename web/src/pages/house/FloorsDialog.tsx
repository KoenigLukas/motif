import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Button as RacButton, DropIndicator, GridList, GridListItem, useDragAndDrop } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { callApi, type Schemas } from '../../api';
import { Button, ConfirmDialog, DialogHead, DialogSurface, ErrorAlert, FormAlert, IconButton, SkeletonList, TextField, type ConfirmDialogError } from '../../components';
import type { NormalizedApiError } from '../../errors';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useFocusRequest } from '../../hooks/useFocusRequest';
import { ChevronDownIcon, GripVerticalIcon, PencilIcon, TrashIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { dialogError } from '../shared/errorText';
import { NAME_MAX } from '../shared/limits';
import type { Floor, Floors } from '../shared/useFloors';
import { useNameDescriptionDialog, type NameDescriptionMessages } from '../shared/useNameDescriptionDialog';
import fieldStyles from '../shared/DialogFields.module.css';
import styles from './House.module.css';

const LIMITS = { nameMax: NAME_MAX, descriptionMax: 0 };
const MESSAGES: NameDescriptionMessages = {
  nameEmpty: 'house.floors.nameEmpty',
  nameTooLong: 'house.floors.nameTooLong',
  descriptionTooLong: 'house.floors.nameTooLong',
  nameTaken: 'house.floors.nameTaken',
};

/** "Floors" (FR-ROOM-011, administrators only): the floors, the highest first as in the house, and a field for a new one on top. */
export function FloorsDialog({ floors: list, onClose }: { readonly floors: Floors; readonly onClose: () => void }) {
  const intl = useIntl();
  const { api, refreshMe } = useSession();
  const [failure, setFailure] = useState<ConfirmDialogError | null>(null);
  const [renaming, setRenaming] = useState<Floor | null>(null);
  const [deleting, setDeleting] = useState<Floor | null>(null);
  const [isDeleting, setIsDeleting] = useState(false);
  const moveButtons = useRef(new Map<string, HTMLButtonElement>());
  const requestFocus = useFocusRequest();
  const { focusAfterDialog } = useFocusHelpers();
  /** One order at a time, in the order of the presses. */
  const before = useRef<Promise<unknown>>(Promise.resolve());
  const latest = useRef(0);
  /** The order asked for, until the last answer: a list read meanwhile still has the old one. */
  const wanted = useRef<readonly Floor[] | null>(null);
  const [asked, setAsked] = useState<readonly Floor[] | null>(null);
  const want = (order: readonly Floor[] | null) => {
    wanted.current = order;
    setAsked(order);
  };
  const floors = asked ?? list.floors;

  const { nameRef, ...add } = useNameDescriptionDialog<Floor, Schemas['FloorName']>({
    isOpen: true,
    initial: { name: '', description: '' },
    mode: 'create',
    limits: LIMITS,
    messages: MESSAGES,
    update: api ? (body) => callApi(() => api.client.POST('/floors', { body })) : null,
    onSaved: () => {
      add.setName('');
      setFailure(null);
      nameRef.current?.focus();
      void list.refresh();
    },
    onClose,
  });

  /** A floor that is gone: once its row is too, the field takes the focus. The list would give it to a neighbour. */
  const [goneId, setGoneId] = useState<string | null>(null);
  const isGone = goneId !== null && !floors.some(({ id }) => id === goneId);
  useEffect(() => {
    if (isGone) focusAfterDialog(() => nameRef.current);
  }, [isGone, focusAfterDialog, nameRef]);

  /** What went wrong with a floor that is there already; the list is read again. */
  function refused(error: NormalizedApiError) {
    // `validation_failed` and `not_found`: another administrator changed the floors meanwhile.
    if (error.code === 'validation_failed' || error.code === 'not_found') {
      setFailure({ message: intl.formatMessage({ id: 'house.floors.changed' }) });
    } else {
      if (error.code === 'forbidden') void refreshMe();
      setFailure(dialogError(intl, error));
    }
    void list.refresh();
  }

  function move(floorId: string, step: 1 | -1) {
    const now = wanted.current ?? list.floors;
    const from = now.findIndex(({ id }) => id === floorId);
    const other = now[from + step];
    if (!api || !other) return;
    const next = [...now];
    next[from + step] = next[from]!;
    next[from] = other;
    // The row moves, and its button keeps the focus.
    requestFocus(() => moveButtons.current.get(`${step}:${floorId}`) ?? null);
    arrange(next);
  }

  /** Saves an order, the lowest first. */
  function arrange(next: readonly Floor[]) {
    if (!api) return;
    setFailure(null);
    want(next);
    const turn = ++latest.current;
    before.current = before.current.then(async () => {
      const result = await callApi(() => api.client.PUT('/floors', { body: { floorIds: next.map(({ id }) => id) } }));
      if (result.ok && turn !== latest.current) return;
      want(null);
      if (result.ok) list.setData(result.data.items);
      else refused(result.error);
    });
  }

  const { dragAndDropHooks } = useDragAndDrop({
    getItems: (keys) => [...keys].map((key) => ({ 'text/plain': String(key) })),
    getAllowedDropOperations: () => ['move'],
    onReorder: ({ keys, target }) => {
      const now = (wanted.current ?? list.floors).toReversed();
      const moved = now.find(({ id }) => keys.has(id));
      // It may be gone since the drag began, and so may its goal.
      const next = now.filter((floor) => floor !== moved);
      const at = next.findIndex(({ id }) => id === target.key);
      if (!moved || at < 0) return;
      next.splice(target.dropPosition === 'before' ? at : at + 1, 0, moved);
      if (next.some((floor, index) => floor !== now[index])) arrange(next.reverse());
    },
    renderDropIndicator: (target) => (
      <DropIndicator target={target} className={styles.floorGap!}>
        <span className={styles.floorLine} />
      </DropIndicator>
    ),
  });

  async function remove(floor: Floor) {
    if (!api) return;
    setIsDeleting(true);
    setFailure(null);
    const result = await callApi(() => api.client.DELETE('/floors/{floorId}', { params: { path: { floorId: floor.id } } }));
    setIsDeleting(false);
    setDeleting(null);
    if (result.ok || result.error.code === 'not_found') setGoneId(floor.id);
    if (!result.ok) {
      refused(result.error);
      return;
    }
    void list.refresh();
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    void add.submit();
  }

  const moveButton = (floor: Floor, step: 1 | -1, isAtEnd: boolean) => (
    <IconButton
      ref={(button) => {
        if (button) moveButtons.current.set(`${step}:${floor.id}`, button);
      }}
      type="button"
      variant="quiet"
      className={step === 1 ? styles.floorUp : undefined}
      aria-label={intl.formatMessage({ id: step === 1 ? 'house.floors.up' : 'house.floors.down' }, { name: floor.name })}
      // Not disabled: the focus stays on a button whose floor reached the end.
      aria-disabled={isAtEnd || undefined}
      onPress={() => move(floor.id, step)}
    >
      <ChevronDownIcon size="sm" />
    </IconButton>
  );

  let rows;
  if (list.state.status === 'error') {
    rows = <ErrorAlert error={list.state.error} onRetry={() => void list.refresh()} />;
  } else if (list.state.status === 'loading') {
    rows = <SkeletonList rows={2} statusText={intl.formatMessage({ id: 'house.loading' })} slowMessage={intl.formatMessage({ id: 'house.slowLoading' })} onRetry={list.retry} />;
  } else if (floors.length === 0) {
    rows = <p>{intl.formatMessage({ id: 'house.floors.empty' })}</p>;
  } else {
    rows = (
      <GridList
        aria-label={intl.formatMessage({ id: 'house.floors.title' })}
        className={styles.floorRows!}
        // The buttons are reached with Tab; the arrows move between rows.
        keyboardNavigationBehavior="tab"
        dragAndDropHooks={dragAndDropHooks}
        items={floors.map((floor, index) => ({ ...floor, index })).reverse()}
      >
        {({ index, ...floor }) => (
          <GridListItem id={floor.id} textValue={floor.name} className={styles.floorRow!}>
            <RacButton slot="drag" className={styles.floorGrip!} aria-label={intl.formatMessage({ id: 'house.floors.drag' }, { name: floor.name })}>
              <GripVerticalIcon size="sm" />
            </RacButton>
            <span className={styles.floorName}>{floor.name}</span>
            <span className={styles.floorActions}>
              {moveButton(floor, 1, index === floors.length - 1)}
              {moveButton(floor, -1, index === 0)}
              <IconButton type="button" variant="quiet" aria-label={intl.formatMessage({ id: 'house.floors.rename' }, { name: floor.name })} onPress={() => setRenaming(floor)}>
                <PencilIcon size="sm" />
              </IconButton>
              <IconButton type="button" variant="quiet" aria-label={intl.formatMessage({ id: 'house.floors.delete' }, { name: floor.name })} onPress={() => setDeleting(floor)}>
                <TrashIcon size="sm" />
              </IconButton>
            </span>
          </GridListItem>
        )}
      </GridList>
    );
  }

  return (
    <DialogSurface isOpen isDismissable onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogHead title={intl.formatMessage({ id: 'house.floors.title' })} onClose={onClose} />
      <div className={fieldStyles.fields}>
        {failure ? <FormAlert count={1} body={failure.message} details={failure.details} /> : null}
        {rows}
        {add.formError ? <FormAlert count={1} body={add.formError.message} details={add.formError.details} /> : null}
        <form className={styles.floorAdd} onSubmit={submit} noValidate>
          <TextField
            ref={nameRef}
            label={intl.formatMessage({ id: 'house.floors.new' })}
            value={add.name}
            onChange={add.setName}
            error={add.fieldErrors.name}
            autoComplete="off"
          />
          <Button type="submit" variant="secondary" isPending={add.isSaving}>
            {intl.formatMessage({ id: 'house.floors.add' })}
          </Button>
        </form>
      </div>
      {renaming ? (
        <RenameFloor
          floor={renaming}
          onClose={() => setRenaming(null)}
          onSaved={() => {
            setRenaming(null);
            setFailure(null);
            void list.refresh();
          }}
          onGone={() => {
            setRenaming(null);
            setFailure({ message: intl.formatMessage({ id: 'house.floors.changed' }) });
            setGoneId(renaming.id);
            void list.refresh();
          }}
        />
      ) : null}
      {deleting ? (
        <ConfirmDialog
          isOpen
          title={intl.formatMessage({ id: 'house.floors.deleteTitle' }, { name: deleting.name })}
          description={intl.formatMessage({ id: 'house.floors.deleteBody' })}
          confirmLabel={intl.formatMessage({ id: 'house.floors.deleteConfirm' })}
          isConfirming={isDeleting}
          onConfirm={() => void remove(deleting)}
          onCancel={() => setDeleting(null)}
        />
      ) : null}
    </DialogSurface>
  );
}

function RenameFloor({ floor, onClose, onSaved, onGone }: {
  readonly floor: Floor;
  readonly onClose: () => void;
  readonly onSaved: () => void;
  readonly onGone: () => void;
}) {
  const intl = useIntl();
  const { api } = useSession();
  const { nameRef, ...form } = useNameDescriptionDialog<Floor, Schemas['FloorName']>({
    isOpen: true,
    initial: { name: floor.name, description: '' },
    mode: 'update',
    limits: LIMITS,
    messages: MESSAGES,
    update: api ? (body) => callApi(() => api.client.PATCH('/floors/{floorId}', { params: { path: { floorId: floor.id } }, body })) : null,
    onSaved,
    onClose,
    onGone,
  });
  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: 'house.floors.renameTitle' })}
      description={null}
      confirmLabel={intl.formatMessage({ id: 'common.action.save' })}
      confirmVariant="primary"
      isConfirming={form.isSaving}
      error={form.formError}
      initialFocusRef={nameRef}
      onConfirm={() => void form.submit()}
      onCancel={onClose}
    >
      <TextField
        ref={nameRef}
        label={intl.formatMessage({ id: 'common.field.name' })}
        value={form.name}
        onChange={form.setName}
        isDisabled={form.isSaving}
        error={form.fieldErrors.name}
        autoComplete="off"
      />
    </ConfirmDialog>
  );
}
