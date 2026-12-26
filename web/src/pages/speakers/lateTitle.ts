import type { IntlShape } from 'react-intl';

/**
 * The title of a toast that tells the answer of a request after its row has left the page: it names the
 * speaker, unless the text does already.
 */
export function lateTitle(intl: IntlShape, speakerName: string, text: string): string {
  return text.includes(speakerName) ? text : intl.formatMessage({ id: 'speakers.late' }, { name: speakerName, text });
}
