import { useCallback, useEffect, useState } from 'react';
import { useIntl } from 'react-intl';
import { Alert } from './Alert';
import { joinClasses } from './classNames';
import { LogoMark } from './LogoMark';
import pageStyles from './PageLoading.module.css';
import { RollingBall, type RollingBallProps } from './RollingBall';
import styles from './Skeleton.module.css';
import vhStyles from './visuallyHidden.module.css';

export type SkeletonBlockVariant = 'line' | 'circle' | 'pill' | 'button' | 'picture';
export type SkeletonBlockWidth = 'short' | 'medium' | 'long' | 'full';

export interface SkeletonBlockProps {
  variant?: SkeletonBlockVariant;
  width?: SkeletonBlockWidth;
  /** The picture is a room on the way of the ball. */
  ball?: RollingBallProps | undefined;
  className?: string;
}

export function SkeletonBlock({
  variant = 'line',
  width = 'full',
  ball,
  className,
}: SkeletonBlockProps) {
  const showWidthClass = variant === 'line' || variant === 'pill';

  return (
    <span
      aria-hidden="true"
      className={joinClasses(
        styles.block,
        variant !== 'line' && styles[variant],
        showWidthClass && styles[width],
        ball && styles.room,
        className,
      )}
    >
      {ball ? <RollingBall {...ball} /> : null}
    </span>
  );
}

/** The shape of what is on its way: the head of a place, rows of one pane, tiles in two columns, or a page that is one picture. */
export type SkeletonShape = 'hero' | 'rows' | 'tiles' | 'page';

const SHAPE_COUNT: Record<SkeletonShape, number> = { hero: 1, rows: 5, tiles: 6, page: 0 };

export interface SkeletonListProps {
  statusText: string;
  shape?: SkeletonShape;
  /** How many rows or tiles; by default as many as the shape usually has. */
  rows?: number;
  slowAfterMs?: number;
  slowMessage?: string;
  onRetry?: () => void;
  className?: string;
}

/** Empty glass in the shape of what loads, through whose pictures one ball rolls (ADR 0192), with its status for screen readers. After 10 s it says so and offers Retry (M9). */
export function SkeletonList({
  statusText,
  shape = 'rows',
  rows = SHAPE_COUNT[shape],
  slowAfterMs = 10000,
  slowMessage,
  onRetry,
  className,
}: SkeletonListProps) {
  const intl = useIntl();
  const [isSlow, setIsSlow] = useState(false);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (slowAfterMs <= 0) {
      return;
    }
    const timer = window.setTimeout(() => {
      setIsSlow(true);
    }, slowAfterMs);
    return () => window.clearTimeout(timer);
  }, [slowAfterMs, attempt]);

  const handleRetry = useCallback(() => {
    setIsSlow(false);
    setAttempt((n) => n + 1);
    onRetry?.();
  }, [onRetry]);

  return (
    <div aria-busy="true" className={joinClasses(styles.container, className)}>
      <div role="status" className={vhStyles.visuallyHidden}>
        {statusText}
      </div>
      {isSlow ? (
        <Alert
          variant="warning"
          title={intl.formatMessage({ id: 'components.skeleton.slow' })}
          body={slowMessage}
          action={
            onRetry
              ? { label: intl.formatMessage({ id: 'common.action.retry' }), onPress: handleRetry }
              : undefined
          }
        />
      ) : null}
      {shape === 'page' ? <div className={pageStyles.loading}><LogoMark state="roll" className={pageStyles.logo} /></div> : null}
      {rows > 0 ? (
        <ul className={styles.bones} data-shape={shape} aria-hidden="true">
          {Array.from({ length: rows }, (_, index) => (
            <li key={index} className={styles.bone}>
              <SkeletonBlock variant={shape === 'rows' ? 'circle' : 'picture'} ball={{ at: index, of: rows }} />
              <div className={styles.lines}>
                <SkeletonBlock width={index % 3 === 1 ? 'medium' : 'long'} />
                <SkeletonBlock width={index % 2 === 0 ? 'short' : 'medium'} />
                {shape === 'hero' ? <SkeletonBlock variant="pill" width="full" /> : null}
              </div>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
