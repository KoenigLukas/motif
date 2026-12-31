import type { PlaylistFile } from '../../api';

/** What a file picker offers: the endings for a computer, the types for a phone. */
export const PLAYLIST_FILE_TYPES = '.m3u,.m3u8,audio/x-mpegurl,audio/mpegurl,application/vnd.apple.mpegurl';

/** Reads an .m3u file. Older programs write it in the Windows alphabet instead of UTF-8. */
export async function readPlaylistFile(file: File): Promise<PlaylistFile> {
  const bytes = await file.arrayBuffer();
  let text: string;
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    text = new TextDecoder('windows-1252').decode(bytes);
  }
  return { name: file.name.replace(/\.[^.]+$/, '').trim().slice(0, 100) || file.name, text };
}

/** Hands the file to the browser's downloads. */
export function savePlaylistFile({ name, text }: PlaylistFile) {
  const url = URL.createObjectURL(new Blob([text], { type: 'audio/x-mpegurl' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = `${name.replace(/[\\/:*?"<>|]/g, '-')}.m3u8`;
  link.click();
  // Some browsers read the address after the click.
  window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
}
