import type { AreaMessages } from '../../catalogTypes';

/** Home: every room, speaker group and speaker without a room (FEAT-162). */
export const home = {
  'home.list.label': 'Places',
  'home.list.count': '{count, plural, one {# place} other {# places}}',
  'home.list.loading': 'Loading your places.',
  'home.list.slowLoading': 'Your places have not loaded yet.',
  'home.list.search': 'Search',
  'home.list.searchStatus': '{shown, number} of {total, plural, one {# place} other {# places}}',
  'home.list.noMatch': "Nothing matches ''{query}''.",
  'home.list.empty': 'No rooms yet.',
  'home.list.emptyUserBody': 'Rooms and speakers show up here once someone gives you access to them.',

  'home.create.label': 'Create',
  'home.create.room': 'Room',
  'home.create.speakerGroup': 'Speaker group',

  'home.error.room': 'The rooms could not be loaded.',
  'home.error.speakerGroup': 'The speaker groups could not be loaded.',
  'home.error.speaker': 'The speakers without a room could not be loaded.',

  // A card
  'home.card.playHere': 'Play here',
  'home.card.playHereName': 'Play here: {name}',
  'home.card.lastPlayed': 'Last played:',
  'home.card.offline': '{offline, number} of {total, number} offline',
  'home.card.off': '{count, plural, one {Speaker is off} other {Speakers are off}}',
  'home.card.inUse': 'In use',
  'home.card.noSpeakers': 'No speakers yet',
  'home.card.from': 'Music from {name}',
  'home.card.playsIn': '{name}: {title}',
  'home.card.partFrom':
    '{kind, select, speaker {Only {name} plays} other {{held, number} of {total, number} speakers {held, plural, one {plays} other {play}} with {name}}}',
} satisfies AreaMessages<'home'>;
