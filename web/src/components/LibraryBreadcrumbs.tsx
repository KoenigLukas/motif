import {
  Breadcrumb,
  Breadcrumbs as RacBreadcrumbs,
  Button as RacButton,
  Link as RacLink,
  Menu,
  MenuItem,
  MenuTrigger,
  Popover,
} from 'react-aria-components';
import { BackIcon } from '../icons';
import { EllipsisIcon } from '../icons/library';
import { useIntl } from 'react-intl';
import { Button } from './Button';
import { joinClasses } from './classNames';
import overlay from './Overlay.module.css';
import styles from './LibraryBreadcrumbs.module.css';

export interface LibraryCrumb {
  /** Display name of the level (a library or a folder), never a path. */
  name: string;
}

export interface LibraryBreadcrumbsProps {
  /** Levels from the library root to the current folder; the last one is the current folder. */
  trail: readonly LibraryCrumb[];
  /** Go straight to the level at this index of `trail`. */
  onNavigate: (index: number) => void;
  /** Levels shown before the middle ones fold into "More". Default 4. */
  maxLevels?: number;
  className?: string;
}

/**
 * Desktop: a breadcrumb trail whose middle levels fold into a "More" menu beyond four levels.
 * Phone: a Back button naming the parent and the trail as one wrapping text line. The two
 * variants are switched by CSS (768 px); the hidden one is display:none, so it is not announced.
 */
export function LibraryBreadcrumbs({
  trail,
  onNavigate,
  maxLevels = 4,
  className,
}: LibraryBreadcrumbsProps) {
  const intl = useIntl();
  if (trail.length === 0) {
    return null;
  }
  const last = trail.length - 1;
  const folded = trail.length > maxLevels;
  // Folded: first level, "More" (levels 1 .. last-2), then the last two levels.
  const foldedFrom = 1;
  const foldedTo = last - 2;
  const visible: Array<{ index: number } | 'more'> = [];
  trail.forEach((_, index) => {
    if (folded && index >= foldedFrom && index <= foldedTo) {
      if (index === foldedFrom) {
        visible.push('more');
      }
      return;
    }
    visible.push({ index });
  });
  const parent = last > 0 ? trail[last - 1]?.name : undefined;

  return (
    <div className={[styles.root, className].filter(Boolean).join(' ')}>
      <nav aria-label={intl.formatMessage({ id: 'components.library.path' })} className={styles.desktop}>
        <RacBreadcrumbs className={styles.list}>
          {visible.map((entry) =>
            entry === 'more' ? (
              <Breadcrumb key="more" className={styles.item}>
                <MenuTrigger>
                  <RacButton aria-label={intl.formatMessage({ id: 'components.library.foldedMore' })} className={styles.more}>
                    <EllipsisIcon size="sm" />
                    <span>{intl.formatMessage({ id: 'common.action.more' })}</span>
                  </RacButton>
                  <Popover className={joinClasses(overlay.menu, styles.popover)}>
                    <Menu
                      aria-label={intl.formatMessage({ id: 'components.library.foldedMore' })}
                      className={styles.menu}
                      onAction={(key) => onNavigate(Number(key))}
                    >
                      {trail.slice(foldedFrom, foldedTo + 1).map((crumb, offset) => (
                        <MenuItem
                          key={foldedFrom + offset}
                          id={String(foldedFrom + offset)}
                          className={overlay.menuItem}
                          textValue={crumb.name}
                        >
                          {crumb.name}
                        </MenuItem>
                      ))}
                    </Menu>
                  </Popover>
                </MenuTrigger>
              </Breadcrumb>
            ) : (
              <Breadcrumb key={entry.index} className={styles.item}>
                <RacLink
                  className={styles.link}
                  onPress={entry.index === last ? undefined : () => onNavigate(entry.index)}
                >
                  {trail[entry.index]?.name}
                </RacLink>
              </Breadcrumb>
            ),
          )}
        </RacBreadcrumbs>
      </nav>
      <div className={styles.phone}>
        {parent !== undefined ? (
          <Button variant="secondary" onPress={() => onNavigate(last - 1)}>
            <BackIcon size="sm" />
            {intl.formatMessage({ id: 'components.library.upTo' }, { name: parent })}
          </Button>
        ) : null}
        {/* One level down, the button and the page's title already say where this is. */}
        {trail.length > 2 ? (
          <nav aria-label={intl.formatMessage({ id: 'components.library.location' })}>
            <p className={styles.trailText}>{trail.map((crumb) => crumb.name).join(' / ')}</p>
          </nav>
        ) : null}
      </div>
    </div>
  );
}
