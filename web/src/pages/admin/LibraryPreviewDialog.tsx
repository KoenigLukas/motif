import { Heading } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { Button, DialogSurface } from '../../components';
import overlay from '../../components/Overlay.module.css';
import { LibraryBrowserPane } from '../libraries';
import styles from './LibraryDialogs.module.css';
import type { Library } from '../../api';

export interface LibraryPreviewDialogProps {
  /** The library as it was when the dialog opened. */
  readonly library: Library;
  readonly onClose: () => void;
}

/**
 * "Files in Music" (browse-library BL-14): the pane in `preview` mode over /admin/libraries, on the
 * shared glass surface (a bottom card on a phone). No selection and no Start; Close is the only
 * button. Focus returns to the row's "More actions" button. The path of the library is not shown
 * (LB-15).
 */
export function LibraryPreviewDialog({ library, onClose }: LibraryPreviewDialogProps) {
  const intl = useIntl();
  const title = intl.formatMessage({ id: 'admin.libraries.preview.title' }, { name: library.name });
  return (
    <DialogSurface
      isOpen
      isDismissable
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
      aria-label={title}
      surfaceClassName={styles.previewModal}
    >
      {() => (
        <>
          <Heading slot="title" level={2} className={overlay.title}>
            {title}
          </Heading>
          {/* No onClose: the dialog's own Close is the only button (BL-14). */}
          <LibraryBrowserPane mode="preview" libraryId={library.id} />
          <div className={styles.previewActions}>
            <Button variant="secondary" onPress={onClose}>
              {intl.formatMessage({ id: 'common.action.close' })}
            </Button>
          </div>
        </>
      )}
    </DialogSurface>
  );
}
