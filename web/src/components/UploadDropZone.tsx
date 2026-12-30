import { useRef, useState, type DragEvent } from 'react';
import { useIntl } from 'react-intl';
import { MAX_DROP_FILES, captureDrop, walkDroppedEntries, type DropWalk } from '../api/folderDrop';
import { UploadIcon } from '../icons';
import { Button } from './Button';
import styles from './UploadDropZone.module.css';

export interface UploadDropZoneProps {
  /** Files chosen with the button or dropped; `folders` names dropped folders (they are never uploaded). */
  onFiles: (files: File[], folders: string[]) => void;
  /**
   * Dropped or chosen folders, walked: the folders with their songs and covers, or `tooMany` when
   * there are more than `MAX_DROP_FILES` files (then nothing of the drop is passed on but this call).
   * Without it, a dropped folder is reported to `onFiles` by name as before.
   */
  onFolders?: (walk: DropWalk, droppedNames: string[]) => void;
  /** The folder the files go to, shown in the zone ("to Live"); omitted for the library root. */
  folderName?: string;
}

const ACCEPT =
  'audio/*,.mp3,.flac,.wav,.m4a,.aac,.ogg,.oga,.opus,image/jpeg,image/png,.jpg,.jpeg,.png';

function hasFiles(event: DragEvent): boolean {
  return Array.from(event.dataTransfer?.types ?? []).includes('Files');
}

/**
 * The drop zone and the "Upload files" button (FR-AUDIO-018, flow library-files LF-6). The button
 * is the whole keyboard path and the only control on a phone; the zone itself is not a tab stop.
 * Drag-over shows the accent border and the polite status "Drop to upload.".
 */
export function UploadDropZone({ onFiles, onFolders, folderName }: UploadDropZoneProps) {
  const intl = useIntl();
  const inputRef = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const depth = useRef(0);

  return (
    <div className={styles.wrapper}>
      <div
        className={over ? `${styles.zone} ${styles.zoneOver}` : styles.zone}
        data-testid="upload-drop-zone"
        onDragEnter={(event) => {
          if (hasFiles(event)) {
            event.preventDefault();
            depth.current += 1;
            setOver(true);
          }
        }}
        onDragOver={(event) => {
          if (hasFiles(event)) {
            event.preventDefault();
            event.dataTransfer.dropEffect = 'copy';
          }
        }}
        onDragLeave={() => {
          depth.current = Math.max(0, depth.current - 1);
          if (depth.current === 0) {
            setOver(false);
          }
        }}
        onDrop={(event) => {
          event.preventDefault();
          depth.current = 0;
          setOver(false);
          const drop = captureDrop(event.dataTransfer);
          const folderNames = drop.directories.map((directory) => directory.name);
          if (drop.directories.length === 0 || !onFolders) {
            // Without folder support the dropped folders keep the row error LF-9.
            const names = [...folderNames, ...drop.unwalkable];
            if (drop.files.length > 0 || names.length > 0) {
              onFiles(drop.files, names);
            }
            return;
          }
          // Folders: walk them first (the whole drop is refused above the file limit), then hand over.
          void walkDroppedEntries(drop.directories, MAX_DROP_FILES - drop.files.length).then(
            (walk) => {
              if (walk.tooMany) {
                onFolders(walk, folderNames);
                return;
              }
              if (drop.files.length > 0 || drop.unwalkable.length > 0) {
                onFiles(drop.files, drop.unwalkable);
              }
              onFolders(walk, folderNames);
            },
            () => {
              onFiles(drop.files, [...folderNames, ...drop.unwalkable]);
            },
          );
        }}
      >
        <p className={styles.text}>
          <strong>
            {over
              ? intl.formatMessage({ id: 'components.dropZone.over' })
              : folderName === undefined
                ? intl.formatMessage({ id: 'components.dropZone.idleRoot' })
                : intl.formatMessage({ id: 'components.dropZone.idle' }, { folder: folderName })}
          </strong>
        </p>
        {over && folderName !== undefined ? (
          <p className={styles.text}>{intl.formatMessage({ id: 'components.dropZone.overTarget' }, { folder: folderName })}</p>
        ) : null}
        <Button
          variant="secondary"
          onPress={() => {
            inputRef.current?.click();
          }}
        >
          <UploadIcon size="sm" />
          <span>{intl.formatMessage({ id: 'components.dropZone.button' })}</span>
        </Button>
        <input
          ref={inputRef}
          type="file"
          multiple
          accept={ACCEPT}
          className={styles.input}
          tabIndex={-1}
          aria-hidden="true"
          data-testid="upload-file-input"
          onChange={(event) => {
            const chosen = Array.from(event.target.files ?? []);
            event.target.value = '';
            if (chosen.length > 0) {
              onFiles(chosen, []);
            }
          }}
        />
      </div>
      <p role="status" className={styles.srStatus}>
        {over ? intl.formatMessage({ id: 'components.dropZone.over' }) : ''}
      </p>
      <p className={styles.hint}>{intl.formatMessage({ id: 'components.dropZone.coverHint' })}</p>
    </div>
  );
}
