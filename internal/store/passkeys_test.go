package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
)

func samplePasskey() domain.Passkey {
	return domain.Passkey{Name: "Phone", Domain: "vv.example.com", Credential: domain.PasskeyCredential{
		ID: []byte("id"), UserHandle: []byte("handle"), PublicKey: []byte("key"), SignCount: 1, BackupEligible: true,
	}}
}

func TestPasskeySurvivesPasswordChangeUntilDeleted(t *testing.T) {
	db, ctx := migratedDB(t), context.Background()
	setupAccount(t, db)
	added, err := db.Auth().AddPasskey(ctx, setupSession, samplePasskey(), authNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Auth().ChangePassword(ctx, "new-hash", authNow); err != nil {
		t.Fatal(err)
	}
	want := samplePasskey()
	want.ID, want.CreatedAt = added.ID, authNow
	if got, err := db.Auth().ListPasskeys(ctx); err != nil || !reflect.DeepEqual(got, []domain.Passkey{want}) {
		t.Errorf("ListPasskeys = %+v, %v, want %+v", got, err, want)
	}
	// The password change ended the session that could add another.
	if _, err := db.Auth().AddPasskey(ctx, setupSession, domain.Passkey{}, authNow); !errors.Is(err, domain.ErrSessionNotValid) {
		t.Errorf("AddPasskey err = %v, want ErrSessionNotValid", err)
	}
	if err := db.Auth().DeletePasskey(ctx, added.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := db.Auth().ListPasskeys(ctx); err != nil || len(got) != 0 {
		t.Errorf("削除後の ListPasskeys = %+v, %v", got, err)
	}
}

func TestAddPasskeySession(t *testing.T) {
	db, ctx := migratedDB(t), context.Background()
	setupAccount(t, db)
	passkey, err := db.Auth().AddPasskey(ctx, setupSession, samplePasskey(), authNow)
	if err != nil {
		t.Fatal(err)
	}
	valid := func(token string) bool {
		_, ok, err := db.Auth().Session(ctx, token, authNow)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	passkey.Credential.SignCount = 9
	now := authNow.Add(time.Hour)
	session := domain.NewSession{Token: "new", AccountVersion: 1, ReplaceToken: setupSession}
	if err := db.Auth().AddPasskeySession(ctx, passkey, session, now); err != nil {
		t.Fatal(err)
	}
	if !valid("new") || valid(setupSession) {
		t.Error("新しいセッションが前のセッションを置き換えていない")
	}
	got, err := db.Auth().ListPasskeys(ctx)
	if err != nil || got[0].Credential.SignCount != 9 || !got[0].LastUsedAt.Equal(now) {
		t.Errorf("ListPasskeys = %+v, %v", got, err)
	}

	if err := db.Auth().DeletePasskey(ctx, passkey.ID); err != nil {
		t.Fatal(err)
	}
	session = domain.NewSession{Token: "late", AccountVersion: 1}
	if err := db.Auth().AddPasskeySession(ctx, passkey, session, now); !errors.Is(err, domain.ErrNotFound) || valid("late") {
		t.Errorf("消したパスキー: err = %v", err)
	}
}
