//go:build integration

package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// Verifies: FR-AUDIO-024 (the list is private, administrators included, last
// used first; only the own phone is removed), FR-PERM-004 (a speaker the
// caller may not see is null), NFR-PERM-001
func TestMyBluetoothPhonesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	d := &rightsDB{t: t, pool: f.pool}
	annaID := f.account("anna", "anna password", false, nil)
	adminID := f.account("root", "root password", true, nil)
	anna, _ := f.signIn("anna", "anna password", "")
	admin, _ := f.signIn("root", "root password", "")
	kitchen := d.speaker("Kitchen", "adopted", pgtype.UUID{})
	patio := d.speaker("Patio", "adopted", pgtype.UUID{})
	d.speakerGrant(annaID, kitchen, false)

	start := f.clock.Now().UTC().Truncate(time.Second)
	remember := func(user, speaker pgtype.UUID, name *string, after time.Duration) {
		t.Helper()
		if err := store.RememberPhone(t.Context(), f.app.queries, store.PhoneUse{
			UserID: user, SpeakerID: speaker, NodePhoneID: newID(), Name: name, At: start.Add(after), Compared: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(who device) []appapi.RememberedPhone {
		t.Helper()
		resp := f.get("/me/bluetooth-phones", who)
		checkAnswer(t, resp, 200, "")
		var body appapi.ListMyBluetoothPhones200JSONResponse
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body.Items
	}
	forget := func(id uuid.UUID, who device, status int, code errcode.Code) {
		t.Helper()
		checkAnswer(t, f.send("DELETE", "/me/bluetooth-phones/"+id.String(), "", who), status, code)
	}

	if got := list(anna); len(got) != 0 {
		t.Errorf("phones before the first pairing = %+v", got)
	}
	name := "Anna's phone"
	remember(annaID, kitchen, &name, time.Minute)
	remember(annaID, patio, nil, 2*time.Minute)
	remember(adminID, patio, nil, 3*time.Minute)

	got := list(anna)
	if len(got) != 2 {
		t.Fatalf("anna's phones = %+v, want 2", got)
	}
	if got[0].Speaker != nil || got[0].Name != nil || !got[0].LastUsedAt.Equal(start.Add(2*time.Minute)) {
		t.Errorf("first = %+v, want the unnamed phone of the hidden speaker", got[0])
	}
	if p := got[1]; p.Name == nil || *p.Name != name || p.Speaker == nil || p.Speaker.Name != "Kitchen" ||
		p.Speaker.Id != uuid.UUID(kitchen.Bytes) || !p.PairedAt.Equal(start.Add(time.Minute)) {
		t.Errorf("second = %+v, want %q on Kitchen", p, name)
	}
	own := list(admin)
	if len(own) != 1 || own[0].Speaker == nil || own[0].Speaker.Name != "Patio" {
		t.Fatalf("the administrator's phones = %+v, want only their own", own)
	}

	forget(got[0].Id, admin, 404, errcode.NotFound)
	forget(own[0].Id, anna, 404, errcode.NotFound)
	forget(uuid.New(), anna, 404, errcode.NotFound)
	forget(got[0].Id, device{}, 401, errcode.Unauthenticated)
	forget(got[0].Id, anna, 204, "")
	forget(got[0].Id, anna, 404, errcode.NotFound)
	if left := list(anna); len(left) != 1 || left[0].Id != got[1].Id {
		t.Errorf("anna's phones after one removal = %+v", left)
	}
	if left := list(admin); len(left) != 1 {
		t.Errorf("the administrator's phones after anna's removal = %+v", left)
	}
}
