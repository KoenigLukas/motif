package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("listLibraries", "createLibrary", "publishLibrary")
}

// Audio libraries (FR-AUDIO-012, FR-AUDIO-013, FR-AUDIO-015, DR-AUDIO-002,
// D-075). The router has applied library_browse (listLibraries) or admin
// (createLibrary, publishLibrary). File access goes through package library
// with s.library (ADR 0054); its error texts may name host paths and only
// go to the log.

func (e apiError) VisitListLibrariesResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitCreateLibraryResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitPublishLibraryResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListLibrariesResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitPublishLibraryResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// createdLibrary answers 201 with the library and its Location.
type createdLibrary struct {
	lib appapi.Library
}

func (a createdLibrary) VisitCreateLibraryResponse(w http.ResponseWriter) error {
	w.Header().Set("Location", "/api/v1/libraries/"+a.lib.Id.String())
	return writeJSON(w, http.StatusCreated, a.lib)
}

// Problems of the library fields.
const (
	// ProblemCredentialsNotAllowed: a root path or mount source carries
	// credentials (userinfo before a host, or a password, user name or
	// credentials option); DR-AUDIO-002 stores none.
	ProblemCredentialsNotAllowed = "credentials_not_allowed"
	// ProblemUnavailable: the root is not a readable directory now, or not
	// the expected mount (FR-AUDIO-012, FR-AUDIO-015).
	ProblemUnavailable = "unavailable"
)

// Problems of the library root rules (ADR 0063 point 2).
const (
	// ProblemInsideDataRoot: a typed root lies in the server's data root, or
	// in a folder of the refusal list (library.RefusedRoots).
	ProblemInsideDataRoot = "inside_data_root"
	// ProblemNotChangeable: the root of a server-created library is fixed.
	ProblemNotChangeable = "not_changeable"
)

// UploadConfig holds the upload limits of library.upload_* (ADR 0063); the
// upload handlers (FEAT-021.9) read them from appServer.upload.
type UploadConfig struct {
	// MaxFileBytes is the largest uploaded file.
	MaxFileBytes int64
	// MinFreeBytes is the free space that must remain for an upload to start.
	MinFreeBytes int64
	// MaxConcurrent is the most uploads running at once.
	MaxConcurrent int
}

// errNoDataRoot: the server has no data root, so it cannot create a library
// folder (a server built without one, as in unit tests).
var errNoDataRoot = errors.New("no library data root configured")

// canUploadTo reports whether the library offers uploads at all: a
// server_folder whose root was writable at the last check (Writable is false
// while unavailable and for nas_mount). The caller's Manage is added by the
// view (D-176, ADR 0063 point 3).
func canUploadTo(l db.AudioLibrary) bool {
	return l.Kind == string(library.KindServerFolder) && l.Writable
}

// libraryWritable reports whether the root of a library of kind is writable
// now. Always false for a nas_mount (FR-AUDIO-015) and for an unavailable
// root. Only the end of ctx is an error.
func libraryWritable(ctx context.Context, root *library.Root, kind string, available bool) (bool, error) {
	if !available || kind != string(library.KindServerFolder) {
		return false, nil
	}
	return root.Writable(ctx)
}

var (
	errLibraryNameTaken = apiError{code: errcode.NameTaken, msg: "Another library already has this name."}
	errLibraryNotFound  = apiError{code: errcode.NotFound, msg: "No library has this ID."}
)

// libraryView maps a stored library to its Library answer. Administrators
// get every field and both rights; other readers only id, name, published,
// availability and their rights, never the root path or mount details
// (FR-AUDIO-013). A reader is only shown a library they have Use on
// (listLibraries), so rights.use is true; readerLibraryView sets Manage.
func libraryView(l db.AudioLibrary, admin bool) appapi.Library {
	v := appapi.Library{
		Id:           openapi_types.UUID(l.ID.Bytes),
		Name:         l.Name,
		Symbol:       entitySymbol(l.Symbol),
		Published:    l.Published,
		Availability: appapi.LibraryAvailability(l.Availability),
		CanUpload:    admin && canUploadTo(l),
		Rights:       appapi.CallerRights{Use: true, Manage: admin},
	}
	if !admin {
		return v
	}
	kind := appapi.LibraryKind(l.Kind)
	root := l.RootPath
	enabled := l.Enabled
	v.Kind = &kind
	v.RootPath = &root
	v.Enabled = &enabled
	serverCreated, writable := l.ServerCreated, l.Writable
	v.ServerCreated, v.Writable = &serverCreated, &writable
	v.ExpectedMountSource = l.ExpectedMountSource
	if l.AvailabilityCheckedAt != nil {
		t := l.AvailabilityCheckedAt.UTC()
		v.AvailabilityCheckedAt = &t
	}
	return v
}

// readerLibraryView is the Library answer for a non-administrator with Use
// on the library, and Manage when a grant gives it (D-176).
func readerLibraryView(l db.AudioLibrary, manage bool) appapi.Library {
	v := libraryView(l, false)
	v.Rights = appapi.CallerRights{Use: true, Manage: manage}
	v.CanUpload = manage && canUploadTo(l)
	return v
}

// loadLibrary reads one library. ok is false with the answer to return:
// 404 for no library with the ID, or a store failure. For the later
// library operations (updateLibrary, deleteLibrary, browseLibrary).
func (s *appServer) loadLibrary(ctx context.Context, q *db.Queries, op string, id pgtype.UUID) (db.AudioLibrary, apiError, bool) {
	l, err := q.GetLibrary(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return db.AudioLibrary{}, errLibraryNotFound, false
	case err != nil:
		return db.AudioLibrary{}, s.storeFailure(ctx, op, err), false
	}
	return l, apiError{}, true
}

// publishLibraryEvent publishes a `library` resource_changed event after
// the commit: to administrators, to the holders of a grant on the library,
// and also to every user with Use on a playback target when the library is
// published before or after the change (published, audience.LibraryOf). A
// failed audience read is logged, not an error of the request, since the
// change is committed.
func (s *appServer) publishLibraryEvent(ctx context.Context, op string, id pgtype.UUID, published, enabled bool) {
	aud, err := audience.LibraryOf(ctx, s.queries, id, published, enabled)
	if err != nil {
		s.storeFailure(ctx, op+" event audience", err)
		return
	}
	s.publish(ctx, events.Changed(events.ResourceLibrary, store.UUIDOf(id)), aud)
}

// refusedRoot reports whether a typed root overlaps the data root (in it, or
// a parent of it; ADR 0063 point 2) or is equal to or under a folder of the
// refusal list (system folders and the server's own folders, audit
// 2026-12-13 F-11). Both answer /rootPath inside_data_root: the contract has
// no other problem for a root in storage the server owns.
func (s *appServer) refusedRoot(rootPath string) bool {
	return (s.dataRoot != nil && s.dataRoot.Overlaps(rootPath)) || s.library.Refused.Refuses(rootPath)
}

// libraryRoot describes the root of a library for package library, with
// the configured check timeout and mount table.
func (s *appServer) libraryRoot(kind, rootPath string, source *string) (*library.Root, error) {
	src := ""
	if source != nil {
		src = *source
	}
	return library.New(library.Kind(kind), rootPath, src, s.library)
}

// authorityOf returns the authority of a location: after a URL scheme
// ("smb://"), after a leading "//" or "\\" (a CIFS share), or, for a value
// that does not start with a slash, before its first slash (an NFS
// "host:/export"). A value with one leading slash is a local path and has
// none.
func authorityOf(v string) string {
	switch {
	case strings.Contains(v, "://"):
		v = v[strings.Index(v, "://")+3:]
	case strings.HasPrefix(v, "//"), strings.HasPrefix(v, `\\`):
		v = v[2:]
	case strings.HasPrefix(v, "/"):
		return ""
	}
	if i := strings.IndexAny(v, `/\`); i >= 0 {
		v = v[:i]
	}
	return v
}

// credentialOption matches a mount or URL option that carries a secret or
// an account: password=, pass=, credentials=, username= and their usual
// variants, at the start of the value or after a separator.
var credentialOption = regexp.MustCompile(`(?i)(^|[,;?&\s/])(password|passwd|pass|pwd|credentials|cred|username|user)=`)

// hasCredentials reports whether a root path or mount source carries
// credentials: userinfo ("user:pass@" or "user@") before a host, or a
// credential option (FR-AUDIO-012, DR-AUDIO-002). The server never stores
// NAS credentials; the host mounts the share (FR-AUDIO-015).
func hasCredentials(v string) bool {
	return strings.Contains(authorityOf(v), "@") || credentialOption.MatchString(v)
}

// libraryLocationProblems checks rootPath and expectedMountSource of a
// library of kind. source is nil or the trimmed, non-empty mount source.
func libraryLocationProblems(kind, rootPath string, source *string) []FieldProblem {
	return append(rootPathProblems(rootPath), sourceProblems(kind, source)...)
}

// rootPathProblems checks a typed rootPath. LibraryCreate and LibraryUpdate
// share its rules (app-api.yaml gives both the same pattern and maxLength), so
// create and update use the LibraryCreate values. Lengths count characters,
// as JSON Schema's maxLength does.
func rootPathProblems(rootPath string) []FieldProblem {
	var problems []FieldProblem
	switch {
	case !appapi.RuleLibraryCreateRootPath.MatchString(rootPath):
		problems = append(problems, FieldProblem{Field: "/rootPath", Problem: ProblemInvalidFormat})
	case utf8.RuneCountInString(rootPath) > appapi.RuleLibraryCreateRootPathMaxLength:
		problems = append(problems, FieldProblem{Field: "/rootPath", Problem: ProblemTooLong})
	case hasCredentials(rootPath):
		problems = append(problems, FieldProblem{Field: "/rootPath", Problem: ProblemCredentialsNotAllowed})
	}
	return problems
}

// sourceProblems checks the expected mount source of a library of kind, for
// create and update alike (their maxLength is the same), in characters.
func sourceProblems(kind string, source *string) []FieldProblem {
	var problems []FieldProblem
	switch {
	case source == nil:
		if kind == string(library.KindNASMount) {
			problems = append(problems, FieldProblem{Field: "/expectedMountSource", Problem: ProblemRequired})
		}
	case utf8.RuneCountInString(*source) > appapi.RuleLibraryCreateExpectedMountSourceMaxLength:
		problems = append(problems, FieldProblem{Field: "/expectedMountSource", Problem: ProblemTooLong})
	case hasCredentials(*source):
		problems = append(problems, FieldProblem{Field: "/expectedMountSource", Problem: ProblemCredentialsNotAllowed})
	}
	return problems
}

// trimmedSource is the mount source without surrounding whitespace, nil
// when absent or empty.
func trimmedSource(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil
	}
	return &t
}

// ListLibraries lists libraries ordered by name (listLibraries;
// FR-AUDIO-012, FR-AUDIO-013, D-075): every library with its administrative
// fields for an administrator, otherwise in the reader projection those the
// caller has Use on (D-176): the libraries they hold a grant on, whatever
// their publication or availability, and, with Use on a playback target,
// the published, enabled and available ones. Each carries the caller's
// rights and the newest covers. The request also asks for the due looks for
// those of the listed libraries (NewestCovers.ask), which run in the
// background.
func (s *appServer) ListLibraries(ctx context.Context, _ appapi.ListLibrariesRequestObject) (appapi.ListLibrariesResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	if c.IsAdmin {
		rows, err := s.queries.ListLibraries(dctx)
		if err != nil {
			return s.storeFailure(ctx, "listLibraries", err), nil
		}
		s.newest.ask(rows)
		items := make([]appapi.Library, 0, len(rows))
		for _, l := range rows {
			items = append(items, s.adminLibraryView(l))
		}
		return jsonOK{body: appapi.ListLibraries200JSONResponse{Items: items}}, nil
	}
	targetUse, err := s.queries.UserHasTargetUse(dctx, c.UserID)
	if err != nil {
		return s.storeFailure(ctx, "listLibraries", err), nil
	}
	rows, err := s.queries.VisibleLibrariesOfUser(dctx, db.VisibleLibrariesOfUserParams{UserID: c.UserID, TargetUse: targetUse})
	if err != nil {
		return s.storeFailure(ctx, "listLibraries", err), nil
	}
	libs := make([]db.AudioLibrary, 0, len(rows))
	items := make([]appapi.Library, 0, len(rows))
	for _, row := range rows {
		libs = append(libs, row.AudioLibrary)
		items = append(items, s.withNewestCovers(readerLibraryView(row.AudioLibrary, row.CanManage), row.AudioLibrary))
	}
	s.newest.ask(libs)
	return jsonOK{body: appapi.ListLibraries200JSONResponse{Items: items}}, nil
}

// CreateLibrary configures a library (createLibrary; FR-AUDIO-012,
// FR-AUDIO-015, DR-AUDIO-002). The root must be a readable directory (for
// nas_mount the expected mount) now; the library is stored unpublished
// (D-075) with that availability.
func (s *appServer) CreateLibrary(ctx context.Context, req appapi.CreateLibraryRequestObject) (appapi.CreateLibraryResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body needs a name, kind and rootPath.", FieldProblem{Field: "/name", Problem: ProblemRequired}), nil
	}
	b := req.Body
	name := strings.TrimSpace(b.Name)
	problems := validateName(name)
	kind := string(b.Kind)
	if kind != string(library.KindServerFolder) && kind != string(library.KindNASMount) {
		problems = append(problems, FieldProblem{Field: "/kind", Problem: ProblemUnknownValue})
	}
	source := trimmedSource(b.ExpectedMountSource)
	symbol, symbolProblems := validateSymbol(b.Symbol)
	problems = append(problems, symbolProblems...)
	// rootPath is optional for a server_folder (D-176, ADR 0063 point 2): the
	// server then creates the folder in its data root. A nas_mount needs one.
	serverCreated := b.RootPath == nil && kind == string(library.KindServerFolder)
	rootPath := ""
	switch {
	case serverCreated:
		problems = append(problems, sourceProblems(kind, source)...)
	case b.RootPath == nil:
		problems = append(problems, FieldProblem{Field: "/rootPath", Problem: ProblemRequired})
		problems = append(problems, sourceProblems(kind, source)...)
	default:
		problems = append(problems, libraryLocationProblems(kind, *b.RootPath, source)...)
		rootPath = path.Clean(*b.RootPath)
		if len(problems) == 0 && s.refusedRoot(rootPath) {
			problems = append(problems, FieldProblem{Field: "/rootPath", Problem: ProblemInsideDataRoot})
		}
	}
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}
	enabled := true
	if b.Enabled != nil {
		enabled = *b.Enabled
	}

	id, err := store.NewID()
	if err != nil {
		return s.storeFailure(ctx, "createLibrary", err), nil
	}
	if serverCreated {
		if s.dataRoot == nil {
			return s.storageFailure(ctx, "createLibrary", errNoDataRoot), nil
		}
		rootPath, err = s.dataRoot.CreateFolder(store.UUIDOf(id).String())
		if err != nil {
			return s.storageFailure(ctx, "createLibrary folder", err), nil
		}
	}
	kept := false
	defer func() {
		if serverCreated && !kept {
			if err := s.dataRoot.RemoveFolder(rootPath); err != nil {
				s.log.LogAttrs(ctx, slog.LevelWarn, "library folder not removed",
					slog.String("operation", "createLibrary"), slog.String("error", err.Error()))
			}
		}
	}()

	root, err := s.libraryRoot(kind, rootPath, source)
	if err != nil {
		if serverCreated {
			return s.storageFailure(ctx, "createLibrary root", err), nil
		}
		return fieldErrors(errcode.ValidationFailed, "The root path cannot describe a library.", FieldProblem{Field: "/rootPath", Problem: ProblemInvalidFormat}), nil
	}
	avail, err := root.Check(ctx)
	if err != nil {
		return s.storeFailure(ctx, "createLibrary check", err), nil
	}
	if !avail.Available && serverCreated {
		return s.storageFailure(ctx, "createLibrary check", errors.New("the new library folder is not readable: "+avail.Reason)), nil
	}
	if !avail.Available {
		s.log.LogAttrs(ctx, slog.LevelInfo, "library root refused",
			slog.String("operation", "createLibrary"), slog.String("reason", avail.Reason))
		msg := "The root path is not a readable directory on the server."
		if kind == string(library.KindNASMount) {
			msg = "The root path is not a readable directory with the expected mount on the server."
		}
		return fieldErrors(errcode.ValidationFailed, msg, FieldProblem{Field: "/rootPath", Problem: ProblemUnavailable}), nil
	}

	writable, err := libraryWritable(ctx, root, kind, true)
	if err != nil {
		return s.storeFailure(ctx, "createLibrary writable", err), nil
	}
	now := s.now()
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	l, err := s.queries.InsertLibrary(dctx, db.InsertLibraryParams{
		ID: id, Name: name, Kind: kind, RootPath: rootPath, ExpectedMountSource: source,
		Enabled: enabled, Availability: string(appapi.LibraryAvailabilityAvailable), AvailabilityCheckedAt: &now,
		ServerCreated: serverCreated, Writable: writable, Now: now, Symbol: symbol,
	})
	switch {
	case store.IsUniqueViolation(err, "audio_libraries_name_lower_key"):
		return errLibraryNameTaken, nil
	case err != nil:
		return s.storeFailure(ctx, "createLibrary", err), nil
	}
	kept = true
	s.publishLibraryEvent(dctx, "createLibrary", l.ID, l.Published, l.Enabled)
	s.music.ask([]db.AudioLibrary{l}, false)
	return createdLibrary{lib: s.adminLibraryView(l)}, nil
}

// PublishLibrary publishes a library to its shared audience
// (publishLibrary; FR-AUDIO-012, FR-AUDIO-013, D-075). The request confirms
// that the interface stated the audience. Publishing a published library
// changes nothing and publishes no event.
func (s *appServer) PublishLibrary(ctx context.Context, req appapi.PublishLibraryRequestObject) (appapi.PublishLibraryResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request must acknowledge the audience.", FieldProblem{Field: "/audienceAcknowledged", Problem: ProblemRequired}), nil
	}
	if !bodyHas(ctx, "audienceAcknowledged") {
		return fieldErrors(errcode.ValidationFailed, "The request must acknowledge the audience.", FieldProblem{Field: "/audienceAcknowledged", Problem: ProblemRequired}), nil
	}
	if !req.Body.AudienceAcknowledged {
		return fieldErrors(errcode.ValidationFailed, "The request must acknowledge the audience.", FieldProblem{Field: "/audienceAcknowledged", Problem: ProblemUnknownValue}), nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	row, err := s.queries.PublishLibrary(dctx, db.PublishLibraryParams{ID: pgtype.UUID{Bytes: req.LibraryId, Valid: true}, Now: s.now()})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errLibraryNotFound, nil
	case err != nil:
		return s.storeFailure(ctx, "publishLibrary", err), nil
	}
	l := db.AudioLibrary{
		ID: row.ID, Name: row.Name, Kind: row.Kind, RootPath: row.RootPath, ExpectedMountSource: row.ExpectedMountSource,
		Enabled: row.Enabled, Published: row.Published, Availability: row.Availability,
		AvailabilityCheckedAt: row.AvailabilityCheckedAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		ServerCreated: row.ServerCreated, Writable: row.Writable,
	}
	if !row.WasPublished {
		s.publishLibraryEvent(dctx, "publishLibrary", l.ID, true, l.Enabled)
	}
	return jsonOK{body: s.adminLibraryView(l)}, nil
}

// storageFailure logs a failure of the server's own library storage (the
// data root) and answers 500 internal_error; it is not a database fault.
func (s *appServer) storageFailure(ctx context.Context, op string, err error) apiError {
	s.log.LogAttrs(ctx, slog.LevelError, "library storage operation failed",
		slog.String("operation", op), slog.String("error", err.Error()))
	return apiError{code: errcode.InternalError, msg: "Internal server error."}
}
