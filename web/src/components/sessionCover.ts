import type { PlaybackSession } from '../api';
import { API_BASE_PATH } from '../api/base';
import { coverUrl, type CoverPictureSize } from './CoverImage';

/**
 * The URL of the cover of what a playback plays, null when it has none: of a file from its library
 * (FR-AUDIO-021), of a phone's or a Spotify song from the playback itself (`getSessionCover`, FR-AUDIO-023,
 * FR-AUDIO-004). The one
 * place that knows where a playback's cover comes from: whoever shows one asks here, not the source. `size`
 * is that of a library cover; the others have one picture only.
 */
export function sessionCoverUrl(
  session: Pick<PlaybackSession, 'id' | 'file' | 'bluetoothTrack' | 'spotifyTrack'>,
  size: CoverPictureSize = 'small',
): string | null {
  const cover = session.file?.cover;
  if (cover) {
    return coverUrl(cover.libraryId, cover.itemId, size);
  }
  const coverId = session.bluetoothTrack?.coverId ?? session.spotifyTrack?.coverId;
  return coverId
    ? `${API_BASE_PATH}/playback/sessions/${encodeURIComponent(session.id)}/covers/${encodeURIComponent(coverId)}`
    : null;
}
