package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/store"
)

var orgHookIDRe = regexp.MustCompile(`/orgs/equipo/webhooks/([0-9a-f-]{36})`)

// Desde la web también: crear, editar, apagar, encender, rotar y borrar un webhook de organización avisan a las demás dueñas.
func TestWebhooksDeOrganizacionDesdeLaWebAvisan(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	base := "/orgs/equipo/webhooks"
	form := url.Values{"nombre": {"CI"}, "url": {"https://ci.example.com/ruta-secreta"}, "formato": {"json"}, "alcance": {"todos"}}
	b := expect(t, e.cpost(t, base, form), 200, "Secreto de firma")
	detail := base + "/" + orgHookIDRe.FindStringSubmatch(b)[1]
	post := func(path string, v url.Values) {
		t.Helper()
		if w := e.cpost(t, path, v); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	post(detail, url.Values{"nombre": {"CI"}, "url": {""}, "formato": {"json"}, "alcance": {"todos"}}) // nada cambia: no avisa
	post(detail, url.Values{"nombre": {"CI"}, "url": {"https://otro.example.com/ruta-secreta"}, "formato": {"json"}, "alcance": {"todos"}})
	post(detail+"/activo", url.Values{"activo": {"no"}})
	post(detail+"/activo", url.Values{"activo": {"si"}})
	expect(t, e.cpost(t, detail+"/secreto", url.Values{}), 200, "whsec_")
	post(detail+"/borrar", url.Values{})

	rows, err := e.pl.Query(ctx, `SELECT resource_id, detail->>'cambio', detail::text FROM audit_events WHERE action = $1 ORDER BY id`, audit.OrgWebhookNotice)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var changes []string
	for rows.Next() {
		var to, change, raw string
		if err := rows.Scan(&to, &change, &raw); err != nil {
			t.Fatal(err)
		}
		if to != "beto" || strings.Contains(raw, "ruta-secreta") {
			t.Errorf("aviso a %s: %s", to, raw)
		}
		changes = append(changes, change)
	}
	if got := strings.Join(changes, ", "); got != "creó, cambió, apagó, encendió, rotó el secreto de, borró" {
		t.Fatalf("avisos: %q", got)
	}
}
