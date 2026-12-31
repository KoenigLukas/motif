-- An index of the songs of the libraries by their tags, with favourites,
-- playlists, the songs heard and corrections of the tags (ADR 0182).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.
--
-- The files stay the truth: every row of music_tracks can be read again from
-- its file. The other tables hang on it by library and item ID, and follow a
-- file that moved (ON UPDATE CASCADE).

-- +goose Up

CREATE TABLE music_tracks (
    library_id       uuid        NOT NULL REFERENCES audio_libraries (id) ON DELETE CASCADE,
    item_id          text        NOT NULL,
    folder           text        NOT NULL,
    file_name        text        NOT NULL,
    title            text        NOT NULL,
    tagged           boolean     NOT NULL,
    artist           text        NOT NULL,
    artist_name      text        NOT NULL,
    artist_id        text        NOT NULL,
    album            text        NOT NULL,
    album_artist     text        NOT NULL,
    album_artist_id  text        NOT NULL,
    album_id         text        NOT NULL,
    genre            text        NOT NULL,
    year             integer     NOT NULL,
    track_number     integer     NOT NULL,
    disc_number      integer     NOT NULL,
    duration_ms      bigint      NOT NULL,
    size_bytes       bigint      NOT NULL,
    modified_at      timestamptz NOT NULL,
    added_at         timestamptz NOT NULL,
    cover_item_id    text        NOT NULL,
    playable         boolean     NOT NULL,
    artist_key       text        COLLATE "C" NOT NULL,
    sort_title       text        COLLATE "C" NOT NULL,
    sort_artist      text        COLLATE "C" NOT NULL,
    sort_album       text        COLLATE "C" NOT NULL,
    search           text        COLLATE "C" NOT NULL,
    CONSTRAINT music_tracks_pkey PRIMARY KEY (library_id, item_id)
);
CREATE INDEX music_tracks_album_id_idx ON music_tracks (album_id);
CREATE INDEX music_tracks_artist_id_idx ON music_tracks (artist_id);

CREATE TABLE music_edits (
    library_id   uuid        NOT NULL,
    item_id      text        NOT NULL,
    title        text,
    artist       text,
    album        text,
    album_artist text,
    genre        text,
    year         integer,
    track_number integer,
    edited_at    timestamptz NOT NULL,
    CONSTRAINT music_edits_pkey PRIMARY KEY (library_id, item_id),
    CONSTRAINT music_edits_library_id_item_id_fkey FOREIGN KEY (library_id, item_id)
        REFERENCES music_tracks (library_id, item_id) ON UPDATE CASCADE ON DELETE CASCADE
);

CREATE TABLE music_favourites (
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    library_id uuid        NOT NULL,
    item_id    text        NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT music_favourites_pkey PRIMARY KEY (user_id, library_id, item_id),
    CONSTRAINT music_favourites_library_id_item_id_fkey FOREIGN KEY (library_id, item_id)
        REFERENCES music_tracks (library_id, item_id) ON UPDATE CASCADE ON DELETE CASCADE
);
CREATE INDEX music_favourites_library_id_item_id_idx ON music_favourites (library_id, item_id);

-- Personal data: what a user listened to; shown only to that user.
CREATE TABLE music_plays (
    id         uuid        NOT NULL,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    library_id uuid        NOT NULL,
    item_id    text        NOT NULL,
    played_at  timestamptz NOT NULL,
    CONSTRAINT music_plays_pkey PRIMARY KEY (id),
    CONSTRAINT music_plays_library_id_item_id_fkey FOREIGN KEY (library_id, item_id)
        REFERENCES music_tracks (library_id, item_id) ON UPDATE CASCADE ON DELETE CASCADE
);
CREATE INDEX music_plays_user_id_idx ON music_plays (user_id, library_id, item_id, played_at);
CREATE INDEX music_plays_library_id_item_id_idx ON music_plays (library_id, item_id);

CREATE TABLE playlists (
    id         uuid        NOT NULL,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    shared     boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT playlists_pkey PRIMARY KEY (id)
);
CREATE INDEX playlists_user_id_idx ON playlists (user_id);

CREATE TABLE playlist_items (
    playlist_id uuid    NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    position    integer NOT NULL,
    library_id  uuid    NOT NULL,
    item_id     text    NOT NULL,
    CONSTRAINT playlist_items_pkey PRIMARY KEY (playlist_id, position),
    CONSTRAINT playlist_items_library_id_item_id_fkey FOREIGN KEY (library_id, item_id)
        REFERENCES music_tracks (library_id, item_id) ON UPDATE CASCADE ON DELETE CASCADE
);
CREATE INDEX playlist_items_library_id_item_id_idx ON playlist_items (library_id, item_id);
