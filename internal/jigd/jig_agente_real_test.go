package jigd_test

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"jighub/internal/cortejigd"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// mismoToken entrega siempre el primero que firmó: así se ve qué hace jigd con ese, no con uno recién sacado.
type mismoToken struct {
	de    jigd.Auth
	tok   string
	vence time.Time
}

func (m *mismoToken) Token(ctx context.Context, r jigd.TokenRequest) (string, time.Time, error) {
	if m.tok == "" {
		tok, vence, err := m.de.Token(ctx, r)
		if err != nil {
			return "", time.Time{}, err
		}
		m.tok, m.vence = tok, vence
	}
	return m.tok, m.vence, nil
}

// Contra un jigd real: con lo que un agente saca del canje (read y land) no se manda en nada más, y cortado deja de valer.
func TestRealTokenDeAgenteNoMandaYSeCorta(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := tokens.NewKeyring(ctx, q, func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }())
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	jd.Create("e2e", map[string]string{"a.txt": "a\n"})

	client := func(auth jigd.Auth) *jigd.Client {
		c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: auth})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	agente := client(&mismoToken{de: scopedAuth{keys: keys, aud: public, ana: ana, grant: func(string) string { return "project:e2e:read project:e2e:land" }}})
	if err := agente.Call(ctx, "log", map[string]any{"project": "e2e"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"trunk_create", "mark_create", "approve", "project_access", "token_revoke"} {
		err := agente.Call(ctx, op, map[string]any{"project": "e2e", "sub": "ana"}, nil)
		var je *jigd.Error
		if !errors.As(err, &je) || je.Code != "Forbidden" && je.Code != jigd.CodeOutdated {
			t.Errorf("«%s» con read y land: %v", op, err)
		}
	}

	servicio := client(scopedAuth{keys: keys, aud: public, ana: ana, grant: func(asked string) string { return asked }})
	err = cortejigd.Revocar(ctx, servicio, cortejigd.Corte{Sub: ana.Handle})
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == jigd.CodeOutdated {
		t.Skip("este jigd no tiene token_revoke")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := agente.Call(ctx, "log", map[string]any{"project": "e2e"}, nil); err == nil {
		t.Fatal("el token cortado sigue valiendo")
	}
}
