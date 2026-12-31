-- The floors of the house, the floor of a room and its place there (D-288,
-- ADR 0189).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

-- DR-ROOM-002, FR-ROOM-011. position 0 is the lowest floor; a deletion may
-- leave gaps. The deferred constraint lets one transaction reorder them.
CREATE TABLE floors (
    id         uuid        NOT NULL,
    name       text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    position   integer     NOT NULL CHECK (position >= 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT floors_pkey PRIMARY KEY (id),
    CONSTRAINT floors_position_key UNIQUE (position) DEFERRABLE INITIALLY DEFERRED
);
CREATE UNIQUE INDEX floors_name_lower_key ON floors (lower(name));

-- place_x and place_z are the middle of the room in centimetres from the
-- axis of the house (FR-ROOM-012).
ALTER TABLE rooms
    ADD COLUMN floor_id uuid REFERENCES floors (id) ON DELETE SET NULL,
    ADD COLUMN place_x integer CHECK (place_x BETWEEN -10000 AND 10000),
    ADD COLUMN place_z integer CHECK (place_z BETWEEN -10000 AND 10000),
    ADD CONSTRAINT rooms_place_check CHECK ((place_x IS NULL) = (place_z IS NULL));
CREATE INDEX rooms_floor_id_idx ON rooms (floor_id);

-- A room that changes its floor loses its place, also when the floor is
-- deleted (ON DELETE SET NULL).

-- +goose StatementBegin
CREATE FUNCTION rooms_clear_place() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.place_x := NULL;
    NEW.place_z := NULL;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER rooms_floor_change_clears_place
    BEFORE UPDATE OF floor_id ON rooms
    FOR EACH ROW
    WHEN (OLD.floor_id IS DISTINCT FROM NEW.floor_id)
    EXECUTE FUNCTION rooms_clear_place();
