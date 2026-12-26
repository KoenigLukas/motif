import { useEffect, useRef } from 'react';
import { useIntl } from 'react-intl';
import { useRouteError } from 'react-router';
import { FullPageState, SkipLink } from '../components';
import { usePageTitle } from '../hooks/usePageTitle';

/**
 * The `errorElement` of the data router's splat route (FEAT-078): a render error anywhere below
 * the router shows this localized full-page state with Reload instead of React Router's English
 * default screen and its stack trace. It renders outside `MotifApp`, so it uses only the locale
 * (provided above the router) and no session, theme or toast context. The error goes to the
 * console for whoever debugs it; the screen shows no technical detail.
 */
export function RouteErrorScreen() {
  const intl = useIntl();
  const error = useRouteError();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const title = intl.formatMessage({ id: 'errors.renderError.heading' });
  usePageTitle(title);

  useEffect(() => {
    console.error(error);
    headingRef.current?.focus();
  }, [error]);

  return (
    <>
      <SkipLink />
      <FullPageState
        ref={headingRef}
        showBrandHeader
        title={title}
        body={intl.formatMessage({ id: 'errors.renderError.body' })}
        secondaryText={intl.formatMessage({ id: 'errors.renderError.guidance' })}
        action={{
          label: intl.formatMessage({ id: 'errors.renderError.reload' }),
          onPress: () => {
            window.location.reload();
          },
        }}
      />
    </>
  );
}
