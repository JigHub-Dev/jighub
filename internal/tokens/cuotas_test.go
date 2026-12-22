package tokens_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// En el modo cloud una cuenta tiene un tope de tokens vigentes (Gratis: 5). Rotar reemplaza uno y no suma; revocar libera cupo.
func TestCuotaDeTokensPorPersona(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.tok.Quota = quota.New(e.pool, true)
	c := e.caller(e.person)
	in := tokens.CreateInput{Owner: e.person, Name: "t", Permissions: []authz.Action{authz.ProjectRead}}
	var ids []store.ApiToken
	for i := 0; i < 5; i++ {
		_, tk, err := e.tok.Create(ctx, c, in)
		if err != nil {
			t.Fatalf("token %d: %v", i+1, err)
		}
		ids = append(ids, tk)
	}
	_, _, err := e.tok.Create(ctx, c, in)
	kind(t, err, accounts.KindQuota, "sexto token")
	var ae *accounts.Error
	if !errors.As(err, &ae) || ae.Quota == nil || !strings.Contains(err.Error(), "@ana") || !strings.Contains(err.Error(), "Plan y facturación") {
		t.Errorf("el mensaje debe decir de quién y cómo subir el límite: %v", err)
	}
	var denied int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'quota.exceeded' AND result = 'denied'").Scan(&denied); err != nil || denied != 1 {
		t.Errorf("el rechazo debe quedar en la auditoría: %d %v", denied, err)
	}
	// Rotar a tope de cupo funciona: el nuevo reemplaza al viejo.
	if _, _, err := e.tok.Rotate(ctx, c, ids[0].ID, time.Hour); err != nil {
		t.Errorf("rotar no suma un token: %v", err)
	}
	// Revocar libera cupo (el viejo sigue vivo durante la gracia: con el nuevo hay 6 vigentes).
	for _, tk := range ids[:2] {
		if err := e.tok.Revoke(ctx, c, tk.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.tok.Create(ctx, c, in); err != nil {
		t.Errorf("tras revocar cabe otro: %v", err)
	}
	// En single no hay tope.
	e.tok.Quota = quota.New(e.pool, false)
	for i := 0; i < 8; i++ {
		if _, _, err := e.tok.Create(ctx, c, in); err != nil {
			t.Fatalf("single no limita tokens: %v", err)
		}
	}
}
