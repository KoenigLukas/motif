import { translation } from '../../catalogTypes';
import type { home as en } from '../en/home';

export const home = translation<typeof en>()({
  'home.list.label': 'Orte',
  'home.list.count': '{count, plural, one {# Ort} other {# Orte}}',
  'home.list.loading': 'Deine Orte werden geladen.',
  'home.list.slowLoading': 'Deine Orte sind noch nicht geladen.',
  'home.list.search': 'Suchen',
  'home.list.searchStatus': '{shown, number} von {total, plural, one {# Ort} other {# Orten}}',
  'home.list.noMatch': 'Nichts passt zu „{query}“.',
  'home.list.empty': 'Noch keine Räume.',
  'home.list.emptyUserBody': 'Räume und Lautsprecher erscheinen hier, sobald dir jemand Zugriff gibt.',

  'home.create.label': 'Erstellen',
  'home.create.room': 'Raum',
  'home.create.speakerGroup': 'Lautsprechergruppe',

  'home.error.room': 'Die Räume konnten nicht geladen werden.',
  'home.error.speakerGroup': 'Die Lautsprechergruppen konnten nicht geladen werden.',
  'home.error.speaker': 'Die Lautsprecher ohne Raum konnten nicht geladen werden.',

  'home.card.playHere': 'Hier abspielen',
  'home.card.playHereName': 'Hier abspielen: {name}',
  'home.card.lastPlayed': 'Zuletzt gespielt:',
  'home.card.offline': '{offline, number} von {total, number} offline',
  'home.card.off': '{count, plural, one {Lautsprecher ist aus} other {Lautsprecher sind aus}}',
  'home.card.inUse': 'In Benutzung',
  'home.card.noSpeakers': 'Noch keine Lautsprecher',
  'home.card.from': 'Musik aus {name}',
  'home.card.playsIn': '{name}: {title}',
  'home.card.partFrom':
    '{kind, select, speaker {Nur {name} spielt} other {{held, number} von {total, number} Lautsprechern {held, plural, one {spielt} other {spielen}} mit {name}}}',
});
