import type { AreaMessages } from '../../catalogTypes';

export const player = {
  'player.pane.label': 'Song and queue of {name}',
  // Next and Previous of a phone, which has songs and no files
  'player.skip.next': 'Next song on {name}',
  'player.skip.nextPending': 'Going to the next song on {name}',
  'player.skip.previous': 'Previous song on {name}',
  'player.skip.previousPending': 'Going to the previous song on {name}',
  'player.skip.unconfirmed': "{who} didn't confirm the skip. It may still play the same song.",

  'player.empty.lasts': 'Played last',
  'player.empty.library': 'Go to Library',
} satisfies AreaMessages<'player'>;
