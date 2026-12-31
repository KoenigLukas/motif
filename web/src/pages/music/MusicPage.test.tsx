import { screen, waitFor, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { LIBRARY_IDS } from '../../mock/libraryFixtures';
import { latestLocation, mockServerLifecycle, renderPage, setupUser, WAIT } from '../../test/mockApp';
import { forgetLibraryPlace } from '../libraries/play';
import { MusicPage } from './MusicPage';

const { server, store } = mockServerLifecycle('queue', {
  afterEach: () => {
    forgetLibraryPlace();
    localStorage.clear();
  },
});

/** The Library of Anna, who manages it; the quiet Attic is the chosen place. */
async function renderAt(path: string) {
  store.reset('queue');
  renderPage(path, { '/music/:section?/:key?': <MusicPage /> }, { locale: 'en', track: true });
  const user = setupUser();
  await user.click(await screen.findByRole('radio', { name: /^Attic(,|$)/ }, WAIT));
  return user;
}

const row = (name: RegExp) => screen.findByRole('row', { name }, WAIT);

describe('The music by its tags (ADR 0182)', { timeout: 30_000 }, () => {
  // Verifies: FR-AUDIO-003
  it('finds a song in all libraries, keeps the words in the address and says when there is nothing', async () => {
    const user = await renderAt('/music');
    const search = screen.getByRole('searchbox', { name: 'Search songs, albums and artists' });
    await user.type(search, 'satie');
    expect(await row(/^Gymnopédie No\. 1/)).toBeInTheDocument();
    expect(latestLocation().search).toBe('?q=satie');
    await user.clear(search);
    await user.type(search, 'zzz');
    expect(await screen.findByText('Nothing found for "zzz".', {}, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-014 (what the list shows is what plays, from the pressed song on)
  it('starts the list it shows with the pressed song', async () => {
    const started: unknown[] = [];
    server.use(
      http.post('*/api/v1/playback/sessions', async ({ request }) => {
        started.push(await request.json());
        return new HttpResponse(null, { status: 503 });
      }),
    );
    const user = await renderAt('/music/songs');
    await user.click(await row(/^Gymnopédie No\. 1/));
    await waitFor(() => expect(started).toHaveLength(1), WAIT);
    expect(started[0]).toMatchObject({
      source: { kind: 'music', selection: { view: 'allSongs' }, startAt: { itemId: expect.any(String), libraryId: expect.any(String) } },
    });
  });

  // Verifies: FR-APP-003
  it('shows a pressed heart at once and finds the song among the favourites', async () => {
    const user = await renderAt('/music/songs');
    const heart = await screen.findByRole('button', { name: 'Favourite: Gymnopédie No. 1' }, WAIT);
    expect(heart).toHaveAttribute('aria-pressed', 'false');
    await user.click(heart);
    expect(heart).toHaveAttribute('aria-pressed', 'true');
    await user.click(screen.getByRole('link', { name: 'For you' }));
    await user.click(await screen.findByRole('button', { name: /^Open Favourites/ }, WAIT));
    expect(await row(/^Gymnopédie No\. 1/)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-014 (several songs chosen in the list are what plays)
  it('plays the songs chosen one by one, and shows the list again', async () => {
    const started: { source: { selection: { view: string; songs: unknown[] } } }[] = [];
    server.use(
      http.post('*/api/v1/playback/sessions', async ({ request }) => {
        started.push((await request.json()) as (typeof started)[number]);
        return new HttpResponse(null, { status: 503 });
      }),
    );
    const user = await renderAt('/music/songs');
    const first = await row(/^Gymnopédie No\. 1/);
    await user.click(within(first).getByRole('button', { name: 'Actions for Gymnopédie No. 1' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Select' }));
    const rows = within(screen.getByRole('grid', { name: 'Songs' })).getAllByRole('row');
    await user.click(rows.find((each) => each.getAttribute('aria-selected') === 'false')!);
    await user.click(within(screen.getByRole('group', { name: '2 songs' })).getByRole('button', { name: 'Play' }));
    await waitFor(() => expect(started).toHaveLength(1), WAIT);
    expect(started[0]?.source.selection).toMatchObject({ view: 'songs', songs: [{}, {}] });
    expect(screen.queryByRole('group', { name: '2 songs' })).toBeNull();
  });

  // Verifies: FR-APP-003
  it('puts a song into a new playlist from its menu', async () => {
    const user = await renderAt('/music/songs');
    await user.click(await screen.findByRole('button', { name: 'Actions for Gymnopédie No. 1' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Add to playlist…' }));
    const dialog = await screen.findByRole('dialog', { name: 'Add to playlist' });
    await user.type(within(dialog).getByLabelText('New playlist'), 'Quiet evening');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT);
    await user.click(screen.getByRole('link', { name: 'Playlists' }));
    await user.click(await screen.findByRole('button', { name: /^Open Quiet evening/ }, WAIT));
    expect(await row(/^Gymnopédie No\. 1/)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-013
  it('makes a playlist that fills itself, shows what its rules find, and changes them', async () => {
    server.use(http.get('*/api/v1/music/genres', () => HttpResponse.json({ genres: [{ name: 'Classical', albums: 1, songs: 2, covers: [] }], decades: [] })));
    const user = await renderAt('/music/playlists');
    await user.click(await screen.findByRole('button', { name: 'New playlist' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: /^Automatic playlist/ }));
    const dialog = await screen.findByRole('dialog', { name: 'New automatic playlist' }, WAIT);
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Mornings');
    await user.type(within(dialog).getByRole('textbox', { name: /^Words/ }), 'satie');
    expect(await within(dialog).findByText(/^Gymnopédie No\. 1/, {}, WAIT)).toBeInTheDocument();
    await user.type(within(dialog).getByRole('textbox', { name: /^Words/ }), ' zzz');
    expect(await within(dialog).findByText('No song fits these rules now.', {}, WAIT)).toBeInTheDocument();
    await user.type(within(dialog).getByRole('textbox', { name: /^Words/ }), '{Backspace>4/}');
    // Genres can be left out too, once there is one to leave out.
    const except = () => within(dialog).queryByRole('switch', { name: 'All except these genres' });
    expect(except()).not.toBeInTheDocument();
    const genre = await within(dialog).findByRole('button', { name: 'Classical' }, WAIT);
    await user.click(genre);
    await user.click(except()!);
    expect(except()).toBeChecked();
    await user.click(genre);
    expect(except()).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await screen.findByRole('heading', { name: 'Mornings' }, WAIT)).toBeInTheDocument();
    expect(await row(/^Gymnopédie No\. 1/)).toBeInTheDocument();
    expect(screen.getByText('Fills itself')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-013
  it('makes a playlist from a file of another player, and says what is missing', async () => {
    const user = await renderAt('/music/playlists');
    await screen.findByRole('button', { name: 'New playlist' }, WAIT);
    const file = new File(['#EXTM3U\r\nD:\\Music\\Gymnop', new Uint8Array([0xe9]), 'die No. 1.mp3\r\nGone.mp3\r\n'], 'Evenings.m3u');
    await user.upload(document.querySelector<HTMLInputElement>('input[type="file"]')!, file);
    expect(await screen.findByRole('heading', { name: 'Evenings' }, WAIT)).toBeInTheDocument();
    expect(await row(/^Gymnopédie No\. 1/)).toBeInTheDocument();
    expect(screen.getByText('1 song of Evenings is not in your libraries.')).toBeInTheDocument();
    const saved: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      saved.push(this.download);
    });
    URL.createObjectURL = () => 'blob:list';
    URL.revokeObjectURL = () => undefined;
    await user.click(screen.getByRole('button', { name: 'Actions for Evenings' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Save as a file' }));
    await waitFor(() => expect(saved).toEqual(['Evenings.m3u8']), WAIT);
  });

  // Verifies: FR-AUDIO-013
  it('says what the reader listened to, for the period chosen', async () => {
    const periods: (string | null)[] = [];
    server.events.on('request:start', ({ request }) => {
      const url = new URL(request.url);
      if (url.pathname.endsWith('/music/listening')) periods.push(url.searchParams.get('period'));
    });
    const user = await renderAt('/music/listening');
    expect(await screen.findByText('5 songs, about 15 min', {}, WAIT)).toBeInTheDocument();
    expect(screen.getByRole('img', { name: '19:00 to 20:00: 15 min' })).toBeInTheDocument();
    await user.click(screen.getByRole('radio', { name: '12 months' }));
    await waitFor(() => expect(periods.at(-1)).toBe('last12Months'), WAIT);
  });

  // Verifies: FR-AUDIO-003 (a song without details offers what its name says; one press takes it over)
  it('takes over the details the name of a file proposes, and offers them once', async () => {
    const sent: unknown[] = [];
    server.use(
      http.put('*/api/v1/music/tags/each', async ({ request }) => {
        sent.push(await request.json());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const song = { libraryId: LIBRARY_IDS.musicLibrary, itemId: 'dawn', title: 'Orbit - Dawn', artist: '', artistId: '', album: '', albumId: '', favourite: false, plays: 0, addedAt: '2026-12-30T00:00:00Z' };
    const none = { spellings: [], spellingsTotal: 0, coverless: [], coverlessTotal: 0, duplicates: [], duplicatesTotal: 0, unplayable: [], unplayableTotal: 0, missing: [], missingTotal: 0, copies: [], copiesTotal: 0, gaps: [], gapsTotal: 0 };
    // Corrections stay in motif: a library that takes no files is enough.
    const library = { id: song.libraryId, name: 'Music', published: true, availability: 'available', rights: { use: true, manage: true }, canUpload: false };
    server.use(http.get('*/api/v1/libraries', () => HttpResponse.json({ items: [library] })));
    server.use(http.get('*/api/v1/music/tidy', () => HttpResponse.json({ untagged: [{ ...song, proposal: { title: 'Dawn', artist: 'Orbit', trackNumber: 3 } }], untaggedTotal: 1, ...none })));
    store.reset('queue');
    renderPage('/music/tidy', { '/music/:section?/:key?': <MusicPage /> }, { locale: 'en' });
    const user = setupUser();
    const offer = await screen.findByRole('button', { name: 'Take over the details for Orbit - Dawn' }, WAIT);
    expect(screen.getByText('Its name says: 3. Dawn · Orbit')).toBeInTheDocument();
    await user.click(offer);
    await waitFor(() => expect(sent).toEqual([{ changes: [{ songs: [{ libraryId: song.libraryId, itemId: 'dawn' }], title: 'Dawn', artist: 'Orbit', trackNumber: 3 }] }]), WAIT);
    expect(offer).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-013 (an album with gaps says which songs are not there, on each disc)
  it('names the songs an album lacks', async () => {
    const none = { spellings: [], spellingsTotal: 0, untagged: [], untaggedTotal: 0, coverless: [], coverlessTotal: 0, duplicates: [], duplicatesTotal: 0, unplayable: [], unplayableTotal: 0, missing: [], missingTotal: 0, copies: [], copiesTotal: 0 };
    const album = { id: 'orbit', libraryId: LIBRARY_IDS.musicLibrary, title: 'Orbit', artist: 'Ada', artistId: 'ada', songs: 9, durationMs: 1 };
    const discs = [{ disc: 1, trackNumbers: [3, 7] }, { disc: 2, trackNumbers: [1] }];
    server.use(http.get('*/api/v1/music/tidy', () => HttpResponse.json({ ...none, gaps: [{ album, discs }], gapsTotal: 1 })));
    store.reset('queue');
    renderPage('/music/tidy', { '/music/:section?/:key?': <MusicPage /> }, { locale: 'en' });
    expect(await screen.findByRole('heading', { name: '1 album has a gap' }, WAIT)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Orbit' })).toHaveAttribute('href', '/music/albums/orbit');
    expect(screen.getByText('Disc 1: Songs 3 and 7 are not there · Disc 2: Song 1 is not there')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-003 (one name for an artist written in two ways, at one press)
  it('gives all songs of an artist the chosen spelling', async () => {
    const sent: unknown[] = [];
    const none = { untagged: [], untaggedTotal: 0, coverless: [], coverlessTotal: 0, duplicates: [], duplicatesTotal: 0, unplayable: [], unplayableTotal: 0, missing: [], missingTotal: 0, copies: [], copiesTotal: 0, gaps: [], gapsTotal: 0 };
    const names = [{ name: 'The Orbits', songs: 12 }, { name: 'Orbits, The', songs: 3 }];
    server.use(
      http.get('*/api/v1/music/tidy', () => HttpResponse.json({ spellings: [{ kind: 'artist', names }], spellingsTotal: 1, ...none })),
      http.put('*/api/v1/music/names', async ({ request }) => {
        sent.push(await request.json());
        return HttpResponse.json({ key: 'orbits', songs: 3 });
      }),
    );
    store.reset('queue');
    renderPage('/music/tidy', { '/music/:section?/:key?': <MusicPage /> }, { locale: 'en' });
    const user = setupUser();
    const use = await screen.findByRole('button', { name: 'Use The Orbits for all' }, WAIT);
    await user.click(use);
    await waitFor(() => expect(sent).toEqual([{ kind: 'artist', names: ['Orbits, The'], name: 'The Orbits' }]), WAIT);
    expect(use).not.toBeInTheDocument();
    expect(await screen.findByText('3 songs now under The Orbits.', undefined, WAIT)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByRole('button', { name: 'Use The Orbits for all' }, WAIT)).toBeInTheDocument();
    expect(await screen.findByText('Everything is as before.', undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-003 (of a song that is there twice the larger file stays in the lists; one on two albums is left to a person)
  it('keeps the best copy of each song that is twice in one album', async () => {
    const sent: unknown[] = [];
    const song = (itemId: string, albumId: string, sizeBytes: number) => ({ libraryId: LIBRARY_IDS.musicLibrary, itemId, title: itemId, artist: 'Ada', artistId: 'ada', album: albumId, albumId, sizeBytes, favourite: false, plays: 0, addedAt: '2026-12-30T00:00:00Z' });
    const duplicates = [
      [song('a.mp3', 'orbit', 3), song('a.flac', 'orbit', 20)],
      [song('b.flac', 'orbit', 20), song('b.mp3', 'orbit', 3)],
      [song('c.flac', 'orbit', 20), song('c.mp3', 'best', 3)],
    ];
    const library = { id: LIBRARY_IDS.musicLibrary, name: 'Music', published: true, availability: 'available', rights: { use: true, manage: true }, canUpload: false };
    server.use(
      http.get('*/api/v1/libraries', () => HttpResponse.json({ items: [library] })),
      http.get('*/api/v1/music/tidy', () => HttpResponse.json({ spellings: [], spellingsTotal: 0, untagged: [], untaggedTotal: 0, coverless: [], coverlessTotal: 0, unplayable: [], unplayableTotal: 0, missing: [], missingTotal: 0, copies: [], copiesTotal: 0, gaps: [], gapsTotal: 0, duplicates, duplicatesTotal: 3 })),
      http.put('*/api/v1/music/copies', async ({ request }) => {
        sent.push(await request.json());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    store.reset('queue');
    renderPage('/music/tidy', { '/music/:section?/:key?': <MusicPage /> }, { locale: 'en' });
    const user = setupUser();
    await user.click(await screen.findByRole('button', { name: 'Keep the best of each (2)' }, WAIT));
    await waitFor(() => expect(sent).toEqual([{ groups: [
      { libraryId: LIBRARY_IDS.musicLibrary, keep: 'a.flac', copies: ['a.mp3'] },
      { libraryId: LIBRARY_IDS.musicLibrary, keep: 'b.flac', copies: ['b.mp3'] },
    ] }]), WAIT);
    expect(screen.queryByText('a.mp3')).not.toBeInTheDocument();
    expect(screen.getByText('c.mp3')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-003 (each disc of an album has its own heading, and a pressed song starts at its place in the whole album)
  it('shows the discs of an album apart', async () => {
    const started: { source?: { startAt?: unknown } }[] = [];
    const song = (itemId: string, discNumber: number, trackNumber: number) => ({ libraryId: LIBRARY_IDS.musicLibrary, itemId, title: itemId, artist: 'Ada', artistId: 'ada', album: 'Orbit', albumId: 'orbit', discNumber, trackNumber, durationMs: 60_000, favourite: false, plays: 0, addedAt: '2026-12-30T00:00:00Z' });
    server.use(
      http.get('*/api/v1/music/songs', () => HttpResponse.json({ items: [song('Dawn', 1, 1), song('Noon', 1, 2), song('Dusk', 2, 1)], total: 3, durationMs: 180_000 })),
      http.post('*/api/v1/playback/sessions', async ({ request }) => {
        started.push((await request.json()) as object);
        return new HttpResponse(null, { status: 503 });
      }),
    );
    const user = await renderAt('/music/albums/orbit');
    const second = await screen.findByRole('rowgroup', { name: 'Disc 2' }, WAIT);
    expect(within(second).getAllByRole('row').map((each) => each.getAttribute('aria-label') ?? each.textContent)).toEqual(expect.arrayContaining([expect.stringContaining('Dusk')]));
    expect(within(second).queryByText('Noon')).not.toBeInTheDocument();
    await user.click(await row(/^Dusk/));
    await waitFor(() => expect(started[0]?.source?.startAt).toMatchObject({ itemId: 'Dusk' }), WAIT);
  });

  // Verifies: FR-AUDIO-003 (a letter beside a long list reads the list as far as that letter begins)
  it('reads a long list as far as the pressed letter', async () => {
    const all = Array.from({ length: 1300 }, (_, n) => ({ id: `a${n}`, name: n < 1200 ? `Ada ${n}` : `Zoe ${n}`, songs: 1, albums: 1, covers: [] }));
    const asked: string[] = [];
    server.use(
      http.get('*/api/v1/music/artists', ({ request }) => {
        const query = new URL(request.url).searchParams;
        const [limit, offset] = [Number(query.get('limit')), Number(query.get('offset'))];
        asked.push(`${offset}+${limit}`);
        return HttpResponse.json({ items: all.slice(offset, offset + limit), total: all.length });
      }),
      http.get('*/api/v1/music/letters', () => HttpResponse.json({ items: [{ letter: 'A', at: 0 }, { letter: 'Z', at: 1200 }] })),
    );
    const user = await renderAt('/music/artists');
    const letters = await screen.findByRole('listbox', { name: 'Jump to a letter' }, WAIT);
    await user.click(await within(letters).findByRole('option', { name: 'Z' }, WAIT));
    await waitFor(() => expect(asked).toEqual(['0+100', '100+500', '600+500', '1100+500']), WAIT);
  });

  // Verifies: FR-AUDIO-003, NFR-APP-002
  it('lets the reader go on writing when the search of another tab opens', async () => {
    const user = await renderAt('/music/albums');
    await user.type(screen.getByRole('searchbox', { name: 'Search songs, albums and artists' }), 'satie');
    expect(await row(/^Gymnopédie No\. 1/)).toBeInTheDocument();
    expect(screen.getByRole('searchbox', { name: 'Search songs, albums and artists' })).toHaveFocus();
    expect(latestLocation().search).toBe('?q=satie');
  });

  const managedLibrary = { id: LIBRARY_IDS.musicLibrary, name: 'Music', published: true, availability: 'available', rights: { use: true, manage: true }, canUpload: true };
  const songOf = (itemId: string, favourite = false) => ({
    libraryId: LIBRARY_IDS.musicLibrary, itemId, title: `Song ${itemId}`, artist: 'Orbit', artistId: 'orbit', album: 'Far Out', albumId: 'far-out', durationMs: 1000, favourite, plays: 0, addedAt: '2026-12-01T10:00:00Z',
  });

  // Verifies: FR-AUDIO-013
  it('corrects every song of a long album, also those not shown yet', async () => {
    server.use(http.get('*/api/v1/libraries', () => HttpResponse.json({ items: [managedLibrary] })));
    const all = Array.from({ length: 150 }, (_, index) => songOf(String(index + 1)));
    const sent: { songs: unknown[] }[] = [];
    server.use(
      http.get('*/api/v1/music/songs', ({ request }) => {
        const { searchParams } = new URL(request.url);
        const offset = Number(searchParams.get('offset') ?? 0);
        return HttpResponse.json({ items: all.slice(offset, offset + Number(searchParams.get('limit'))), total: all.length, durationMs: 150_000 });
      }),
      http.put('*/api/v1/music/tags', async ({ request }) => {
        sent.push((await request.json()) as { songs: unknown[] });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const user = await renderAt('/music/albums/far-out');
    await user.click(await screen.findByRole('button', { name: 'Correct details of the album…' }, WAIT));
    const dialog = within(await screen.findByRole('dialog', undefined, WAIT));
    await user.type(dialog.getByLabelText('Genre'), 'Space');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent).toHaveLength(1), WAIT);
    expect(sent[0]!.songs).toHaveLength(150);
  });

  // Verifies: FR-APP-003
  it('gives each of several songs its own heart back when the server refuses', async () => {
    server.use(
      http.get('*/api/v1/music/songs', () => HttpResponse.json({ items: [songOf('1', true), songOf('2')], total: 2, durationMs: 2000 })),
      http.put('*/api/v1/music/favourites', () => createErrorResponse('internal_error')),
    );
    const user = await renderAt('/music/songs');
    await user.click(await screen.findByRole('button', { name: 'Actions for Song 1' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Select' }));
    await user.click(await row(/^Song 2/));
    const chosen = within(screen.getByRole('group', { name: '2 songs' }));
    await user.click(chosen.getByRole('button', { name: /^Actions|^More/ }));
    await user.click(await screen.findByRole('menuitem', { name: 'Add to favourites' }));
    await screen.findByText('Something went wrong on the server. If you were changing something, it may not have been saved.', undefined, WAIT);
    await user.click(screen.getByRole('button', { name: 'Stop selecting' }));
    expect(await screen.findByRole('button', { name: 'Favourite: Song 1' }, WAIT)).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Favourite: Song 2' })).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: FR-AUDIO-014
  it('says why a file in a queue is not deleted, and leads to the playback', async () => {
    const none = { spellings: [], spellingsTotal: 0, untagged: [], untaggedTotal: 0, coverless: [], coverlessTotal: 0, duplicates: [], duplicatesTotal: 0, missing: [], missingTotal: 0, copies: [], copiesTotal: 0, gaps: [], gapsTotal: 0 };
    server.use(
      http.get('*/api/v1/libraries', () => HttpResponse.json({ items: [managedLibrary] })),
      http.get('*/api/v1/music/tidy', () => HttpResponse.json({ ...none, unplayable: [songOf('1')], unplayableTotal: 1 })),
      http.delete('*/api/v1/libraries/:libraryId/items/:itemId', () => createErrorResponse('library_in_use')),
    );
    store.reset('queue');
    renderPage('/music/tidy', { '/music/:section?/:key?': <MusicPage /> }, { locale: 'en' });
    const user = setupUser();
    await user.click(await screen.findByRole('button', { name: /^Delete / }, WAIT));
    const question = within(await screen.findByRole('alertdialog', { name: 'Delete Song 1?' }, WAIT));
    await user.click(question.getByRole('button', { name: 'Delete file' }));
    expect(await question.findByText("Song 1 is in a playback queue, so it can't be deleted now.", undefined, WAIT)).toBeInTheDocument();
    expect(question.getByRole('link', { name: 'Open playback' })).toHaveAttribute('href', '/playback');
  });
});
