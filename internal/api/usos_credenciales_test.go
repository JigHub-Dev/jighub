package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// El token SCIM y desde dónde se usó solo lo ve quien posee la organización.
func TestElUltimoUsoDeSCIMSoloLoVeQuienPoseeLaOrganizacion(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	raw, _, err := m.acc.CreateScimToken(ctx, m.caller(m.olga), m.org, "Okta", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.acc.ScimAuthenticate(ctx, m.org.Slug, raw, "198.51.100.9"); err != nil {
		t.Fatal(err)
	}
	usos := func(token string) []any {
		code, obj, _ := m.send("GET", "/api/v1/user/credential-uses", token, "")
		if code != http.StatusOK {
			t.Fatalf("usos: %d %v", code, obj)
		}
		for _, c := range []string{raw, token} {
			if strings.Contains(fmt.Sprint(obj), c) {
				t.Fatal("la lista enseña un secreto")
			}
		}
		got, _ := obj["credentials"].([]any)
		return got
	}
	olga := usos(m.token(t, m.olga, m.olga, authz.UserRead, authz.AccountSessions, authz.OrgSecurityRead))
	if len(olga) != 1 {
		t.Fatalf("la dueña: %v", olga)
	}
	if x := olga[0].(map[string]any); x["last_ip"] != "198.51.100.9" || x["last_used_at"] == nil || x["organization"] != "acme" {
		t.Errorf("último uso: %v", x)
	}
	if ana := usos(m.token(t, m.ana, m.ana, authz.UserRead, authz.AccountSessions)); len(ana) != 0 {
		t.Errorf("quien no posee la organización lo ve: %v", ana)
	}
}
