import { useRef } from 'react';
import { ErrorAlert, SkeletonList, type ErrorAlertProps } from '../../components';
import { mainHeading, scheduleFocus } from '../../hooks/useFocusHelpers';
import { useFocusLost } from './usePlaceState';
import vhStyles from '../../components/visuallyHidden.module.css';

/** The page of a place before it is there: its hero as breathing glass, or why it did not come. */
export function PlaceHeroLoading({
  title,
  error,
  statusText,
  slowMessage,
  onRetry,
}: {
  /** "Room": the heading until the name is known. */
  readonly title: string;
  readonly error: ErrorAlertProps['error'] | null;
  readonly statusText: string;
  readonly slowMessage: string;
  readonly onRetry: () => void;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  // The navigation put the focus on this heading: the name of the place takes it over.
  useFocusLost(boxRef, () => void scheduleFocus(mainHeading));
  return (
    <div ref={boxRef}>
      <h1 tabIndex={-1} className={vhStyles.visuallyHidden}>{title}</h1>
      {error ? (
        <ErrorAlert error={error} onRetry={onRetry} fills />
      ) : (
        <SkeletonList shape="hero" statusText={statusText} slowMessage={slowMessage} onRetry={onRetry} />
      )}
    </div>
  );
}
