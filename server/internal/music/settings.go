package music

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Settings are what an administrator chose for the music of the whole house.
type Settings struct {
	OnlineLyrics bool // LRCLIB is asked for words (ADR 0188)
}

// ReadSettings reads them.
func ReadSettings(ctx context.Context, db Querier) (s Settings, err error) {
	err = db.QueryRow(ctx, `SELECT online_lyrics FROM music_settings`).Scan(&s.OnlineLyrics)
	return s, wrap("read music settings", err)
}

// ChangeSettings stores the settings that are not nil.
func ChangeSettings(ctx context.Context, pool *pgxpool.Pool, onlineLyrics *bool) error {
	_, err := pool.Exec(ctx, `UPDATE music_settings SET online_lyrics = coalesce($1, online_lyrics)`, onlineLyrics)
	return wrap("save music settings", err)
}
