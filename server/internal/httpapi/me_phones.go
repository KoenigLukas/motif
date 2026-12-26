package httpapi

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The phones remembered for the caller (FR-AUDIO-024, ADR 0143).

func init() { implementApp("listMyBluetoothPhones", "forgetMyBluetoothPhone") }

func (e apiError) VisitListMyBluetoothPhonesResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitForgetMyBluetoothPhoneResponse(w http.ResponseWriter) error { return e.write(w) }

func (a noContent) VisitForgetMyBluetoothPhoneResponse(w http.ResponseWriter) error {
	return a.write(w)
}

func (a jsonOK) VisitListMyBluetoothPhonesResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// ListMyBluetoothPhones lists the caller's own remembered phones, last used
// first, also for an administrator. A speaker the caller may not see is null
// (FR-PERM-004).
func (s *appServer) ListMyBluetoothPhones(ctx context.Context, _ appapi.ListMyBluetoothPhonesRequestObject) (appapi.ListMyBluetoothPhonesResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	items, fail := readTx(ctx, s, "listMyBluetoothPhones", func(ctx context.Context, q *db.Queries) ([]appapi.RememberedPhone, error) {
		rows, err := q.ListRememberedPhones(ctx, caller.UserID)
		if err != nil {
			return nil, err
		}
		speakers := make([]pgtype.UUID, len(rows))
		for i, r := range rows {
			speakers[i] = r.SpeakerID
		}
		rights, err := RightsOn(q).Speakers(ctx, caller, speakers)
		if err != nil {
			return nil, err
		}
		items := make([]appapi.RememberedPhone, len(rows))
		for i, r := range rows {
			items[i] = appapi.RememberedPhone{
				Id:         openapi_types.UUID(r.ID.Bytes),
				Name:       r.Name,
				PairedAt:   r.PairedAt.UTC(),
				LastUsedAt: r.LastUsedAt.UTC(),
			}
			if rights[r.SpeakerID].Use {
				items[i].Speaker = &appapi.SpeakerRef{
					Id:     openapi_types.UUID(r.SpeakerID.Bytes),
					Name:   r.SpeakerName,
					Online: s.liveness.Online(store.UUIDOf(r.SpeakerID)),
				}
			}
		}
		return items, nil
	})
	if fail != nil {
		return *fail, nil
	}
	return jsonOK{body: appapi.ListMyBluetoothPhones200JSONResponse{Items: items}}, nil
}

// ForgetMyBluetoothPhone deletes one of the caller's remembered phones. A
// phone of another user or an unknown one answers 404 not_found, which is the
// operation's custom authorization rule. The speaker deletes its key at its
// next Bluetooth start (ADR 0143 point 3).
func (s *appServer) ForgetMyBluetoothPhone(ctx context.Context, req appapi.ForgetMyBluetoothPhoneRequestObject) (appapi.ForgetMyBluetoothPhoneResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	n, err := s.queries.DeleteRememberedPhone(dctx, db.DeleteRememberedPhoneParams{
		ID: pgtype.UUID{Bytes: req.PhoneId, Valid: true}, UserID: caller.UserID,
	})
	switch {
	case err != nil:
		return s.storeFailure(ctx, "forgetMyBluetoothPhone", err), nil
	case n == 0:
		return errNotFound, nil
	}
	return noContent{}, nil
}
