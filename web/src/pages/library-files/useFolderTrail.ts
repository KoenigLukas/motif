import { useEffect, useMemo, useState } from 'react';
import { callApi, type LibraryFolder } from '../../api';
import { useSession } from '../../session/SessionContext';

export interface FolderCrumb {
  readonly folderId: string;
  /** Null while the name is still being read. */
  readonly name: string | null;
}

interface Known {
  readonly libraryId: string;
  readonly names: Readonly<Record<string, string>>;
  readonly parents: Readonly<Record<string, string | null>>;
}

/** What one listing teaches: its folders' names and parent, and the parent of the listed folder. Same object when nothing is new. */
function learn(known: Known, listing: LibraryFolder): Known {
  let names = known.names;
  let parents = known.parents;
  // One copy however many entries are new: a folder can have thousands.
  const own = (id: string, parent: string | null, name?: string) => {
    if (parents[id] !== parent) {
      if (parents === known.parents) parents = { ...parents };
      (parents as Record<string, string | null>)[id] = parent;
    }
    if (name !== undefined && names[id] !== name) {
      if (names === known.names) names = { ...names };
      (names as Record<string, string>)[id] = name;
    }
  };
  for (const entry of listing.entries) {
    if (entry.type === 'folder') own(entry.itemId, listing.folderId, entry.name);
  }
  if (listing.folderId !== null) own(listing.folderId, listing.parentFolderId ?? null);
  return names === known.names && parents === known.parents ? known : { libraryId: known.libraryId, names, parents };
}

/**
 * The folders from the library root to the open one, with their names. A listing names only its
 * entries, so the names of the levels above come from the listings they were opened from, or, for
 * an address typed with `?folder=`, from reading the parents one by one (LF-2). `folderId` is the folder
 * asked for: while its listing is on the way, the trail shows what is already known of it.
 */
export function useFolderTrail(
  libraryId: string,
  folder: LibraryFolder | null,
  folderId: string | null = folder?.folderId ?? null,
): readonly FolderCrumb[] {
  const { api } = useSession();
  const [stored, setStored] = useState<Known>({ libraryId, names: {}, parents: {} });
  const known = useMemo<Known>(() => {
    const base: Known = stored.libraryId === libraryId ? stored : { libraryId, names: {}, parents: {} };
    return folder && folder.libraryId === libraryId ? learn(base, folder) : base;
  }, [stored, libraryId, folder]);
  if (known !== stored) {
    // Remember what this listing taught (React's "adjust state while rendering"; it settles at once).
    setStored(known);
  }

  useEffect(() => {
    if (!folder || folder.libraryId !== libraryId) {
      return undefined;
    }
    // The first level from the open folder upwards whose name is not known yet.
    let missing: string | null = folder.folderId;
    while (missing !== null && known.names[missing] !== undefined) {
      missing = known.parents[missing] ?? null;
    }
    if (missing === null || !api) {
      return undefined;
    }
    // Its parent's listing names it; an unknown parent is learned from the level's own listing first.
    const parentId = known.parents[missing];
    const read = parentId === undefined ? missing : parentId;
    let cancelled = false;
    void callApi(() =>
      api.client.GET('/libraries/{libraryId}/items', {
        params: { path: { libraryId }, query: read === null ? {} : { folderId: read } },
      }),
    ).then((result) => {
      if (!cancelled && result.ok) {
        setStored((previous) => learn(previous.libraryId === libraryId ? previous : known, result.data));
      }
    });
    return () => {
      cancelled = true;
    };
  }, [api, folder, libraryId, known]);

  return useMemo(() => {
    const crumbs: FolderCrumb[] = [];
    let current = folderId;
    const seen = new Set<string>();
    while (current !== null && !seen.has(current)) {
      seen.add(current);
      crumbs.unshift({ folderId: current, name: known.names[current] ?? null });
      current = known.parents[current] ?? null;
    }
    return crumbs;
  }, [folderId, known]);
}
