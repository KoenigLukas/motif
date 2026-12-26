-- The symbol a user chose for a room or a speaker group (D-236, ADR 0118,
-- DR-ROOM-001, DR-GRP-001). ADR 0029: goose migration, forward only
-- (ADR 0020). Never edit this file once merged;
-- server/migrations/migrations.sum holds its checksum.
--
-- Both columns are null for existing rows: no symbol is chosen, and the web
-- interface suggests one from the name. The CHECK lists the values of
-- EntitySymbol in app-api.yaml; a new symbol needs a new migration
-- (TestSchemaMatchesDataModel guards that they stay equal).

-- +goose Up

-- Rooms. DR-ROOM-001.
ALTER TABLE rooms
    ADD COLUMN symbol text CHECK (symbol IN (
        'house', 'sofa', 'bed', 'cooking_pot', 'dining', 'bath', 'desk', 'plant',
        'sun', 'stairs_down', 'stairs_up', 'car', 'tools', 'dumbbell', 'book', 'tv',
        'gamepad', 'toy_brick', 'washing_machine', 'door', 'flame', 'waves',
        'coffee', 'music'));

-- Speaker groups. DR-GRP-001.
ALTER TABLE speaker_groups
    ADD COLUMN symbol text CHECK (symbol IN (
        'house', 'sofa', 'bed', 'cooking_pot', 'dining', 'bath', 'desk', 'plant',
        'sun', 'stairs_down', 'stairs_up', 'car', 'tools', 'dumbbell', 'book', 'tv',
        'gamepad', 'toy_brick', 'washing_machine', 'door', 'flame', 'waves',
        'coffee', 'music'));
