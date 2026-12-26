import { useIntl } from 'react-intl';
import { StateScene } from '../../components';
import { catalogueMessage } from '../../errors';

/** Page not found for an unknown or malformed item ID (E9), with the way back to the list. */
export function MissingItemState({
  listHref,
  listLabel,
  message,
}: {
  listHref: string;
  listLabel: string;
  /** Replaces the generic not-found sentence. */
  message?: string;
}) {
  const intl = useIntl();
  return (
    <StateScene
      art="orb"
      level={1}
      title={intl.formatMessage({ id: 'errors.unknownRoute.heading' })}
      text={message ?? catalogueMessage(intl, 'not_found')}
      action={{ label: listLabel, href: listHref }}
    />
  );
}
