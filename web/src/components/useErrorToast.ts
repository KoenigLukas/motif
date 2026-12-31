import { useCallback } from 'react';
import { useIntl } from 'react-intl';
import { apiErrorTexts, type NormalizedApiError } from '../errors';
import { useToast } from './Toast';

/** Tells of a refused or failed request as a message: what happened, and what helps where the catalogue knows it. */
export function useErrorToast(): (error: NormalizedApiError) => void {
  const intl = useIntl();
  const { addToast } = useToast();
  return useCallback(
    (error) => {
      const { message, recovery } = apiErrorTexts(intl, error);
      addToast({ variant: 'danger', title: message, ...(recovery ? { body: recovery } : {}) });
    },
    [intl, addToast],
  );
}
