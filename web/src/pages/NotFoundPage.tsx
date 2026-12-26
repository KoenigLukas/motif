import { useIntl } from 'react-intl';
import { MissingItemState } from './shared/MissingItemState';

export interface NotFoundPageProps {
  readonly variant?: 'route' | 'item';
  /**
   * Where the recovery link goes. The default is Home, the start page; the /libraries routes name
   * the Library where the caller has the entry (LF-3).
   */
  readonly recovery?: 'libraries' | 'rooms';
}

export function NotFoundPage({ variant = 'route', recovery = 'rooms' }: NotFoundPageProps) {
  const intl = useIntl();
  return (
    <MissingItemState
      listHref={recovery === 'libraries' ? '/libraries' : '/rooms'}
      listLabel={intl.formatMessage({
        id: recovery === 'libraries' ? 'libraries.files.goToLibraries' : 'errors.unknownRoute.recovery',
      })}
      message={intl.formatMessage({
        id: variant === 'item' ? 'errors.notFound.message' : 'errors.unknownRoute.body',
      })}
    />
  );
}
