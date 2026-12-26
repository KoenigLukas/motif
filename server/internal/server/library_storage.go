package server

import (
	"context"
	"log/slog"
	"sync"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/httpapi"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// maxStartSweeps bounds how many library roots the start sweeps at once.
const maxStartSweeps = 4

// libraryDataRoot builds the data root of server-created libraries from
// library.data_root and creates the directory. An invalid path stops the
// start; a directory that cannot be created is logged and server-created
// libraries then fail with 500 until it exists (the volume may come up
// late), like any other write into it (ADR 0063 point 2).
func libraryDataRoot(cfg config.Library, log *slog.Logger) (*library.DataRoot, error) {
	root, err := library.NewDataRoot(cfg.DataRoot)
	if err != nil {
		return nil, &StartError{Step: "library data root", Err: err}
	}
	if err := root.Ensure(); err != nil {
		log.LogAttrs(context.Background(), slog.LevelError, "library data root not created",
			slog.String("path", root.Path()), slog.String("error", err.Error()))
	}
	return root, nil
}

// uploadConfig maps library.upload_* to the upload limits of the handlers.
func uploadConfig(cfg config.Library) httpapi.UploadConfig {
	return httpapi.UploadConfig{
		MaxFileBytes:  int64(cfg.UploadMaxFileBytes),
		MinFreeBytes:  int64(cfg.UploadMinFreeBytes),
		MaxConcurrent: cfg.UploadMaxConcurrent,
	}
}

// sweepLibraryTemp removes the stale upload temp files of every enabled
// server_folder library, once at start (ADR 0063 point 7). Each sweep is
// bounded by the check timeout, so a hung share delays the start by at most
// that; a failed sweep is logged and skipped.
func sweepLibraryTemp(ctx context.Context, libs []db.AudioLibrary, opts library.Options, log *slog.Logger) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxStartSweeps)
	for _, l := range libs {
		if !l.Enabled || l.Kind != string(library.KindServerFolder) {
			continue
		}
		root, err := library.New(library.KindServerFolder, l.RootPath, "", opts)
		if err != nil {
			log.LogAttrs(ctx, slog.LevelWarn, "library root not swept", slog.String("error", err.Error()))
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			n, err := root.SweepTemp(ctx)
			switch {
			case err != nil:
				log.LogAttrs(ctx, slog.LevelWarn, "library temp files not swept",
					slog.String("library", l.Name), slog.String("error", err.Error()))
			case n > 0:
				log.LogAttrs(ctx, slog.LevelInfo, "stale library temp files removed",
					slog.String("library", l.Name), slog.Int("files", n))
			}
		}()
	}
	wg.Wait()
}
