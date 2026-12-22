package web_test

import (
	"context"
	"io/fs"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/candado"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
	"jighub/migrations"
)

// Borrar la cuenta revoca todo lo que entra o actúa, deja lo escrito sin datos personales y retira el nombre.
func TestBorrarLaCuenta(t *testing.T) {
	t.Cleanup(web.OpenAccountClosingForTest())
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.sql(t, `UPDATE users SET is_instance_admin = true, email = 'ana@equipo.test' WHERE handle = 'ana'`)

	// La única administradora y única dueña de la organización de la instalación no puede.
	expect(t, e.get(t, "/ajustes/borrar"), 200, "Antes tienes que resolver esto", "último administrador", "organización de esta instalación")
	w := e.cpost(t, "/ajustes/borrar", url.Values{"nombre": {"ana"}})
	expect(t, e.follow(t, w, "/ajustes/borrar"), 200, "último administrador")

	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'beto'`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'equipo'`, beto.ID)
	e.sql(t, `INSERT INTO users (handle, display_name, kind, responsible_user_id) SELECT 'ana-bot', 'Bot', 'agent', id FROM users WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO identities (user_id, provider, subject, login, email) SELECT id, 'github', '7', 'ana', 'ana@equipo.test' FROM users WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at) SELECT id, 'bot', 'jh_agt_xx', '\x03', '{project.read}', now() + interval '1 day' FROM users WHERE handle = 'ana-bot'`)
	e.sql(t, `INSERT INTO api_usage (day, kind, subject_id, user_id, route, requests, errors, limited)
		SELECT current_date, 'token', gen_random_uuid(), id, 'GET /api/v1/user', 3, 0, 0 FROM users WHERE handle IN ('ana', 'ana-bot')`)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
		SELECT p.id, 'issue', '1', 'user', u.id, u.handle, 'esto se queda' FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'ana'`)

	e.sql(t, `INSERT INTO avatars (user_id, hash, content_type, large, small) SELECT id, 'ff', 'image/png', '\x00', '\x00' FROM users WHERE handle IN ('ana', 'ana-bot')`)
	e.sql(t, `UPDATE users SET company = 'Taller', location = 'Lima' WHERE handle = 'ana'`)
	// Un check de CI con un reporte suyo y otro anterior de Beto: el historial solo guarda nombres.
	e.sql(t, `INSERT INTO change_checks (project_id, tx, name, state, reported_by_kind, reported_by_id, reported_by_name)
		SELECT p.id, 1, 'build', 'success', 'user', u.id, u.handle FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'ana'`)
	e.sql(t, `INSERT INTO change_check_history (check_id, state, reported_by_name, reported_at)
		SELECT c.id, 'success', who.name, clock_timestamp() FROM change_checks c, (VALUES ('beto'), ('ana'), ('ana-bot')) AS who (name)`)

	w = e.cpost(t, "/ajustes/borrar", url.Values{"nombre": {"otra"}})
	expect(t, e.follow(t, w, "/ajustes/borrar"), 200, "escribe tu nombre de usuario")
	cookie := e.cookie
	expect(t, e.cpost(t, "/ajustes/borrar", url.Values{"nombre": {"ana"}}), 200, "Cuenta borrada", "cuenta-borrada-")

	for query, want := range map[string]int{
		`SELECT count(*) FROM users WHERE handle IN ('ana', 'ana-bot')`:                                                                            0,
		`SELECT count(*) FROM users WHERE deleted_at IS NOT NULL AND disabled_at IS NOT NULL AND email IS NULL AND handle LIKE 'cuenta-borrada-%'`: 2,
		`SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.deleted_at IS NOT NULL`:                                          0,
		`SELECT count(*) FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE u.deleted_at IS NOT NULL`:                                        0,
		`SELECT count(*) FROM api_usage`:                                                                                0,
		`SELECT count(*) FROM identities`:                                                                               0,
		`SELECT count(*) FROM avatars`:                                                                                  0,
		`SELECT count(*) FROM users WHERE company <> '' OR location <> ''`:                                              0,
		`SELECT count(*) FROM former_security_addresses`:                                                                0,
		`SELECT count(*) FROM org_members m JOIN users u ON u.id = m.user_id WHERE u.deleted_at IS NOT NULL`:            0,
		`SELECT count(*) FROM conv_comments WHERE body = 'esto se queda' AND author_name LIKE 'cuenta-borrada-%'`:       1,
		`SELECT count(*) FROM change_checks WHERE reported_by_name LIKE 'cuenta-borrada-%'`:                             1,
		`SELECT count(*) FROM change_check_history WHERE reported_by_name LIKE 'cuenta-borrada-%'`:                      2,
		`SELECT count(*) FROM change_check_history WHERE reported_by_name IN ('ana', 'ana-bot')`:                        0,
		`SELECT count(*) FROM change_check_history WHERE reported_by_name = 'beto'`:                                     1,
		`SELECT count(*) FROM audit_events WHERE action = 'account.deleted'`:                                            1,
		`SELECT count(*) FROM audit_events WHERE action = 'org.member.removed' AND resource_id LIKE 'cuenta-borrada-%'`: 1,
	} {
		if n := e.cuenta(t, query); n != want {
			t.Errorf("%s = %d, se esperaba %d", query, n, want)
		}
	}
	e.cookie = cookie
	if w := e.get(t, "/ajustes/perfil"); w.Code != 303 {
		t.Errorf("la sesión de la cuenta borrada sigue sirviendo: %d", w.Code)
	}
	// Lo que quedó sin anonimizar de una cuenta borrada antes (la migración): se corrige, y repetirlo no cambia nada.
	e.sql(t, `INSERT INTO change_check_history (check_id, state, reported_by_name, reported_at)
		SELECT c.id, 'failure', n.handle, n.desde + interval '1 microsecond' FROM change_checks c, user_handles n WHERE n.handle = 'ana'`)
	src, err := fs.ReadFile(migrations.FS, "20261231367000_checks_con_tope.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, fix, _ := strings.Cut(string(src), "UPDATE change_check_history")
	fix, _, ok := strings.Cut(fix, ";")
	if !ok {
		t.Fatal("la migración ya no trae la corrección del historial")
	}
	for range 2 {
		e.sql(t, "UPDATE change_check_history"+fix)
		if n := e.cuenta(t, `SELECT count(*) FROM change_check_history k JOIN change_checks c ON c.id = k.check_id
			WHERE k.state = 'failure' AND k.reported_by_name = c.reported_by_name`); n != 1 {
			t.Errorf("historial de una cuenta ya borrada: %d", n)
		}
		if n := e.cuenta(t, `SELECT count(*) FROM change_check_history WHERE reported_by_name = 'beto'`); n != 1 {
			t.Errorf("se reescribió lo de otra cuenta: %d", n)
		}
	}
	// El nombre no se puede volver a tomar, tampoco como agente ni pareciéndose.
	for _, name := range []string{"ana", "ana-bot", "a-na"} {
		if err := accounts.CheckNewHandle(ctx, e.q, name); err == nil {
			t.Errorf("«%s» no debería estar libre", name)
		}
		if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: name, DisplayName: "Otra"}); err == nil {
			t.Errorf("la base aceptó «%s»", name)
		}
	}
}

func TestBorrarLaCuentaPideConfirmar(t *testing.T) {
	t.Cleanup(web.OpenAccountClosingForTest())
	e := newEnv(t)
	e.login(t)
	e.activarTOTP(t)
	e.cookie = e.sesionSinConfirmar(t, "ana")
	expect(t, e.cpost(t, "/ajustes/borrar", url.Values{"nombre": {"ana"}}), 200, pideConfirmar)
	if e.cuenta(t, `SELECT count(*) FROM users WHERE handle = 'ana' AND deleted_at IS NULL`) != 1 {
		t.Error("sin confirmar no se borra nada")
	}
}

// Cada proyecto propio hay que marcarlo; uno en una organización con más personas no deja irse a la única dueña.
func TestBorrarLaCuentaConProyectos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	svc.OpenOrgCreation = true // solo donde las personas crean organizaciones hay espacio personal
	carla, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	dani, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dani", DisplayName: "Dani"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.CreatePersonalSpace(ctx, carla, ""); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'web', 'web', 'carla-web', 'private' FROM organizations WHERE slug = 'carla'`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'reader' FROM organizations WHERE slug = 'carla'`, dani.ID)
	// El plan de una instalación propia no cobra: no impide irse (se comprueba abajo, con un solo impedimento).
	e.sql(t, `INSERT INTO org_subscriptions (org_id, plan_key, status) SELECT id, 'autoalojado', 'activa' FROM organizations WHERE slug = 'carla'
		ON CONFLICT (org_id) DO UPDATE SET plan_key = 'autoalojado', status = 'activa'`)
	c := accounts.Caller{Actor: authz.ActorOf(carla)}
	instance, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	deleted := 0
	in := accounts.ClosingInput{Typed: "carla", Delete: map[uuid.UUID]bool{}, InstanceOrg: instance.ID,
		DeleteProject: func(ctx context.Context, p store.Project) error {
			deleted++
			_, err := e.pl.Exec(ctx, `DELETE FROM projects WHERE id = $1`, p.ID)
			return err
		}}
	plan, err := svc.PlanClosing(ctx, c, instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Projects) != 1 || len(plan.Blockers) != 1 {
		t.Fatalf("plan: %+v", plan)
	}
	if _, err := svc.CloseAccount(ctx, c, in); accounts.KindOf(err) != accounts.KindConflict {
		t.Fatalf("con otra persona en la organización: %v", err)
	}
	e.sql(t, `DELETE FROM org_members WHERE user_id = $1`, dani.ID)
	if _, err := svc.CloseAccount(ctx, c, in); accounts.KindOf(err) != accounts.KindInvalid || deleted != 0 {
		t.Fatalf("sin marcar el proyecto: %v (borrados %d)", err, deleted)
	}
	in.Delete[plan.Projects[0].Project.ID] = true
	done, err := svc.CloseAccount(ctx, c, in)
	if err != nil || done.Projects != 1 || deleted != 1 {
		t.Fatalf("borrado: %+v %v", done, err)
	}
	if e.cuenta(t, `SELECT count(*) FROM organizations WHERE slug = 'carla' AND private AND name = 'carla'`) != 1 {
		t.Error("el espacio personal queda oculto y sin el nombre de la persona")
	}
	if e.cuenta(t, `SELECT count(*) FROM org_members m JOIN organizations o ON o.id = m.org_id WHERE o.slug = 'carla'`) != 0 {
		t.Error("el espacio personal queda sin miembros")
	}
}

// Apagado: ni la pantalla ofrece borrar ni el envío borra.
func TestBorrarLaCuentaApagado(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/ajustes/datos"), 200, "Borrar la cuenta todavía no está disponible", "/ajustes/datos/descargar")
	expect(t, e.get(t, "/ajustes/borrar"), 200, "Borrar la cuenta todavía no está disponible")
	expect(t, e.cpost(t, "/ajustes/borrar", url.Values{"nombre": {"ana"}}), 503, "Borrar la cuenta todavía no está disponible")
	if e.cuenta(t, `SELECT count(*) FROM users WHERE handle = 'ana' AND deleted_at IS NULL`) != 1 {
		t.Error("apagado no se borra nada")
	}
}

// Ataque: registrar un nombre que usa jig («claude») y borrar la cuenta no puede reescribir la actividad de nadie. Solo cambia
// lo enlazado a la cuenta por su identificador; lo que es solo texto se queda como estaba.
func TestBorrarNoReescribeActividadAjena(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "claude", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO events (project_id, kind, title, dedupe_key, actor, org_id) SELECT id, 'land', 'cambio ajeno', 'x1', 'claude', org_id FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO issues (project_id, number, title, author_kind, author_name, state, close_reason, closed_by, closed_at, org_id)
		SELECT id, 901, 'ajeno', 'agent', 'claude', 'closed', 'resolved', 'claude', now(), org_id FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body, resolved_by, org_id)
		SELECT id, 'issue', '901', 'agent', 'claude', 'del agente de otra persona', 'claude', org_id FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body, org_id)
		SELECT id, 'issue', '901', 'user', $1, 'claude', 'de la cuenta', org_id FROM projects WHERE slug = 'jig'`, eva.ID)
	e.sql(t, `INSERT INTO conv_revisions (comment_id, rev, body, action, by_name, by_id, purged_by, purged_by_id)
		SELECT id, 1, 'de la cuenta', 'edit', 'claude', $1, 'claude', $1 FROM conv_comments WHERE body = 'de la cuenta'`, eva.ID)
	e.sql(t, `INSERT INTO conv_revisions (comment_id, rev, body, action, by_name)
		SELECT id, 1, 'ajena', 'edit', 'claude' FROM conv_comments WHERE body = 'del agente de otra persona'`)
	blocker, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "fede", DisplayName: "Fede"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, blocker.ID, eva.ID)
	e.sql(t, `INSERT INTO jig_name_links (org_id, name, user_id) SELECT id, 'claude', $1 FROM organizations WHERE slug = 'equipo'`, eva.ID)
	e.sql(t, `INSERT INTO issue_import_people (project_id, name, user_id, confirmed_at, org_id) SELECT id, 'importado:eva', $1, now(), org_id FROM projects WHERE slug = 'jig'`, eva.ID)
	e.sql(t, `INSERT INTO webhooks (org_id, name, url, secret_sealed, created_by) SELECT id, 'aviso', 'https://eva.test/h', '\x01', $1 FROM organizations WHERE slug = 'equipo'`, eva.ID)
	e.sql(t, `INSERT INTO webhooks (org_id, project_id, name, url, secret_sealed, created_by) SELECT org_id, id, 'de proyecto', 'https://eva.test/p', '\x01', $1 FROM projects WHERE slug = 'jig'`, eva.ID)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'contributor' FROM organizations WHERE slug = 'equipo'`, eva.ID)
	// La dueña que queda es quien recibe el aviso de revisar los webhooks.
	ana, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'equipo'`, ana.ID)

	instance, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CloseAccount(ctx, accounts.Caller{Actor: authz.ActorOf(eva)}, accounts.ClosingInput{Typed: "claude", InstanceOrg: instance.ID}); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM events WHERE dedupe_key = 'x1' AND actor = 'claude'`:                                                           1,
		`SELECT count(*) FROM issues WHERE number = 901 AND author_name = 'claude' AND closed_by = 'claude'`:                                 1,
		`SELECT count(*) FROM conv_comments WHERE body = 'del agente de otra persona' AND author_name = 'claude' AND resolved_by = 'claude'`: 1,
		`SELECT count(*) FROM conv_comments WHERE body = 'de la cuenta' AND author_name LIKE 'cuenta-borrada-%'`:                             1,
		`SELECT count(*) FROM conv_revisions WHERE by_name LIKE 'cuenta-borrada-%' AND purged_by LIKE 'cuenta-borrada-%'`:                    1,
		`SELECT count(*) FROM conv_revisions WHERE body = 'ajena' AND by_name = 'claude'`:                                                    1,
		`SELECT count(*) FROM user_blocks`:                                                                      1, // el bloqueo que le puso otra persona se queda
		`SELECT count(*) FROM jig_name_links`:                                                                   0,
		`SELECT count(*) FROM issue_import_people`:                                                              0,
		`SELECT count(*) FROM webhooks WHERE NOT active AND project_id IS NOT NULL`:                             1,
		`SELECT count(*) FROM webhooks WHERE active AND project_id IS NULL`:                                     1, // es de la organización
		`SELECT count(*) FROM audit_events WHERE action = 'account.org_webhook.review' AND resource_id = 'ana'`: 1,
	} {
		if n := e.cuenta(t, query); n != want {
			t.Errorf("%s = %d, se esperaba %d", query, n, want)
		}
	}
}

// Dos codueñas que se van a la vez no dejan sin dueña una organización con más gente: pasan de una en una.
func TestDosCoduenasSeVanALaVez(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('doble', 'Doble')`)
	var owners []store.User
	for _, h := range []string{"gina", "hugo", "ines"} {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		role := "owner"
		if h == "ines" {
			role = "reader"
		} else {
			owners = append(owners, u)
		}
		e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, $2 FROM organizations WHERE slug = 'doble'`, u.ID, role)
	}
	instance, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, len(owners))
	for _, u := range owners {
		go func() {
			_, err := svc.CloseAccount(ctx, accounts.Caller{Actor: authz.ActorOf(u)}, accounts.ClosingInput{Typed: u.Handle, InstanceOrg: instance.ID})
			errs <- err
		}()
	}
	failed := 0
	for range owners {
		if err := <-errs; err != nil {
			if accounts.KindOf(err) != accounts.KindConflict {
				t.Fatal(err)
			}
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("fallaron %d borrados, se esperaba 1", failed)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM org_members m JOIN organizations o ON o.id = m.org_id WHERE o.slug = 'doble' AND m.role = 'owner'`); n != 1 {
		t.Errorf("la organización tiene %d dueñas, se esperaba 1", n)
	}
}

// Mientras una unión tiene el cerrojo de una propuesta suya, la cuenta no se borra (si no, quedaría «cerrada» sobre un @N).
func TestBorrarLaCuentaDuranteUnaUnion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	kim, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "kim", DisplayName: "Kim"})
	if err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := e.pl.QueryRow(ctx, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, org_id)
		SELECT id, 77, 'de kim', 1, 'user', $1, 'kim', org_id FROM projects WHERE slug = 'jig' RETURNING id`, kim.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	merging, err := candado.Intentar(ctx, e.pl, candado.Propuesta(candado.VersionDePropuesta(id)))
	if err != nil || merging == nil {
		t.Fatalf("cerrojo: %v", err)
	}
	instance, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	c, in := accounts.Caller{Actor: authz.ActorOf(kim)}, accounts.ClosingInput{Typed: "kim", InstanceOrg: instance.ID}
	if _, err := svc.CloseAccount(ctx, c, in); accounts.KindOf(err) != accounts.KindConflict {
		t.Fatalf("con la unión en marcha: %v", err)
	}
	merging.Soltar(ctx)
	if _, err := svc.CloseAccount(ctx, c, in); err != nil {
		t.Fatal(err)
	}
}

// jigConID es memJigd dando el id de cada proyecto y anotando lo que se le pide borrar.
type jigConID struct {
	*memJigd
	ids     map[string]string
	deleted []string
}

func (j *jigConID) ProjectInfo(_ context.Context, project string) (jigd.Info, error) {
	return jigd.Info{ProjectID: j.ids[project]}, nil
}

func (j *jigConID) ProjectDelete(ctx context.Context, project, confirm, agent string) (jigd.Deleted, error) {
	j.deleted = append(j.deleted, project)
	return j.memJigd.ProjectDelete(ctx, project, confirm, agent)
}

// Al borrar la cuenta se borra lo que se vio al confirmar. Con el id de otro proyecto, o si cambió entre ver la página y
// confirmar, no cae nada en jig ni en jighub, tampoco los proyectos cuya confirmación sí valía.
func TestBorrarLaCuentaSoloBorraLoQueSeVio(t *testing.T) {
	t.Cleanup(web.OpenAccountClosingForTest())
	e := newEnv(t)
	e.login(t)
	svc, _ := e.withOnboarding(t)
	jd := &jigConID{memJigd: &memJigd{names: []string{"solo-uno", "solo-dos"}}, ids: map[string]string{"solo-uno": "id-uno", "solo-dos": "id-dos"}}
	svc.JD = jd
	// Beto se queda con la instalación; ana es la única de «solo», así que sus dos proyectos se van con ella.
	beto, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle IN ('ana', 'beto')`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'equipo'`, beto.ID)
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('solo', 'Solo')`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT o.id, u.id, 'owner' FROM organizations o, users u WHERE o.slug = 'solo' AND u.handle = 'ana'`)
	e.sql(t, `INSERT INTO org_subscriptions (org_id, plan_key, status) SELECT id, 'autoalojado', 'activa' FROM organizations WHERE slug = 'solo'
		ON CONFLICT (org_id) DO UPDATE SET plan_key = 'autoalojado', status = 'activa'`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility, jigd_project_id)
		SELECT o.id, p.slug, p.slug, 'solo-' || p.slug, 'private', 'id-' || p.slug FROM organizations o, (VALUES ('uno'), ('dos')) AS p (slug) WHERE o.slug = 'solo'`)
	id := func(slug string) string {
		var v uuid.UUID
		if err := e.pl.QueryRow(context.Background(), `SELECT id FROM projects WHERE slug = $1`, slug).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v.String()
	}
	uno, dos := id("uno"), id("dos")
	expect(t, e.get(t, "/ajustes/borrar"), 200, `name="jig_`+uno+`" value="id-uno"`, `name="jig_`+dos+`" value="id-dos"`)

	form := func(seenDos string) url.Values {
		return url.Values{"nombre": {"ana"}, "proyecto": {uno, dos}, "jig_" + uno: {"id-uno"}, "jig_" + dos: {seenDos}}
	}
	nada := func(caso, seenDos string) {
		t.Helper()
		w := e.cpost(t, "/ajustes/borrar", form(seenDos))
		expect(t, e.follow(t, w, "/ajustes/borrar"), 200, "otro proyecto con el nombre")
		if len(jd.deleted) != 0 {
			t.Fatalf("%s: jig borró %v", caso, jd.deleted)
		}
		if n := e.cuenta(t, `SELECT count(*) FROM projects WHERE slug IN ('uno', 'dos')`); n != 2 {
			t.Fatalf("%s: en jighub quedan %d proyectos", caso, n)
		}
		if e.cuenta(t, `SELECT count(*) FROM users WHERE handle = 'ana' AND deleted_at IS NULL`) != 1 {
			t.Fatalf("%s: la cuenta no debía borrarse", caso)
		}
	}
	nada("el id de otro proyecto", "id-uno")

	// El nombre cambia de manos en jig después de ver la página.
	jd.ids["solo-dos"] = "id-recreado"
	nada("jig tiene otro", "id-dos")

	// Y jighub ya registró el nuevo.
	// El id de jig de una fila no cambia nunca (migración jig_para_siempre): el nuevo entra como fila nueva.
	e.sql(t, `DELETE FROM projects WHERE slug = 'dos'`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility, jigd_project_id)
		SELECT id, 'dos', 'dos', 'solo-dos', 'private', 'id-recreado' FROM organizations WHERE slug = 'solo'`)
	dos = id("dos")
	nada("jighub registró otro", "id-dos")

	// Con lo que se ve ahora, sí.
	expect(t, e.cpost(t, "/ajustes/borrar", form("id-recreado")), 200, "Cuenta borrada")
	if len(jd.deleted) != 2 || e.cuenta(t, `SELECT count(*) FROM projects WHERE slug IN ('uno', 'dos')`) != 0 {
		t.Errorf("con los ids vistos debían borrarse: %v", jd.deleted)
	}
}
