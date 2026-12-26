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
