package web_test

import (
	"context"
	"encoding/base64"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/secret"
	"jighub/internal/store"
)

func flashText(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	c := cookieOf(w, "jighub_aviso")
	if c == nil {
		t.Fatalf("sin aviso: %d", w.Code)
	}
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Dar un rol a un agente de la organización avisa de que sus tokens vivos lo heredan; sin tokens no dice nada.
func TestRolAAgenteDeOrganizacionAvisaDeSusTokens(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "casa", DisplayName: "casa", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e, "ana")
	give := func() string {
		t.Helper()
		w := e.cpost(t, "/equipo/jig/ajustes/acceso/usuario", url.Values{"usuario": {"casa"}, "rol": {"contributor"}})
		return flashText(t, w)
	}
	const notice = "Los tokens vivos de @casa heredan este acceso."
	if got := give(); strings.Contains(got, notice) {
		t.Errorf("sin tokens no hay nada que avisar: %q", got)
	}
	if _, err := e.q.CreateToken(ctx, store.CreateTokenParams{UserID: bot.ID, Name: "t", Prefix: "jh_agt_x", TokenHash: secret.Hash("jh_agt_casa"),
		Permissions: []string{"project.read"}, CreatedBy: &ana.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if got := give(); !strings.Contains(got, notice) {
		t.Errorf("con un token vivo: %q", got)
	}
}
