package accounts_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
)

// Los webhooks de organización de quien deja de ser dueña o sale siguen activos, y las demás dueñas reciben la lista con la
// máquina de destino de cada uno.
func TestWebhooksDeQuienDejaDeSerDuena(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const insert = `INSERT INTO webhooks (org_id, name, url, url_host, secret_sealed, created_by) VALUES ($1, $2, $3, $5, '\x01', $4)`
	for _, h := range [][2]string{{"nombre libre", "https://ejemplo.com/ruta-secreta?clave=consulta-secreta"}, {"otro", "https://usuario@otro.ejemplo.com/ruta-secreta"}} {
		if _, err := e.pool.Exec(ctx, insert, e.org.ID, h[0], h[1], e.owner.ID, audit.Destination(h[1])); err != nil {
			t.Fatal(err)
		}
	}
	// Quien no creó ninguno no genera aviso.
	if err := e.svc.RemoveMember(ctx, e.caller(e.admin), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetMemberRole(ctx, e.caller(e.admin), e.org, e.owner.ID, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.admin), e.org, e.owner.ID); err != nil {
		t.Fatal(err)
	}
	rows, err := e.pool.Query(ctx, `SELECT resource_id, detail::text FROM audit_events WHERE action = $1 ORDER BY id`, audit.OrgWebhookReview)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var to, raw string
		if err := rows.Scan(&to, &raw); err != nil {
			t.Fatal(err)
		}
		n++
		if to != "admin" {
			t.Errorf("aviso a %s", to)
		}
		var detail map[string]any
		if err := json.Unmarshal([]byte(raw), &detail); err != nil {
			t.Fatal(err)
		}
		title, body, href := notify.SecurityText(idioma.Con(ctx, "es"), audit.OrgWebhookReview, to, "", detail)
		if title == "" || href != "/orgs/acme/webhooks" || !strings.Contains(body, "ejemplo.com (json)") || !strings.Contains(body, "otro.ejemplo.com (json)") {
			t.Errorf("aviso: %q %q %q", title, body, href)
		}
		for _, secret := range []string{"ruta-secreta", "consulta-secreta", "usuario@", "nombre libre"} {
			if strings.Contains(raw, secret) || strings.Contains(body, secret) {
				t.Errorf("el aviso lleva %q: %s", secret, raw)
			}
		}
	}
	if n != 2 { // al dejar de ser dueña y al salir
		t.Fatalf("avisos: %d", n)
	}
	var active int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM webhooks WHERE org_id = $1 AND active AND paused_at IS NULL`, e.org.ID).Scan(&active); err != nil || active != 2 {
		t.Fatalf("siguen activos: %d %v", active, err)
	}
}
