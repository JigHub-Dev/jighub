package accounts_test

import (
	"context"
	"crypto/sha256"
	"testing"

	"jighub/internal/accounts"
)

// Al borrar la cuenta no queda con qué acceso estaba ni lo anotado de sus secretos vistos escritos (la huella la señalaría).
func TestBorrarLaCuentaNoDejaAntiguoMiembroNiHuellas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	mine, theirs := sha256.Sum256([]byte("de quien se va")), sha256.Sum256([]byte("de otra persona"))
	for hash, user := range map[[32]byte]any{mine: e.reader.ID, theirs: e.maint.ID} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at)
			VALUES ($1, 'CI', 'jh_pat_', $2, '{project.read}', now() + interval '1 day')`, user, hash[:]); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO token_sightings (token_hash, prefix, place_kind, noticed_at) VALUES ($1, 'jh_pat_', 'security', now())`,
			hash[:]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.CloseAccount(ctx, e.caller(e.reader), accounts.ClosingInput{Typed: e.reader.Handle}); err != nil {
		t.Fatal(err)
	}
	var former, sightings, others int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM org_former_members WHERE user_id = $1),
		(SELECT count(*) FROM token_sightings WHERE token_hash = $2), (SELECT count(*) FROM token_sightings WHERE token_hash = $3)`,
		e.reader.ID, mine[:], theirs[:]).Scan(&former, &sightings, &others); err != nil {
		t.Fatal(err)
	}
	if former != 0 || sightings != 0 || others != 1 {
		t.Fatalf("antiguo miembro %d, huellas suyas %d, de otra %d", former, sightings, others)
	}
}

func TestBorrarLaOrganizacionNoDejaAntiguosMiembros(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO org_former_members (org_id, user_id, role) VALUES ($1, $2, 'reader')`, other.ID, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteOrg(ctx, e.caller(e.admin), other, other.Slug); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM org_former_members`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("quedan %d: %v", n, err)
	}
}
