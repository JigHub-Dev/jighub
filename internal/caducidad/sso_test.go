package caducidad_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// El secreto de una conexión SSO activa se avisa 30 días antes y al caducar, solo a las dueñas de su organización.
func TestAvisaDelSecretoSSOSoloASusDuenas(t *testing.T) {
	e := setup(t)
	otra, err := e.q.UpsertOrg(e.ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	dora, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "dora", DisplayName: "dora"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: dora.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	conn, err := e.q.CreateSSOConnection(e.ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: e.org.ID, Name: "Okta", Issuer: "https://idp.equipo.test",
		ClientID: "c", ClientSecretSealed: []byte("x"), AllowedDomains: []string{}, DefaultRole: "reader", AcceptedAmr: []string{}, SessionHours: 168, CreatedBy: &e.carmen.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE sso_connections SET client_secret_expires = $2 WHERE id = $1`, conn.ID, time.Now().Add(40*day)); err != nil {
		t.Fatal(err)
	}
	e.run(15*day, 0) // en borrador no rompe nada
	if _, err := e.pool.Exec(e.ctx, `UPDATE sso_connections SET state = 'active' WHERE id = $1`, conn.ID); err != nil {
		t.Fatal(err)
	}
	e.run(5*day, 0)  // faltan más de 30 días
	e.run(15*day, 1) // entra en el plazo
	e.run(16*day, 0) // una sola vez
	e.run(41*day, 1) // caducó
	got := e.notices()
	if len(got) == 0 {
		t.Fatal("sin avisos")
	}
	for _, n := range got {
		if n.Handle != "carmen" || n.Href != "/orgs/equipo/seguridad/sso" {
			t.Fatalf("aviso fuera de su sitio: %+v", n)
		}
	}
}
