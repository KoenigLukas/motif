import type { IntlShape } from 'react-intl';

export type ProvenanceKind = 'direct' | 'userGroup' | 'room' | 'speakerGroup' | 'administrator';

export interface ProvenanceSource {
  kind: ProvenanceKind;
  /** Name of the user group, room or speaker group; never an ID. Without it a generic text is used. */
  name?: string;
  /** Link target of the named source (a user group screen, for example). */
  href?: string;
  /**
   * Which rights this source gives, in words, for example "(can play and manage)" (flow ER-2,
   * D-206). Plain text, never colour alone.
   */
  rights?: string;
}

/** Text of one source of a right, for example "Through user group Kids" (flow ER-2). */
export function provenanceText(intl: IntlShape, source: ProvenanceSource): string {
  const { name } = source;
  switch (source.kind) {
    case 'direct':
      return intl.formatMessage({ id: 'components.rights.direct' });
    case 'administrator':
      return intl.formatMessage({ id: 'components.rights.administrator' });
    case 'userGroup':
      return name
        ? intl.formatMessage({ id: 'components.rights.throughUserGroup' }, { name })
        : intl.formatMessage({ id: 'components.rights.throughAUserGroup' });
    case 'room':
      return name
        ? intl.formatMessage({ id: 'components.rights.throughRoom' }, { name })
        : intl.formatMessage({ id: 'components.rights.throughARoom' });
    case 'speakerGroup':
      return name
        ? intl.formatMessage({ id: 'components.rights.throughSpeakerGroup' }, { name })
        : intl.formatMessage({ id: 'components.rights.throughASpeakerGroup' });
  }
}
