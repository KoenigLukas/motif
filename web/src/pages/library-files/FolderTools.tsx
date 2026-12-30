import { useEffect, useRef } from 'react';
import { useIntl } from 'react-intl';
import { walkChosenFiles } from '../../api';
import { Button, type PlayAction, RowMenu, UploadDropZone, type RowMenuItem, type UploadDropZoneProps } from '../../components';
import { joinClasses } from '../../components/classNames';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import styles from './FolderTools.module.css';
import { useFileDrag } from './useFileDrag';

/** What this user may do in the open folder; an absent tool is not offered. */
export interface FolderToolsProps {
  readonly upload?: UploadDropZoneProps | undefined;
  /** "Add to queue" of the open folder, where a phone has no room for its button. */
  readonly append?: PlayAction | undefined;
  readonly onNewFolder?: (() => void) | undefined;
  readonly arrange?: { readonly isOn: boolean; readonly onChange: (isOn: boolean) => void } | undefined;
  readonly reset?: { readonly isDisabled: boolean; readonly onPress: () => void } | undefined;
  readonly onRemoveCover?: (() => void) | undefined;
  /** Nothing is in the folder yet: Upload has its word on a phone too. */
  readonly isEmpty?: boolean;
}

/** A browser that knows the attribute but still offers single files (iPhone before iOS 18.4) returns them without a folder. */
const canChooseFolder = () => 'webkitdirectory' in HTMLInputElement.prototype;

/** The menu button of the tools, which takes the focus back when one of their dialogs closes. */
export const toolsMenuButton = () => document.querySelector<HTMLElement>('[data-folder-menu]');

/**
 * The tools of the open folder, for most of them of those who manage the library: Upload, and a menu with the rest, "Upload folder" among it;
 * while the folder is arranged, "Done" stands in place of the menu. The drop zone of LF-6 is the Upload
 * button at rest; while files are dragged over the window it covers the page.
 */
export function FolderTools({ upload, append, onNewFolder, arrange, reset, onRemoveCover, isEmpty = false }: FolderToolsProps) {
  const intl = useIntl();
  const isDragging = useFileDrag(upload !== undefined);
  const { focusAfterDialog } = useFocusHelpers();
  const doneRef = useRef<HTMLButtonElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);
  const isArranging = arrange?.isOn ?? false;

  // "Arrange" may first have to read the saved order: the focus follows once the button is another one.
  const followsTo = useRef<boolean | null>(null);
  useEffect(() => {
    if (followsTo.current !== isArranging) return;
    followsTo.current = null;
    focusAfterDialog(() => (isArranging ? doneRef.current : toolsMenuButton()));
  }, [isArranging, focusAfterDialog]);
  const setArranging = (isOn: boolean) => {
    followsTo.current = isOn;
    arrange?.onChange(isOn);
  };

  const tools: RowMenuItem[] = [];
  if (append) {
    tools.push({ id: 'append', label: intl.formatMessage({ id: 'libraryPlay.addToQueue' }), isDisabled: Boolean(append.isDisabled || append.isPending) });
  }
  const onFolders = canChooseFolder() ? upload?.onFolders : undefined;
  if (onFolders) tools.push({ id: 'uploadFolder', label: intl.formatMessage({ id: 'libraries.files.uploadFolder' }), separatorBefore: tools.length > 0 });
  if (onNewFolder) tools.push({ id: 'newFolder', label: intl.formatMessage({ id: 'libraries.files.newFolder' }), separatorBefore: tools.length > 0 && !onFolders });
  if (arrange) tools.push({ id: 'arrange', label: intl.formatMessage({ id: 'libraries.files.arrange' }) });
  if (reset) {
    tools.push({ id: 'reset', label: intl.formatMessage({ id: 'libraries.files.resetOrder' }), isDisabled: reset.isDisabled });
  }
  if (onRemoveCover) {
    tools.push({ id: 'removeCover', label: intl.formatMessage({ id: 'libraries.files.removeCover' }), separatorBefore: true, destructive: true });
  }
  const run = (id: string) => {
    if (id === 'append') append?.onPress();
    else if (id === 'uploadFolder') folderInput.current?.click();
    else if (id === 'newFolder') onNewFolder?.();
    else if (id === 'arrange') setArranging(true);
    else if (id === 'reset') reset?.onPress();
    else onRemoveCover?.();
  };

  return (
    <div className={styles.tools}>
      {upload ? (
        <div className={joinClasses(styles.upload, isDragging && styles.dropping, isEmpty && styles.worded)} data-worded={isEmpty || undefined}>
          <UploadDropZone {...upload} />
        </div>
      ) : null}
      {onFolders ? (
        <input
          ref={folderInput}
          type="file"
          multiple
          {...{ webkitdirectory: '' }}
          hidden
          data-testid="upload-folder-input"
          onChange={(event) => {
            const { walk, names, files } = walkChosenFiles(Array.from(event.target.files ?? []));
            event.target.value = '';
            if (files.length > 0 && !walk.tooMany) upload?.onFiles(files, []);
            if (walk.tooMany || names.length > 0) onFolders(walk, [...names]);
          }}
        />
      ) : null}
      {isArranging ? (
        <Button ref={doneRef} variant="primary" onPress={() => setArranging(false)}>
          {intl.formatMessage({ id: 'common.action.done' })}
        </Button>
      ) : tools.length > 0 ? (
        <span className={styles.menu}>
          <RowMenu
            label={intl.formatMessage({ id: 'libraries.files.tools' })}
            items={tools}
            onAction={run}
            triggerProps={{ 'data-folder-menu': '' }}
          />
        </span>
      ) : null}
    </div>
  );
}
