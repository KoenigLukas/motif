import { useId, type ReactNode, type Ref } from 'react';
import { Heading } from 'react-aria-components';
import { ChevronRightIcon } from '../icons';
import type { Light } from '../theme/bounds';
import { joinClasses } from './classNames';
import { Link } from './Link';
import { Pane, type SurfaceProps } from './Pane';
import { Plate } from './Plate';
import styles from './SectionPane.module.css';

export interface SectionPaneProps extends Omit<SurfaceProps, 'as' | 'light' | 'low' | 'title'> {
  /** The heading (`h2`). Left out, the pane has no head; name it with `aria-label` then. */
  readonly title?: string;
  /** A symbol before the title. */
  readonly lead?: ReactNode;
  /** A signal after the title, for example the level mark of a room that plays. */
  readonly mark?: ReactNode;
  /** The whole head opens this page. */
  readonly to?: string;
  /** The one action of the section, at the end of the head. */
  readonly tool?: ReactNode;
  /** The light of what plays here (`usePlacePlayback`). Without one the pane is gray: colour means music. */
  readonly lit?: Light | null;
  /** That music is paused or awaited: the same light, lower. */
  readonly low?: boolean;
  /** Id of the heading, when something else on the page names itself by it. */
  readonly headingId?: string;
  /** The heading can take the focus. */
  readonly headingRef?: Ref<HTMLHeadingElement>;
  readonly children?: ReactNode;
}

/** A section of a page as a pane of glass: its heading, one tool, and its rows or fields. */
export function SectionPane({
  title, lead, mark, to, tool, lit = null, low = false, headingId, headingRef, className, children, ...rest
}: SectionPaneProps) {
  const ownId = useId();
  const id = headingId ?? ownId;
  const words = (
    <>
      {lead ? <span className={styles.lead} aria-hidden="true">{lead}</span> : null}
      <span className={styles.name}>{title}</span>
    </>
  );
  const content = (
    <>
      {title ? (
        <div className={styles.head}>
          <Heading ref={headingRef} level={2} tabIndex={-1} id={id} className={styles.title}>
            {to ? (
              <Link href={to} className={styles.open}>
                {words}
              </Link>
            ) : (
              words
            )}
          </Heading>
          {mark}
          {to ? <ChevronRightIcon size="sm" className={styles.chevron} /> : null}
          {tool ? <div className={styles.tool}>{tool}</div> : null}
        </div>
      ) : null}
      {children}
    </>
  );
  const surface = {
    ...rest,
    as: 'section' as const,
    'aria-labelledby': title ? id : rest['aria-labelledby'],
    className: joinClasses(styles.pane, className),
  };
  return lit ? <Pane {...surface} light={lit} low={low}>{content}</Pane> : <Plate {...surface}>{content}</Plate>;
}
