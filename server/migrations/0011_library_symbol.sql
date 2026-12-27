-- The symbol an administrator chose for a library (D-269, DR-AUDIO-002,
-- ADR 0118). ADR 0029: goose migration, forward only (ADR 0020). Never edit
-- this file once merged; server/migrations/migrations.sum holds its checksum.
--
-- The column is null for existing rows: no symbol is chosen. The CHECK lists
-- the values of EntitySymbol in app-api.yaml, as in 0008_entity_symbols.sql
-- (TestSchemaMatchesDataModel guards that they stay equal).

-- +goose Up

ALTER TABLE audio_libraries
    ADD COLUMN symbol text CHECK (symbol IN (
        'house', 'sofa', 'bed', 'cooking_pot', 'dining', 'bath', 'desk', 'plant',
        'sun', 'stairs_down', 'stairs_up', 'car', 'tools', 'dumbbell', 'book', 'tv',
        'gamepad', 'toy_brick', 'washing_machine', 'door', 'flame', 'waves',
        'coffee', 'music'));
