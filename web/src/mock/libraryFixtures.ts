/**
 * Seed libraries of the C6 scenarios (CD6: libraries, browse-library). Mock data only: the paths
 * are invented and no file exists. Kept free of imports from scenarios.ts so scenarios.ts can use it.
 */

export type MockLibraryKind = 'server_folder' | 'nas_mount';
export type MockLibraryAvailability = 'unknown' | 'available' | 'unavailable';

/** One file or folder of a seeded tree. `supported`: omitted means supported, `null` means the server gives no opinion. */
export type MockNodeSeed =
  | { readonly type: 'folder'; readonly name: string; readonly children: readonly MockNodeSeed[] }
  | {
      readonly type: 'file';
      readonly name: string;
      readonly supported?: boolean | null;
      /** A folder image (JPEG or PNG named cover, folder or front): hidden from listings, the folder's cover (FR-AUDIO-021). */
      readonly folderImage?: boolean;
      /** An audio file with a picture inside: the folder's `embedded` cover when it has no folder image. */
      readonly embeddedCover?: boolean;
      /** Which mock picture the folder image or embedded picture is (`mockCoverPng`); absent: one per folder. */
      readonly art?: number;
      /** The title and artist tags the server would read (D-228); absent: untagged, the file name is shown. */
      readonly title?: string;
      readonly artist?: string;
    };

export interface MockLibrarySeed {
  readonly id: string;
  readonly name: string;
  readonly kind: MockLibraryKind;
  readonly rootPath: string;
  readonly expectedMountSource: string | null;
  readonly enabled: boolean;
  readonly published: boolean;
  readonly availability: MockLibraryAvailability;
  readonly availabilityCheckedAt: string | null;
  readonly tree: readonly MockNodeSeed[];
  /** The server created the folder on its own storage (ADR 0063); false when omitted. */
  readonly serverCreated?: boolean;
  /** The root was writable at the last check; false when omitted (never true for a share). */
  readonly writable?: boolean;
}

export const LIBRARY_IDS = {
  musicLibrary: '0193a5f2-7c1e-7000-8000-000000000601',
  familyLibrary: '0193a5f2-7c1e-7000-8000-000000000602',
  podcastsLibrary: '0193a5f2-7c1e-7000-8000-000000000603',
  archiveLibrary: '0193a5f2-7c1e-7000-8000-000000000604',
  radioLibrary: '0193a5f2-7c1e-7000-8000-000000000605',
  newShareLibrary: '0193a5f2-7c1e-7000-8000-000000000606',
  /** FEAT-021.7: a server-created, writable library ("Uploads possible"). */
  uploadsLibrary: '0193a5f2-7c1e-7000-8000-000000000607',
  /** FEAT-021.7: a typed-path, writable server folder. */
  sharedDriveLibrary: '0193a5f2-7c1e-7000-8000-000000000608',
} as const;

const dir = (name: string, ...children: MockNodeSeed[]): MockNodeSeed => ({ type: 'folder', name, children });
const audio = (name: string): MockNodeSeed => ({ type: 'file', name });
/** An audio file with mock picture `art` inside. */
const pictured = (art: number, name: string, tags: { title?: string; artist?: string } = {}): MockNodeSeed => ({
  type: 'file',
  name,
  embeddedCover: true,
  art,
  ...tags,
});
const other = (name: string): MockNodeSeed => ({ type: 'file', name, supported: false });
const noOpinion = (name: string): MockNodeSeed => ({ type: 'file', name, supported: null });
/** An audio file with title and artist tags (D-228); `artist` may be left out. */
const tagged = (name: string, title: string, artist?: string): MockNodeSeed => ({
  type: 'file',
  name,
  title,
  ...(artist === undefined ? {} : { artist }),
});

const pad = (n: number, width = 3): string => String(n).padStart(width, '0');

/** A folder of 500 direct entries: 20 empty disc folders and 480 files (every tenth an unsupported booklet). */
function bigFolder(): MockNodeSeed {
  const children: MockNodeSeed[] = [];
  for (let disc = 1; disc <= 20; disc += 1) {
    children.push(dir(`Disc ${pad(disc, 2)}`));
  }
  for (let n = 1; n <= 480; n += 1) {
    children.push(n % 10 === 0 ? other(`Booklet ${pad(n)}.pdf`) : audio(`Track ${pad(n)}.mp3`));
  }
  return dir('All tracks (500 entries)', ...children);
}

const LONG_NAME =
  'Symphony No. 9 in D minor, Op. 125 "Choral" - IV. Finale - Presto - Allegro assai ' +
  '(Berlin Philharmonic, live recording from the Philharmonie, 2019 remaster with extended notes).flac';

const MUSIC_TREE: readonly MockNodeSeed[] = [
  dir(
    'Jazz',
    dir(
      'Live',
      audio('So What (live).flac'),
      audio('Blue in Green (live).flac'),
      audio('A Night in Tunisia.flac'),
      // Seven levels below the library root (a path deeper than four levels).
      dir(
        '1959',
        dir(
          'Newport',
          dir('Sets', dir('Evening', dir('Encore', audio('Take Five (Newport 1959, evening set, encore).flac')))),
        ),
      ),
    ),
    dir('Studio', pictured(0, 'Kind of Blue - 01 So What.flac'), pictured(0, 'Kind of Blue - 02 Freddie Freeloader.mp3', { title: 'Freddie Freeloader', artist: 'Miles Davis' })),
    other('cover.jpg'),
  ),
  dir('Rock', audio('Highway Song.mp3'), audio('Night Drive.ogg'), audio('Stadium Lights.m4a')),
  dir('Classical', pictured(3, LONG_NAME), pictured(3, 'Gymnopedie No. 1.flac', { title: 'Gymnopédie No. 1', artist: 'Erik Satie' })),
  dir('Empty folder'),
  dir('Liner notes', other('booklet.pdf'), other('cover.jpg'), other('notes.txt')),
  bigFolder(),
  audio('ambient.mp3'),
  audio('Ambient.mp3'),
  audio('Welcome.mp3'),
  noOpinion('Mystery recording'),
  other('README.txt'),
];

const FAMILY_TREE: readonly MockNodeSeed[] = [
  dir('Holidays', dir('Italy 2024', pictured(4, 'Beach evening.m4a'), pictured(4, 'Market.m4a')), pictured(1, 'Camping song.mp3')),
  dir('Birthday party', pictured(2, 'Happy birthday.wav'), other('Slideshow.mp4')),
  audio('Lullaby.flac'),
];

const PODCAST_TREE: readonly MockNodeSeed[] = [
  audio('Episode 01.mp3'),
  pictured(1, 'Episode 02.mp3', { title: 'Two: the long way home' }),
  dir('Specials', pictured(2, 'Live show.mp3')),
];

const ARCHIVE_TREE: readonly MockNodeSeed[] = [dir('1990s', audio('Mixtape.mp3')), audio('Tape 01.wav')];

const RADIO_TREE: readonly MockNodeSeed[] = [audio('Morning show.mp3'), audio('Evening show.mp3')];

/**
 * Six libraries covering every state the CD6 screens show. A reader (a user with a Use grant) sees
 * only Music and Family NAS; an administrator sees all six.
 */
export const LIBRARY_SEEDS: readonly MockLibrarySeed[] = [
  {
    id: LIBRARY_IDS.musicLibrary,
    name: 'Music',
    kind: 'server_folder',
    rootPath: '/srv/music',
    expectedMountSource: null,
    enabled: true,
    published: true,
    availability: 'available',
    availabilityCheckedAt: '2026-11-20T08:00:00Z',
    tree: MUSIC_TREE,
  },
  {
    id: LIBRARY_IDS.familyLibrary,
    name: 'Family NAS',
    kind: 'nas_mount',
    rootPath: '/mnt/nas/family',
    expectedMountSource: '//nas.local/family',
    enabled: true,
    published: true,
    availability: 'available',
    availabilityCheckedAt: '2026-11-20T08:00:00Z',
    tree: FAMILY_TREE,
  },
  {
    id: LIBRARY_IDS.podcastsLibrary,
    name: 'Podcasts',
    kind: 'server_folder',
    rootPath: '/srv/podcasts',
    expectedMountSource: null,
    enabled: true,
    published: false,
    availability: 'available',
    availabilityCheckedAt: '2026-11-20T08:00:00Z',
    tree: PODCAST_TREE,
  },
  {
    id: LIBRARY_IDS.archiveLibrary,
    name: 'Old archive',
    kind: 'nas_mount',
    rootPath: '/mnt/offline/archive',
    expectedMountSource: '//nas.local/archive',
    enabled: true,
    published: true,
    availability: 'unavailable',
    availabilityCheckedAt: '2026-11-21T07:30:00Z',
    tree: ARCHIVE_TREE,
  },
  {
    id: LIBRARY_IDS.radioLibrary,
    name: 'Radio recordings',
    kind: 'server_folder',
    rootPath: '/srv/radio',
    expectedMountSource: null,
    enabled: false,
    published: true,
    availability: 'available',
    availabilityCheckedAt: '2026-11-20T08:00:00Z',
    tree: RADIO_TREE,
  },
  {
    id: LIBRARY_IDS.newShareLibrary,
    name: 'New share',
    kind: 'nas_mount',
    rootPath: '/mnt/nas/new',
    expectedMountSource: '//nas.local/new',
    enabled: true,
    published: false,
    availability: 'unknown',
    availabilityCheckedAt: null,
    tree: [],
  },
];

/**
 * FEAT-021.7: the six libraries plus two writable ones, for the library-rights scenarios. Music
 * (typed path, `writable: false`) is the read-only server folder, Family NAS the share (never
 * writable); Uploads is created by the server (unpublished) and Shared drive has a typed, writable path.
 * For `newestCovers` (FR-AUDIO-021): Family NAS has three covers in distinct pictures, Shared drive
 * exactly one and Radio recordings none.
 */
export const LIBRARY_RIGHTS_SEEDS: readonly MockLibrarySeed[] = [
  ...LIBRARY_SEEDS,
  {
    id: LIBRARY_IDS.uploadsLibrary,
    name: 'Uploads',
    kind: 'server_folder',
    rootPath: `/var/lib/motif/library-data/${LIBRARY_IDS.uploadsLibrary}`,
    expectedMountSource: null,
    enabled: true,
    published: false,
    availability: 'available',
    availabilityCheckedAt: '2026-11-20T08:00:00Z',
    serverCreated: true,
    writable: true,
    tree: [
      dir('Inbox', audio('Welcome home.mp3')),
      // A folder with a folder image (hidden from the listing) and one with a picture inside a file.
      // Tagged tracks (D-228): their titles replace the file names where they are shown.
      dir(
        'Album',
        tagged('Track 1.flac', 'Morning Light', 'The Mock Quartet'),
        tagged('Track 2.flac', 'Evening Tide', 'The Mock Quartet'),
        { type: 'file', name: 'cover.jpg', supported: false, folderImage: true, art: 5 },
      ),
      dir('Podcast', { type: 'file', name: 'Episode 1.mp3', embeddedCover: true, art: 1 }, audio('Episode 2.mp3')),
      dir('Empty'),
      audio('Doorbell.wav'),
    ],
  },
  {
    id: LIBRARY_IDS.sharedDriveLibrary,
    name: 'Shared drive',
    kind: 'server_folder',
    rootPath: '/srv/shared',
    expectedMountSource: null,
    enabled: true,
    published: true,
    availability: 'available',
    availabilityCheckedAt: '2026-11-20T08:00:00Z',
    writable: true,
    tree: [pictured(2, 'Notes.mp3')],
  },
];

/*
 * Mock covers: small pictures drawn here, so the look (the light taken from a cover, ADR 0124) can be
 * judged without any real artwork. Two to four flat colours each, one grey and one of a single colour.
 */
type Rgb = readonly [number, number, number];
interface CoverArt {
  readonly colours: readonly Rgb[];
  /** The index of the colour at a point of the unit square. */
  readonly at: (x: number, y: number) => number;
}

const distance = (x: number, y: number, cx: number, cy: number): number => Math.hypot(x - cx, y - cy);

const COVER_ART: readonly CoverArt[] = [
  // A low amber sun over teal water.
  { colours: [[18, 104, 112], [240, 168, 48], [10, 58, 74]], at: (x, y) => (y > 0.68 ? 2 : distance(x, y, 0.64, 0.42) < 0.24 ? 1 : 0) },
  // Coral bars on plum.
  { colours: [[88, 32, 92], [236, 100, 92], [250, 190, 160]], at: (x, y) => (y > 0.3 && Math.floor(x * 7) % 2 === 1 ? (y > 0.62 ? 1 : 2) : 0) },
  // One colour only.
  { colours: [[168, 58, 40]], at: () => 0 },
  // Greys.
  { colours: [[58, 58, 58], [142, 142, 142], [208, 208, 208]], at: (x, y) => (distance(x, y, 0.5, 0.5) < 0.18 ? 2 : distance(x, y, 0.5, 0.5) < 0.36 ? 1 : 0) },
  // Green hills under a cream sky.
  { colours: [[238, 226, 188], [96, 148, 66], [34, 92, 52]], at: (x, y) => (y > 0.66 + 0.12 * Math.sin(x * 5 + 2) ? 2 : y > 0.46 + 0.14 * Math.sin(x * 4) ? 1 : 0) },
  // Orange rings on deep blue.
  { colours: [[24, 40, 110], [244, 124, 32], [88, 150, 220], [250, 220, 140]], at: (x, y) => [1, 0, 2, 0, 3][Math.floor(distance(x, y, 0, 1) * 6)] ?? 0 },
];

const COVER_SIZE = 96;

const u32 = (value: number): number[] => [value >>> 24, (value >>> 16) & 0xff, (value >>> 8) & 0xff, value & 0xff];

function crc32(bytes: readonly number[]): number {
  let crc = 0xffffffff;
  for (const byte of bytes) {
    crc ^= byte;
    for (let bit = 0; bit < 8; bit += 1) {
      crc = (crc >>> 1) ^ (crc & 1 ? 0xedb88320 : 0);
    }
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function pngChunk(type: string, data: readonly number[]): number[] {
  const body = [...Array.from(type, (char) => char.charCodeAt(0)), ...data];
  return [...u32(data.length), ...body, ...u32(crc32(body))];
}

/** A zlib stream of one stored (uncompressed) block: enough for a picture under 64 KiB. */
function zlibStored(data: readonly number[]): number[] {
  let low = 1;
  let high = 0;
  for (const byte of data) {
    low = (low + byte) % 65521;
    high = (high + low) % 65521;
  }
  const length = data.length;
  return [0x78, 0x01, 0x01, length & 0xff, length >>> 8, ~length & 0xff, (~length >>> 8) & 0xff, ...data, ...u32(((high << 16) | low) >>> 0)];
}

const drawn = new Map<number, Uint8Array>();

/** The mock picture number `art` (taken modulo the pictures there are) as PNG bytes. */
export function mockCoverPng(art: number): Uint8Array {
  const index = art % COVER_ART.length;
  const cached = drawn.get(index);
  if (cached !== undefined) {
    return cached;
  }
  const { colours, at } = COVER_ART[index] as CoverArt;
  const pixels: number[] = [];
  for (let row = 0; row < COVER_SIZE; row += 1) {
    pixels.push(0); // filter: none
    for (let column = 0; column < COVER_SIZE; column += 1) {
      pixels.push(...(colours[at((column + 0.5) / COVER_SIZE, (row + 0.5) / COVER_SIZE)] as Rgb));
    }
  }
  const png = Uint8Array.from([
    0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
    ...pngChunk('IHDR', [...u32(COVER_SIZE), ...u32(COVER_SIZE), 8, 2, 0, 0, 0]),
    ...pngChunk('IDAT', zlibStored(pixels)),
    ...pngChunk('IEND', []),
  ]);
  drawn.set(index, png);
  return png;
}
