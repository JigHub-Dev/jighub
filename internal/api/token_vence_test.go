package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

const cabeceraVence = "Jighub-Token-Expires"

func TestAvisaDeQueElTokenVence(t *testing.T) {
	f := setup(t)
	raw := f.token(t, f.bot, f.ana, authz.ProjectRead)
	if code, _, _, h := f.get("/api/v1/projects", raw); code != 200 || h.Get(cabeceraVence) != "" {
		t.Fatalf("con 30 días no avisa: %d %q", code, h.Get(cabeceraVence))
	}
	vence := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)
	if _, err := f.pool.Exec(context.Background(), "UPDATE api_tokens SET expires_at = $1", vence); err != nil {
		t.Fatal(err)
	}
	if code, _, _, h := f.get("/api/v1/projects", raw); code != 200 || h.Get(cabeceraVence) != vence.Format(time.RFC3339) {
		t.Fatalf("con 3 días avisa: %d %q, quería %s", code, h.Get(cabeceraVence), vence.Format(time.RFC3339))
	}
	if _, _, _, h := f.get("/api/v1/projects", ""); h.Get(cabeceraVence) != "" {
		t.Fatalf("sin token no hay nada que vencer: %q", h.Get(cabeceraVence))
	}
}

// deAplicacion autentica como el servidor OAuth: un token de una hora que se renueva solo.
type deAplicacion struct{ who store.User }

func (o deAplicacion) Authenticate(context.Context, string, string) (tokens.Principal, error) {
	scope := authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.ProjectRead: true}}
	tok := store.ApiToken{ID: scope.ID, UserID: o.who.ID, Prefix: tokens.PrefixOAuthAccess}
	tok.ExpiresAt.Time, tok.ExpiresAt.Valid = time.Now().Add(time.Hour), true
	return tokens.Principal{Actor: authz.ActorOf(o.who).WithToken(scope), Audience: tokens.AudienceAPI, App: uuid.New(), Token: tok}, nil
}

func TestElTokenDeAplicacionNoAvisa(t *testing.T) {
	f := setup(t)
	f.tok.OAuth = deAplicacion{f.ana}
	if code, _, _, h := f.get("/api/v1/projects", tokens.PrefixOAuthAccess+"app"); code != 200 || h.Get(cabeceraVence) != "" {
		t.Fatalf("%d %q", code, h.Get(cabeceraVence))
	}
}
