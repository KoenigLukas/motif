import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type MusicSong, type MusicTagChange } from '../../api';
import { Alert, Button, DialogFoot, DialogHead, DialogSurface, TextField } from '../../components';
import { apiErrorTexts } from '../../errors';
import { useSession } from '../../session/SessionContext';
import styles from './Music.module.css';
import { refOf } from './musicText';
import { useSaved } from './useSaved';

const TEXTS = ['title', 'artist', 'album', 'albumArtist', 'genre'] as const;
const NUMBERS = ['year', 'trackNumber'] as const;
type TagField = (typeof TEXTS)[number] | (typeof NUMBERS)[number];

/** What all the songs say; empty where they differ. */
function common(songs: readonly MusicSong[], field: TagField): string {
  if (field === 'albumArtist') return '';
  const values = new Set(songs.map((song) => String(song[field] ?? '')));
  return values.size === 1 ? [...values][0]! : '';
}

export interface CorrectTagsDialogProps {
  readonly songs: readonly MusicSong[];
  readonly onClose: () => void;
  readonly onSaved: () => void;
}

/** Corrects what motif shows about one or more songs. The files stay as they are; "As in the files" takes it back. */
export function CorrectTagsDialog({ songs, onClose, onSaved }: CorrectTagsDialogProps) {
  const intl = useIntl();
  const { api } = useSession();
  const saved = useSaved(onSaved);
  const isOne = songs.length === 1;
  const fields: readonly TagField[] = isOne ? [...TEXTS, ...NUMBERS] : ['artist', 'album', 'albumArtist', 'genre', 'year'];
  const [before] = useState(() => Object.fromEntries(fields.map((field) => [field, common(songs, field)])) as Record<TagField, string>);
  const [values, setValues] = useState(before);
  const [error, setError] = useState<string | null>(null);
  const [isBusy, setIsBusy] = useState(false);

  const send = async (change: Omit<MusicTagChange, 'songs'>) => {
    if (!api || isBusy) return;
    setIsBusy(true);
    setError(null);
    const result = await callApi(() => api.client.PUT('/music/tags', { body: { songs: songs.map(refOf), ...change } }));
    setIsBusy(false);
    if (!result.ok) {
      setError(apiErrorTexts(intl, result.error).message);
      return;
    }
    saved(intl.formatMessage({ id: change.reset ? 'music.correct.reset' : 'music.correct.saved' }, { count: songs.length }));
    onSaved();
    onClose();
  };
  const changed = fields.filter((field) => values[field].trim() !== before[field]);
  const badNumber = NUMBERS.find((field) => changed.includes(field) && !/^\d{1,4}$/.test(values[field].trim()));
  const save = () => {
    const change: Record<string, string | number> = {};
    for (const field of changed) {
      const value = values[field].trim();
      change[field] = (NUMBERS as readonly string[]).includes(field) ? Number(value) : value;
    }
    void send(change);
  };
  return (
    <DialogSurface isOpen isDismissable onOpenChange={(isOpen) => !isOpen && onClose()}>
      <DialogHead
        title={isOne ? intl.formatMessage({ id: 'music.correct.title' }, { name: songs[0]!.title }) : intl.formatMessage({ id: 'music.correct.titleMany' }, { count: songs.length })}
        onClose={onClose}
      />
      {error ? <Alert variant="danger" title={error} /> : null}
      <form
        className={styles.fields}
        onSubmit={(event) => {
          event.preventDefault();
          if (changed.length > 0 && !badNumber) save();
        }}
      >
        {fields.map((field) => (
          <TextField
            key={field}
            label={intl.formatMessage({ id: `music.field.${field}` })}
            value={values[field]}
            onChange={(value) => setValues((held) => ({ ...held, [field]: value }))}
            {...((NUMBERS as readonly string[]).includes(field) ? { inputMode: 'numeric' as const, maxLength: 4, className: styles.short } : { maxLength: 300 })}
            {...(badNumber === field ? { error: intl.formatMessage({ id: 'music.correct.number' }) } : {})}
          />
        ))}
        <p className={styles.note}>{intl.formatMessage({ id: 'music.correct.note' }, { count: songs.length })}</p>
        <DialogFoot>
          <Button variant="quiet" onPress={() => void send({ reset: true })}>
            {intl.formatMessage({ id: 'music.correct.asInFiles' }, { count: songs.length })}
          </Button>
          <Button variant="primary" type="submit" isDisabled={changed.length === 0 || badNumber !== undefined} isPending={isBusy}>
            {intl.formatMessage({ id: 'common.action.save' })}
          </Button>
        </DialogFoot>
      </form>
    </DialogSurface>
  );
}
