package web_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Borrar la cuenta no deja nada con lo que volver ni con lo que entrar en lo que queda vacío: los enlaces de una organización
// cuyo directorio la conocía, la huella de una baja, las invitaciones por nombre, los pendientes de equipo, una importación
// por ssh a medias y los reintentos de correo.
func TestBorrarLaCuentaNoDejaPuertas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	users := map[string]store.User{}
	for _, h := range []string{"lola", "mara", "nico", "olga"} {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		users[h] = u
	}
	lola := users["lola"]
	e.sql(t, `UPDATE users SET email = 'lola@taller.test' WHERE id = $1`, lola.ID)
	for _, slug := range []string{"taller", "antigua", "ajena", "solo"} {
		e.sql(t, `INSERT INTO organizations (slug, name) VALUES ($1, $1)`, slug)
		if slug != "solo" {
			e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = $2`, users["mara"].ID, slug)
		}
		e.sql(t, `INSERT INTO org_invitations (org_id, role, token_hash, created_by, expires_at)
			SELECT id, 'reader', convert_to($1, 'UTF8'), $2, now() + interval '1 day' FROM organizations WHERE slug = $1`, slug, users["mara"].ID)
	}
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'contributor' FROM organizations WHERE slug = 'taller'`, lola.ID)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'solo'`, lola.ID)
	// El directorio de «taller» la tiene activa; el de «antigua» ya la había dado de baja, con otro nombre de usuario.
	e.sql(t, `INSERT INTO scim_resources (org_id, kind, user_id, user_name, active) SELECT id, 'user', $1, 'lola@taller.test', true FROM organizations WHERE slug = 'taller'`, lola.ID)
	e.sql(t, `INSERT INTO scim_resources (org_id, kind, user_id, user_name, active) SELECT id, 'user', $1, 'L.Perez@corp.test', false FROM organizations WHERE slug = 'antigua'`, lola.ID)
	// En la suya quedan una del directorio sin contestar, otra rechazada y una de quien administra la instalación.
	for h, row := range map[string]struct {
		directory bool
		outcome   string
	}{"nico": {directory: true}, "olga": {directory: true, outcome: "rejected"}, "mara": {}} {
		e.sql(t, `INSERT INTO org_member_invites (org_id, user_id, role, invited_by, from_directory, expires_at, outcome, closed_at)
			SELECT id, $1, 'reader', $2, $3, now() + interval '1 day', NULLIF($4::text, ''), CASE WHEN $4::text <> '' THEN now() END
			FROM organizations WHERE slug = 'solo'`, users[h].ID, users["mara"].ID, row.directory, row.outcome)
	}
	e.sql(t, `INSERT INTO teams (org_id, slug, name) SELECT id, 'obra', 'obra' FROM organizations WHERE slug = 'antigua'`)
	e.sql(t, `INSERT INTO scim_team_pending (org_id, team_id, user_id) SELECT org_id, id, $1 FROM teams WHERE slug = 'obra'`, lola.ID)
	for slug, state := range map[string]string{"por-ssh": "awaiting_key", "por-https": "failed"} {
		e.sql(t, `INSERT INTO project_imports (org_id, requested_by, source_url, slug, name, visibility, jigd_project, state, ssh_key_sealed)
			SELECT id, $1, 'ssh://git@git.test/r', $2, $2, 'private', $2, $3::text, CASE WHEN $3::text = 'awaiting_key' THEN '\x01'::bytea END
			FROM organizations WHERE slug = 'taller'`, lola.ID, slug, state)
	}
	e.sql(t, `INSERT INTO mail_retries (address, attempts, next_try) VALUES ('lola@taller.test', 1, now())`)

	instance, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CloseAccount(ctx, accounts.Caller{Actor: authz.ActorOf(lola)}, accounts.ClosingInput{Typed: "lola", InstanceOrg: instance.ID}); err != nil {
		t.Fatal(err)
	}
	const links = `SELECT count(*) FROM org_invitations i JOIN organizations o ON o.id = i.org_id WHERE i.revoked_at IS NULL AND o.slug = $1`
	for slug, want := range map[string]int{"taller": 0, "antigua": 0, "solo": 0, "ajena": 1} {
		if n := e.cuenta(t, links, slug); n != want {
			t.Errorf("enlaces vivos en %s: %d, se esperaba %d", slug, n, want)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM scim_bajas h JOIN organizations o ON o.id = h.org_id WHERE o.slug = 'antigua' AND h.lifted_at IS NULL`: 2,
		`SELECT count(*) FROM scim_bajas h JOIN organizations o ON o.id = h.org_id WHERE o.slug = 'taller'`:                          0,
		`SELECT count(*) FROM org_member_invites WHERE outcome IS NULL OR outcome = 'rejected'`:                                      0,
		`SELECT count(*) FROM scim_team_pending`:                                                 0,
		`SELECT count(*) FROM project_imports WHERE slug = 'por-ssh' AND ssh_key_sealed IS NULL`: 1,
		`SELECT count(*) FROM project_imports WHERE slug = 'por-https' AND state = 'failed'`:     1,
		`SELECT count(*) FROM mail_retries`:                                                      0,
	} {
		if n := e.cuenta(t, query); n != want {
			t.Errorf("%s = %d, se esperaba %d", query, n, want)
		}
	}
}

// Una cuenta que desactivan mientras se borran sus proyectos ni pierde más proyectos ni queda anonimizada (liberaría su correo).
func TestBorrarLaCuentaDesactivadaAMedias(t *testing.T) {
	for name, projects := range map[string]int{"quedando proyectos": 2, "con el último": 1} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
			omar, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "omar", DisplayName: "Omar"})
			if err != nil {
				t.Fatal(err)
			}
			e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('suya', 'Suya')`)
			e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'suya'`, omar.ID)
			for i := range projects {
				slug := []string{"uno", "dos"}[i]
				e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, $1, $1, $1, 'private' FROM organizations WHERE slug = 'suya'`, slug)
			}
			instance, err := e.q.GetOrgBySlug(ctx, "equipo")
			if err != nil {
				t.Fatal(err)
			}
			c := accounts.Caller{Actor: authz.ActorOf(omar)}
			plan, err := svc.PlanClosing(ctx, c, instance.ID)
			if err != nil {
				t.Fatal(err)
			}
			in := accounts.ClosingInput{Typed: "omar", Delete: map[uuid.UUID]bool{}, InstanceOrg: instance.ID,
				DeleteProject: func(ctx context.Context, p store.Project) error {
					if _, err := e.pl.Exec(ctx, `DELETE FROM projects WHERE id = $1`, p.ID); err != nil {
						return err
					}
					_, err := e.pl.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, omar.ID)
					return err
				}}
			for _, p := range plan.Projects {
				in.Delete[p.Project.ID] = true
			}
			done, err := svc.CloseAccount(ctx, c, in)
			if accounts.KindOf(err) != accounts.KindConflict || done.Projects != 1 {
				t.Fatalf("desactivada a medias: %+v %v", done, err)
			}
			if n := e.cuenta(t, `SELECT count(*) FROM users WHERE handle = 'omar' AND deleted_at IS NULL`); n != 1 {
				t.Error("la cuenta desactivada no se anonimiza")
			}
			if n := e.cuenta(t, `SELECT count(*) FROM projects p JOIN organizations o ON o.id = p.org_id WHERE o.slug = 'suya'`); n != projects-1 {
				t.Errorf("quedan %d proyectos, se esperaban %d", n, projects-1)
			}
		})
	}
}

// El borrado toma las organizaciones donde está, sean o no suyas, antes que su fila: quien tiene una de ellas puede escribir
// algo que apunte a la cuenta sin que los dos se abracen.
func TestBorrarLaCuentaTomaLasOrganizacionesAntesQueSuFila(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	pia, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "pia", DisplayName: "Pia"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'reader' FROM organizations WHERE slug = 'equipo'`, pia.ID)
	instance, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.pl.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback(ctx)
	if _, err := other.Exec(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, instance.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := svc.CloseAccount(ctx, accounts.Caller{Actor: authz.ActorOf(pia)}, accounts.ClosingInput{Typed: "pia", InstanceOrg: instance.ID})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("no esperó a la organización: %v", err)
	case <-time.After(time.Second):
	}
	if _, err := other.Exec(ctx, `SELECT id FROM users WHERE id = $1 FOR KEY SHARE NOWAIT`, pia.ID); err != nil {
		t.Fatalf("tiene la fila de la cuenta antes que la organización: %v", err)
	}
	if err := other.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
