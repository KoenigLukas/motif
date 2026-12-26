import type { IntlShape } from 'react-intl';
import type { PlaybackAbilities } from './PlaybackBarAbilities';

/** The name of Next or Previous at `target`, also while it runs: a queue goes on to a file, a phone to a song. */
export function skipName(
  intl: IntlShape,
  { skips }: Pick<PlaybackAbilities, 'skips'>,
  control: 'next' | 'previous',
  isPending: boolean,
  target: string,
): string {
  if (skips === 'song') {
    return intl.formatMessage({ id: isPending ? `player.skip.${control}Pending` : `player.skip.${control}` }, { name: target });
  }
  return control === 'next'
    ? intl.formatMessage({ id: `shell.fileControl.name.${isPending ? 'nexting' : 'next'}` }, { hasOrigin: 'true', origin: target })
    : intl.formatMessage(
        { id: isPending ? 'components.transport.goingPreviousName' : 'components.transport.previousName' },
        { target },
      );
}
