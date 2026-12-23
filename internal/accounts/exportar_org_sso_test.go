package accounts_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Las reglas de grupos del SSO salen en la exportación de su organización, sin nada de la conexión y sin las de otra.
func TestExportarLasReglasDeGruposSinSecretos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	for org, group := range map[uuid.UUID]string{e.org.ID: "ingenieria", other.ID: "grupo-ajeno"} {
		conn, err := e.q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: org, Name: "IdP",
			Issuer: "https://idp-" + group + ".test", ClientID: "cliente-" + group, ClientSecretSealed: []byte("sellado"),
			AllowedDomains: []string{group + ".test"}, DefaultRole: "reader", AcceptedAmr: []string{}, SessionHours: 168})
		if err != nil {
			t.Fatal(err)
		}
		role := "contributor"
		if err := e.q.CreateSSOGroupRule(ctx, store.CreateSSOGroupRuleParams{OrgID: org, ConnectionID: conn.ID, GroupValue: group, Role: &role}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := e.svc.ExportOrg(ctx, e.caller(e.owner), e.org, "", "reglas_de_grupos_sso")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data["reglas_de_grupos_sso"])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"ingenieria"`, `"contributor"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("falta %s en %s", want, raw)
		}
	}
	for _, leak := range []string{"grupo-ajeno", "cliente-", "idp-", "secret", "sellado"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("salió %q: %s", leak, raw)
		}
	}
}
