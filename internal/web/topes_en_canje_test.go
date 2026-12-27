package web_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// El token que entrega el servidor armado a un agente lleva los topes que puso su responsable en la web.
func TestElCanjeDelServidorLlevaLosTopesDelAgente(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.JigdAudiences = []string{ciJigdAud} })
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	robot, err := e.q.GetUserByHandle(ctx, "robot")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {"2"}, "archivos": {"5"}}), http.StatusSeeOther)
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &robot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := tokens.New(e.pl, authz.New(e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: robot, Name: "bot", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	status, body := (&canje{e: e, t: t}).token(url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "subject_token": {raw}})
	if status != http.StatusOK {
		t.Fatalf("canje: %d %v", status, body)
	}
	signed, _ := body["access_token"].(string)
	parts := strings.Split(signed, ".")
	if len(parts) != 3 {
		t.Fatalf("no es un JWT: %v", body)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	if claims["max_changes_per_hour"] != float64(2) || claims["max_files_per_change"] != float64(5) {
		t.Errorf("topes en el token: %v", claims)
	}
}
