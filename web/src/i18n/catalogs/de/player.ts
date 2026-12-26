import { translation } from '../../catalogTypes';
import type { player as en } from '../en/player';

export const player = translation<typeof en>()({
  'player.pane.label': 'Titel und Warteschlange von {name}',
  'player.skip.next': 'Nächster Titel in {name}',
  'player.skip.nextPending': 'Weiter zum nächsten Titel in {name}',
  'player.skip.previous': 'Vorheriger Titel in {name}',
  'player.skip.previousPending': 'Zurück zum vorherigen Titel in {name}',
  'player.skip.unconfirmed':
    '{count, plural, one {{who} hat} other {{who} haben}} den Wechsel nicht bestätigt. Es spielt vielleicht noch derselbe Titel.',

  'player.empty.lasts': 'Zuletzt gespielt',
  'player.empty.library': 'Zur Bibliothek',
});
