package auth_test

import (
	"context"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Un intento con passkey solo sale en el registro de la dueña de la credencial: el identificador de usuario lo escribe quien
// entra y no basta para escribir en la cuenta de otra persona.
func TestFailedPasskeyEntryOnlyReachesTheCredentialOwner(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	s, err := auth.New(pool, q, base, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	dev := newAuthenticator(t)
	cer, creation, err := s.BeginRegistration(ctx, "carmen", "Carmen")
	if err != nil {
		t.Fatal(err)
	}
	carmen, _, err := s.FinishRegistration(ctx, cer, dev.create(t, creation.Response.Challenge.String()), auth.Client{UserAgent: "t"})
	if err != nil {
		t.Fatal(err)
	}
	beto, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	lines := func(handle string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = $1 AND resource_kind = 'user' AND resource_id = $2`,
			audit.AccountLoginFailed, handle).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	fail := func(d *authenticator, userHandle []byte, tamper bool) {
		t.Helper()
		cer, assertion, err := s.BeginLogin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.FinishLogin(ctx, cer, d.get(t, assertion.Response.Challenge.String(), userHandle, tamper), auth.Client{IP: "198.51.100.7"}); err == nil {
			t.Fatal("no debía entrar")
		}
		s.WaitNotes()
	}

	fail(newAuthenticator(t), carmen.ID[:], false) // credencial desconocida con el identificador de Carmen
	fail(dev, beto.ID[:], false)                   // credencial de Carmen con el identificador de Beto
	if a, b := lines("carmen"), lines("beto"); a != 0 || b != 0 {
		t.Fatalf("un tercero escribió en un registro ajeno: carmen %d, beto %d", a, b)
	}

	fail(dev, carmen.ID[:], true)
	if n := lines("carmen"); n != 1 {
		t.Fatalf("la passkey de Carmen con una firma que no vale: %d líneas", n)
	}
	for range 6 {
		fail(dev, carmen.ID[:], true)
	}
	if a, b := lines("carmen"), lines("beto"); a != 3 || b != 0 {
		t.Fatalf("el tope por hora: carmen %d, beto %d", a, b)
	}
}
