import { memo, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { isRetryable, type UploadFailure, type UploadItem } from '../api/uploadQueue';
import { apiErrorTexts } from '../errors';
import { CheckIcon } from '../icons';
import { Button } from './Button';
import styles from './UploadList.module.css';

export interface UploadListProps {
  items: readonly UploadItem[];
  onCancel: (id: string) => void;
  onRetry: (id: string) => void;
  onClearFinished: () => void;
}

/** The text of a failed row (design E1 to E9, LF-9). Exported for the page's own alerts. */
export function uploadFailureText(intl: IntlShape, failure: UploadFailure, name: string): string {
  if (failure.kind === 'invalidName') {
    return intl.formatMessage({
      id: failure.reason === 'tooLong' ? 'components.upload.error.nameTooLong' : 'components.upload.error.invalidName',
    });
  }
  if (failure.kind === 'folder') {
    return intl.formatMessage({ id: 'components.upload.error.folder' });
  }
  if (failure.kind === 'tooMany') {
    return intl.formatMessage({ id: 'components.upload.error.tooMany' }, { limit: failure.limit });
  }
  const { error } = failure;
  if (error.kind === 'network' || (error.kind === 'unknown_http' && error.status >= 500)) {
    return intl.formatMessage({ id: 'components.upload.error.connection' }, { name });
  }
  if (error.kind === 'catalogue') {
    switch (error.code) {
      case 'name_taken':
        if (failure.subject === 'folder') {
          return intl.formatMessage({ id: 'components.upload.error.folderNameTaken' }, { name });
        }
        return intl.formatMessage({ id: 'components.upload.error.nameTaken' }, { name });
      case 'item_unsupported':
        return intl.formatMessage({ id: 'components.upload.error.itemUnsupported' }, { name });
      case 'body_too_large':
        return intl.formatMessage({ id: 'components.upload.error.bodyTooLarge' }, { name });
      case 'storage_full':
        return intl.formatMessage({ id: 'components.upload.error.storageFull' });
      case 'library_read_only':
        return intl.formatMessage({ id: 'components.upload.error.readOnly' });
      case 'forbidden':
        return intl.formatMessage({ id: 'components.upload.error.forbidden' });
      case 'library_unavailable':
        return intl.formatMessage({ id: 'components.upload.error.libraryUnavailable' });
      case 'rate_limited':
        return intl.formatMessage({ id: 'components.upload.error.rateLimited' });
      case 'validation_failed':
        return error.details.fields?.some((field) => field.field === 'name')
          ? intl.formatMessage({ id: 'components.upload.error.invalidName' })
          : intl.formatMessage({ id: 'components.upload.error.other' }, { name });
      case 'internal_error':
      case 'database_unavailable':
        return intl.formatMessage({ id: 'components.upload.error.connection' }, { name });
      default:
        break;
    }
  }
  return `${intl.formatMessage({ id: 'components.upload.error.other' }, { name })} ${apiErrorTexts(intl, error).message}`;
}

/** A file size in B, KB, MB or GB with at most one decimal. */
export function formatUploadSize(intl: IntlShape, bytes: number): string {
  const number = (value: number): string => intl.formatNumber(value, { maximumFractionDigits: value < 10 ? 1 : 0 });
  if (bytes < 1024) {
    return intl.formatMessage({ id: 'components.upload.size.bytes' }, { value: intl.formatNumber(bytes) });
  }
  if (bytes < 1024 * 1024) {
    return intl.formatMessage({ id: 'components.upload.size.kilobytes' }, { value: number(bytes / 1024) });
  }
  if (bytes < 1024 * 1024 * 1024) {
    return intl.formatMessage({ id: 'components.upload.size.megabytes' }, { value: number(bytes / (1024 * 1024)) });
  }
  return intl.formatMessage({ id: 'components.upload.size.gigabytes' }, { value: number(bytes / (1024 * 1024 * 1024)) });
}

/** Drawn again only when its own file changed: the queue keeps the other items as they are. */
const UploadRow = memo(function UploadRow({
  item,
  onCancel,
  onRetry,
}: {
  item: UploadItem;
  onCancel: (id: string) => void;
  onRetry: (id: string) => void;
}) {
  const intl = useIntl();
  const rowRef = useRef<HTMLLIElement>(null);
  const { state } = item;
  const folder = item.target.folderName;
  const active = state.kind === 'waiting' || state.kind === 'uploading' || state.kind === 'rateWait';
  const failed = state.kind === 'failed';
  const showRetry = isRetryable(state);

  let status;
  if (state.kind === 'waiting' && state.isInterrupted) {
    status = intl.formatMessage({ id: 'components.upload.interrupted' });
  } else if (state.kind === 'waiting') {
    status =
      folder === undefined
        ? intl.formatMessage({ id: 'components.upload.waiting' })
        : intl.formatMessage({ id: 'components.upload.waitingTo' }, { folder });
  } else if (state.kind === 'uploading') {
    status = (
      <>
        <progress
          className={styles.progress}
          max={100}
          value={state.percent}
          aria-label={intl.formatMessage({ id: 'components.upload.progressLabel' }, { name: item.name })}
        />
        <span>{intl.formatMessage({ id: 'components.upload.uploading' }, { percent: state.percent })}</span>
      </>
    );
  } else if (state.kind === 'rateWait') {
    status = intl.formatMessage({ id: 'components.upload.rateWait' }, { seconds: state.seconds });
  } else if (state.kind === 'done') {
    status = (
      <>
        <CheckIcon size="sm" aria-hidden="true" />
        <span>{intl.formatMessage({ id: 'components.upload.done' })}</span>
      </>
    );
  } else if (state.kind === 'cancelled') {
    // E9: rows stopped because Manage was lost say so instead of a bare "Cancelled."
    status =
      state.reason === 'rightsLost'
        ? intl.formatMessage({ id: 'components.upload.error.forbidden' })
        : intl.formatMessage({ id: 'components.upload.cancelled' });
  } else if (state.kind === 'stopped') {
    status = intl.formatMessage({ id: 'components.upload.stopped' });
  } else {
    status = (
      <span role="alert" className={styles.error}>
        {uploadFailureText(intl, state.failure, item.name)}
      </span>
    );
  }

  return (
    <li ref={rowRef} tabIndex={-1} className={failed ? `${styles.row} ${styles.rowError}` : styles.row} data-state={state.kind}>
      <span className={styles.name}>{item.name}</span>
      {item.size > 0 ? <span className={styles.size}>{formatUploadSize(intl, item.size)}</span> : null}
      <span className={styles.state}>{status}</span>
      <span className={styles.actions}>
        {active ? (
          <Button
            variant="secondary"
            aria-label={intl.formatMessage({ id: 'components.upload.cancelAria' }, { name: item.name })}
            onPress={() => {
              // The button is about to turn into text: keep keyboard focus on the row.
              rowRef.current?.focus();
              onCancel(item.id);
            }}
          >
            {intl.formatMessage({ id: 'components.upload.cancel' })}
          </Button>
        ) : null}
        {showRetry ? (
          <Button
            variant="secondary"
            aria-label={intl.formatMessage({ id: 'components.upload.retryAria' }, { name: item.name })}
            onPress={() => {
              // The button is about to turn into a progress row: keep keyboard focus on the row.
              rowRef.current?.focus();
              onRetry(item.id);
            }}
          >
            {intl.formatMessage({ id: 'components.upload.retry' })}
          </Button>
        ) : null}
      </span>
    </li>
  );
});

/**
 * The upload list (FR-AUDIO-018, FR-APP-017; flow library-files LF-7). One row per file with the
 * state text, a native progress bar with an accessible name, Cancel and Retry; one polite status
 * ("2 of 5 uploaded."). The same live region announces progress in 25 % steps and "<name> uploaded.".
 */
export function UploadList({ items, onCancel, onRetry, onClearFinished }: UploadListProps) {
  const intl = useIntl();
  const headingRef = useRef<HTMLHeadingElement>(null);
  // LF-7/LF-8: announce progress in 25 % steps (once per step and file) and "<name> uploaded.".
  // Derived while rendering from the previous items, so no effect is needed.
  const [tracker, setTracker] = useState<{
    items: readonly UploadItem[];
    seen: ReadonlyMap<string, { step: number; done: boolean }>;
    text: string;
  }>({ items: [], seen: new Map(), text: '' });
  let announcement = tracker.text;
  if (tracker.items !== items) {
    const seenNow = new Map<string, { step: number; done: boolean }>();
    const lines: string[] = [];
    for (const item of items) {
      const seen = { ...(tracker.seen.get(item.id) ?? { step: 0, done: false }) };
      if (item.state.kind === 'uploading') {
        const step = Math.floor(item.state.percent / 25);
        if (step > seen.step) {
          lines.push(
            intl.formatMessage(
              { id: 'components.upload.progressAnnounce' },
              { name: item.name, percent: Math.min(step * 25, 100) },
            ),
          );
          seen.step = step;
        }
      } else {
        seen.step = 0; // a retry announces its steps again
        if (item.state.kind === 'done' && !seen.done) {
          lines.push(intl.formatMessage({ id: 'components.upload.uploaded' }, { name: item.name }));
          seen.done = true;
        }
      }
      seenNow.set(item.id, seen);
    }
    announcement = lines.length > 0 ? lines.join(' ') : tracker.text;
    setTracker({ items, seen: seenNow, text: announcement });
  }

  if (items.length === 0) {
    return null;
  }
  const done = items.filter((item) => item.state.kind === 'done').length;
  const hasFinished = items.some(
    (item) => item.state.kind !== 'waiting' && item.state.kind !== 'uploading' && item.state.kind !== 'rateWait',
  );
  return (
    <section className={styles.section} aria-labelledby="upload-list-heading">
      <h3 id="upload-list-heading" ref={headingRef} tabIndex={-1} className={styles.heading}>
        {intl.formatMessage({ id: 'components.upload.heading' })}
      </h3>
      <div role="status" aria-atomic="false">
        <p className={styles.status}>
          {intl.formatMessage({ id: 'components.upload.status' }, { done, total: items.length })}
        </p>
        <span className={styles.srOnly}>{announcement}</span>
      </div>
      <ul className={styles.list} aria-label={intl.formatMessage({ id: 'components.upload.listLabel' })}>
        {items.map((item) => (
          <UploadRow key={item.id} item={item} onCancel={onCancel} onRetry={onRetry} />
        ))}
      </ul>
      {hasFinished ? (
        <Button
          variant="quiet"
          onPress={() => {
            // The button is about to go: keep keyboard focus in the list's section.
            headingRef.current?.focus();
            onClearFinished();
          }}
        >
          {intl.formatMessage({ id: 'components.upload.clearFinished' })}
        </Button>
      ) : null}
    </section>
  );
}
