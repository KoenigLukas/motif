import type { ReactNode, Ref } from 'react';
import { Heading } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { CoverImage, AS_LEFT, Link } from '../../components';
import vhStyles from '../../components/visuallyHidden.module.css';
import { BackIcon } from '../../icons';
import styles from './FolderHeader.module.css';

/** A level above the open folder. */
export interface UpperLevel {
  readonly name: string;
  readonly href: string;
  /** Instead of "Up to" and the name, for a level that is no folder. */
  readonly label?: string;
}

export interface FolderHeaderProps {
  /** The open folder; at the top of a library: "Library". */
  readonly title: string;
  /** Said with the title, not drawn: the name of the library at its top. */
  readonly spoken?: string;
  readonly headingRef?: Ref<HTMLHeadingElement>;
  /** The levels above, the library first; none at the top of a library. */
  readonly above?: readonly UpperLevel[];
  /** The folder's own cover, when it has one. */
  readonly cover?: { readonly libraryId: string; readonly itemId: string } | null;
  /** In place of the cover: covers of several albums. */
  readonly art?: ReactNode;
  /** One line below the name: who, when, how long. */
  readonly line?: ReactNode;
  /** A state of the library, drawn after the title. */
  readonly mark?: ReactNode;
  /** Looks through the whole Library; at its top only. */
  readonly search?: ReactNode;
  /** What those who manage the library can do here. */
  readonly tools?: ReactNode;
  /** Play and "Add to queue". */
  readonly actions?: ReactNode;
}

/**
 * The head of the Library: the way back up, the name of the open folder as the `h1`, and its Play. The
 * heading stays in the page from folder to folder, so it can hold the focus while the next one loads.
 */
export function FolderHeader({ title, spoken, headingRef, above = [], cover = null, art, line, mark, search, tools, actions }: FolderHeaderProps) {
  const intl = useIntl();
  const parent = above[above.length - 1];
  return (
    <header className={styles.header}>
      {parent ? (
        <Link href={parent.href} routerOptions={AS_LEFT} className={styles.back} aria-label={parent.label ?? intl.formatMessage({ id: 'components.library.upTo' }, { name: parent.name })}>
          <BackIcon size="sm" />
          <span>{parent.name}</span>
        </Link>
      ) : null}
      <div className={styles.row}>
        {cover ? <CoverImage libraryId={cover.libraryId} itemId={cover.itemId} size="large" className={styles.cover} /> : art ? <span className={styles.cover}>{art}</span> : null}
        <div className={styles.words}>
          <Heading ref={headingRef} level={1} tabIndex={-1} className={styles.title}>
            {title}
            {spoken ? <span className={vhStyles.visuallyHidden}>: {spoken}</span> : null}
            {mark}
          </Heading>
          {line ? <p className={styles.line}>{line}</p> : null}
          {/* One level down the way back already says where this is. */}
          {above.length > 1 ? (
            <nav className={styles.path} aria-label={intl.formatMessage({ id: 'components.library.path' })}>
              {above.map(({ name, href }, index) => (
                <span key={href} className={styles.level}>
                  {index > 0 ? <span aria-hidden="true">/</span> : null}
                  <Link href={href} routerOptions={AS_LEFT} className={styles.levelLink}>
                    {name}
                  </Link>
                </span>
              ))}
            </nav>
          ) : null}
        </div>
        {search ? <div className={styles.search}>{search}</div> : null}
        {tools ? <div className={styles.tools}>{tools}</div> : null}
        {actions ? <div className={styles.actions}>{actions}</div> : null}
      </div>
    </header>
  );
}
