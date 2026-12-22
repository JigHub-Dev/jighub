package auth_test

import (
	"context"
	"testing"
)

// Los códigos de recuperación de una dirección demostrada con GitHub o Google también mueren con los demás de la cuenta; los de
// una dirección que escribió una organización no le tocan.
func TestCodigosDeRecuperacionDeLasIdentidades(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	u := a.person(t, "ana")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := a.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range [][]any{{"github", "1", "Ana@GitHub.test", true}, {"google", "2", "ana@google.test", true}, {"saml", "3", "ana@directorio.test", true}} {
		exec("INSERT INTO identities (user_id, provider, subject, email, email_verified) VALUES ($1, $2, $3, $4, $5)", append([]any{u.ID}, i...)...)
	}
	for _, mail := range []string{"ana@github.test", "ana@google.test", "ana@directorio.test"} {
		exec("INSERT INTO email_codes (id, purpose, email, code_hash, expires_at) VALUES (gen_random_uuid(), 'recuperar', $1, '\\x00', now() + interval '1 hour')", mail)
	}
	if err := a.q.DeleteRecoveryEmailCodesOfUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	var left []string
	if err := a.pool.QueryRow(ctx, "SELECT coalesce(array_agg(email ORDER BY email), '{}') FROM email_codes").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0] != "ana@directorio.test" {
		t.Fatalf("quedan %v", left)
	}
}
