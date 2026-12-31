import { Icon, type NamedIconProps } from './Icon';

/** Lucide: folder (a folder entry) */
export function FolderIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="folder" {...props}>
      <path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" />
    </Icon>
  );
}

/** Lucide: file-audio (an audio file entry) */
export function FileAudioIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="file-audio" {...props}>
      <path d="M17.5 22h.5a2 2 0 0 0 2-2V7l-5-5H6a2 2 0 0 0-2 2v3" />
      <path d="M14 2v4a2 2 0 0 0 2 2h4" />
      <circle cx="9" cy="17" r="3" />
      <path d="M12 17v-6" />
    </Icon>
  );
}

/** Lucide: library-big (a music library) */
export function LibraryIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="library" {...props}>
      <rect width="8" height="18" x="3" y="3" rx="1" />
      <path d="M7 3v18" />
      <path d="M20.4 18.9c.2.5-.1 1.1-.6 1.3l-1.9.7c-.5.2-1.1-.1-1.3-.6L11.1 5.1c-.2-.5.1-1.1.6-1.3l1.9-.7c.5-.2 1.1.1 1.3.6Z" />
    </Icon>
  );
}

/** Lucide: check (the selected entry) */
export function CheckIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="check" {...props}>
      <path d="M20 6 9 17l-5-5" />
    </Icon>
  );
}

/** Lucide: plus. Before the words of a main action that makes something new, and on a button that adds. */
export function PlusIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="plus" size="sm" strokeWidth={2.5} {...props}>
      <path d="M5 12h14" />
      <path d="M12 5v14" />
    </Icon>
  );
}

/** Lucide: ellipsis (the folded crumbs menu) */
export function EllipsisIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="ellipsis" {...props}>
      <circle cx="12" cy="12" r="1" />
      <circle cx="19" cy="12" r="1" />
      <circle cx="5" cy="12" r="1" />
    </Icon>
  );
}

/** Lucide: upload (files into the open folder) */
export function UploadIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="upload" {...props}>
      <path d="M12 3v12" />
      <path d="m17 8-5-5-5 5" />
      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
    </Icon>
  );
}

/** Lucide: lock (a library that takes no files) */
export function LockIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="lock" {...props}>
      <rect width="18" height="11" x="3" y="11" rx="2" ry="2" />
      <path d="M7 11V7a5 5 0 0 1 10 0v4" />
    </Icon>
  );
}

/** Lucide: heart (a favourite) */
export function HeartIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="heart" {...props}>
      <path d="M2 9.5a5.5 5.5 0 0 1 9.591-3.676.56.56 0 0 0 .818 0A5.49 5.49 0 0 1 22 9.5c0 2.29-1.5 4-3 5.5l-5.492 5.313a2 2 0 0 1-3 .019L5 15c-1.5-1.5-3-3.2-3-5.5" />
    </Icon>
  );
}

/** Lucide: disc-3 (an album) */
export function DiscIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="disc-3" {...props}>
      <circle cx="12" cy="12" r="10" />
      <circle cx="12" cy="12" r="2" />
      <path d="M6 12c0-1.7.7-3.2 1.8-4.2" />
      <path d="M18 12c0 1.7-.7 3.2-1.8 4.2" />
    </Icon>
  );
}

/** Lucide: list-music (a playlist) */
export function PlaylistIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="list-music" {...props}>
      <circle cx="18.5" cy="15.5" r="2.5" />
      <path d="M21 15V6" />
      <path d="M12 12H3" />
      <path d="M16 6H3" />
      <path d="M12 18H3" />
    </Icon>
  );
}

/** Lucide: mic-vocal (an artist) */
export function ArtistIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="mic-vocal" {...props}>
      <circle cx="16" cy="7" r="5" />
      <path d="m11 7.601-5.994 8.19a1 1 0 0 0 .1 1.298l.817.818a1 1 0 0 0 1.314.087L15.09 12" />
      <path d="M16.5 21.174C15.5 20.5 14.372 20 13 20c-2.058 0-3.928 2.356-6 2-2.072-.356-2.775-3.369-1.5-4.5" />
    </Icon>
  );
}

/** Lucide: history (heard before) */
export function HistoryIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="history" {...props}>
      <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
      <path d="M3 3v5h5" />
      <path d="M12 7v5l4 2" />
    </Icon>
  );
}

/** Lucide: sparkles (newly added) */
export function NewIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="sparkles" {...props}>
      <path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z" />
    </Icon>
  );
}

/** Lucide: mic-vocal (the words of a song) */
export function LyricsIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="lyrics" {...props}>
      <path d="m11 7.601-5.994 8.19a1 1 0 0 0 .1 1.298l.817.818a1 1 0 0 0 1.314.087L15.09 12" />
      <path d="M16.5 21.174C15.5 20.5 14.372 20 13 20c-2.058 0-3.928 2.356-6 2-2.072-.356-2.775-3.369-1.5-4.5" />
      <circle cx="16" cy="7" r="5" />
    </Icon>
  );
}
