package auth_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/totp"
	"jighub/internal/twofactor"
)

// Los grupos del proveedor dan rol y equipo solo al sumarse, nunca dueño y nunca fuera de la organización de la conexión.
func TestGruposSSONoHacenDuenoNiSalenDeSuOrganizacion(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})

	otra, err := a.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO teams (org_id, slug, name) VALUES ($1, 'plataforma', 'Plataforma'), ($2, 'plataforma', 'Plataforma')`, a.org.ID, otra.ID)
	// La base no admite ni el rol de dueño ni un equipo de otra organización.
	if _, err := a.pool.Exec(ctx, `INSERT INTO sso_group_rules (org_id, connection_id, group_value, role) VALUES ($1, $2, 'jefes', 'owner')`, a.org.ID, conn.ID); err == nil {
		t.Fatal("aceptó una regla que hace dueño")
	}
	if _, err := a.pool.Exec(ctx, `INSERT INTO sso_group_rules (org_id, connection_id, group_value, team_id)
		SELECT $1, $2, 'ajeno', id FROM teams WHERE org_id = $3`, a.org.ID, conn.ID, otra.ID); err == nil {
		t.Fatal("aceptó un equipo de otra organización")
	}
	exec(`INSERT INTO sso_group_rules (org_id, connection_id, group_value, role, team_id)
		SELECT $1, $2, 'dev', 'maintainer', id FROM teams WHERE org_id = $1`, a.org.ID, conn.ID)

	cl := claims("sub-ana", "ana@empresa.test")
	cl.Groups = []string{"owner", "admins", "dev"}
	out, err := a.loginSSO(conn, cl)
	if err != nil {
		t.Fatal(err)
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := a.pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM org_members WHERE user_id = $1 AND org_id = $2 AND role = 'maintainer'`, out.User.ID, a.org.ID); n != 1 {
		t.Errorf("rol del grupo: %d", n)
	}
	if n := count(`SELECT count(*) FROM org_members WHERE user_id = $1 AND (org_id <> $2 OR role = 'owner')`, out.User.ID, a.org.ID); n != 0 {
		t.Errorf("salió de su organización o quedó dueña: %d", n)
	}
	if n := count(`SELECT count(*) FROM team_members WHERE user_id = $1 AND org_id = $2`, out.User.ID, a.org.ID); n != 1 {
		t.Errorf("equipo del grupo: %d", n)
	}
	if n := count(`SELECT count(*) FROM team_members WHERE user_id = $1 AND org_id <> $2`, out.User.ID, a.org.ID); n != 0 {
		t.Errorf("entró en un equipo ajeno: %d", n)
	}

	// A quien ya es miembro no se le sube ni se le devuelve al equipo.
	exec(`UPDATE org_members SET role = 'reader' WHERE user_id = $1`, out.User.ID)
	exec(`DELETE FROM team_members WHERE user_id = $1`, out.User.ID)
	if _, err := a.loginSSO(conn, cl); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM org_members WHERE user_id = $1 AND role = 'reader'`, out.User.ID); n != 1 {
		t.Errorf("el SSO cambió el rol de un miembro")
	}
	if n := count(`SELECT count(*) FROM team_members WHERE user_id = $1`, out.User.ID); n != 0 {
		t.Errorf("el SSO devolvió a un miembro al equipo")
	}
}

// Una regla de grupo no salta el segundo paso de la persona: con TOTP queda el reto y no hay sesión, mande el grupo que mande.
func TestGruposSSONoSaltanElSegundoFactor(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	if _, err := a.pool.Exec(ctx, `INSERT INTO sso_group_rules (org_id, connection_id, group_value, role) VALUES ($1, $2, 'mfa', 'maintainer')`, a.org.ID, conn.ID); err != nil {
		t.Fatal(err)
	}
	cl := claims("sub-1", "ana@empresa.test")
	cl.Groups = []string{"mfa"}
	first, err := a.loginSSO(conn, cl)
	if err != nil {
		t.Fatal(err)
	}
	tf := twofactor.New(a.pool, bytes.Repeat([]byte{3}, 32))
	enr, err := tf.Begin(ctx, first.User)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := totp.DecodeSecret(enr.Secret)
	if _, err := tf.Confirm(ctx, first.User, totp.Code(sec, totp.Step(timeNow())), "ip"); err != nil {
		t.Fatal(err)
	}
	out, err := a.loginSSO(conn, cl)
	if err != nil {
		t.Fatal(err)
	}
	if out.Token != "" || out.Pending == uuid.Nil {
		t.Fatalf("con TOTP queda el reto, no una sesión: %+v", out)
	}
}
