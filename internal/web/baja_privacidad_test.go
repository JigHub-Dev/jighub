package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/config"
	"jighub/internal/store"
	"jighub/internal/web"
)

// De punta a punta: una cuenta con proyectos propios y compartidos, agente, token, runner, comentarios en proyectos ajenos y una
// organización con dos dueñas. Se borra por la web y se comprueba, frase por frase, lo que promete la pantalla de borrado y «Al
// borrar tu cuenta» en la política de privacidad. Lo que queda esperando y la descarga de datos están en baja_tablas_test.go. Lo de jig (su historia y su respaldo) y las copias de seguridad no los puede ver esta prueba.
func TestBorrarLaCuentaCumpleLaPrivacidad(t *testing.T) {
	t.Cleanup(web.OpenAccountClosingForTest())
	e := newEnv(t, func(c *config.Config) { c.LegalOwner, c.LegalAddress, c.LegalLaw = "Equipo", "Calle 1", "Colombia" })
	e.login(t)
	e.withOnboarding(t)
	ctx := context.Background()
	token := e.newToken(t, "ci", "project.read", "user.read")
	if code, _ := e.api(t, "/api/v1/user", token); code != 200 {
		t.Fatalf("el token no sirve antes de borrar: %d", code)
	}

	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	const ana = `(SELECT id FROM users WHERE handle = 'ana')`
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle IN ('ana', 'beto')`)
	e.sql(t, `UPDATE users SET email = 'ana@equipo.test', company = 'Taller', location = 'Lima', bio = 'hola' WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'equipo'`, beto.ID)

	// Propios (solo suyos) y compartidos (una organización con dos dueñas, cuyo espacio creó ella).
	for _, slug := range []string{"solo", "cedida"} {
		e.sql(t, `INSERT INTO organizations (slug, name) VALUES ($1, $1)`, slug)
		e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, `+ana+`, 'owner' FROM organizations WHERE slug = $1`, slug)
		e.sql(t, `INSERT INTO org_origins (organization_id, created_by, personal) SELECT id, `+ana+`, false FROM organizations WHERE slug = $1`, slug)
	}
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'cedida'`, beto.ID)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'propio', 'propio', 'solo-propio', 'private' FROM organizations WHERE slug = 'solo'`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'compartido', 'compartido', 'cedida-compartido', 'private' FROM organizations WHERE slug = 'cedida'`)

	// Perfil, correos, formas de entrar, tokens, aplicaciones, preferencias y avisos.
	e.sql(t, `INSERT INTO account_emails (email, user_id) VALUES ('ana@equipo.test', `+ana+`)`)
	e.sql(t, `INSERT INTO identities (user_id, provider, subject, login, email) VALUES (`+ana+`, 'github', '7', 'ana', 'ana@equipo.test')`)
	e.sql(t, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x07', `+ana+`, 'llave', '{}')`)
	e.sql(t, `INSERT INTO user_totp (user_id, secret_sealed) VALUES (`+ana+`, '\x01')`)
	e.sql(t, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (`+ana+`, '\x02')`)
	e.sql(t, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at) VALUES (`+ana+`, 'mío', 'jh_pat_xx', '\x04', '{project.read}', now() + interval '1 day')`)
	e.sql(t, `INSERT INTO oauth_apps (client_id, name, confidential, redirect_uris, scopes, owner_user_id) VALUES ('app-ana', 'mi app', false, '{http://localhost/x}', '{project.read}', `+ana+`)`)
	e.sql(t, `INSERT INTO notification_prefs (user_id) VALUES (`+ana+`)`)
	e.sql(t, `INSERT INTO notifications (user_id, kind, urgency, title) VALUES (`+ana+`, 'x', 'inmediata', 'aviso')`)
	e.sql(t, `INSERT INTO terms_acceptances (user_id, version, via, ip) VALUES (`+ana+`, '1', 'alta', '10.0.0.1')`)

	// Agente con su token, y runner.
	e.sql(t, `INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('ana-bot', 'Bot', 'agent', `+ana+`)`)
	e.sql(t, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at) SELECT id, 'bot', 'jh_agt_xx', '\x03', '{project.read}', now() + interval '1 day' FROM users WHERE handle = 'ana-bot'`)
	e.sql(t, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk) SELECT id, `+ana+`, 'mi-mac', 'jkt-ana', '{}' FROM organizations WHERE slug = 'equipo'`)

	// Lo escrito en un proyecto que no desaparece: un comentario, otro borrado con su historial, un hilo que resolvió y lo que otra
	// persona escribió nombrándola. Y una sanción y un bloqueo vigentes.
	const jig = `FROM projects p WHERE p.slug = 'jig'`
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body, resolved_at, resolved_by)
		SELECT p.id, 'issue', '1', 'user', `+ana+`, 'ana', 'esto se queda', now(), 'ana' `+jig)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body, deleted_at, deleted_by)
		SELECT p.id, 'issue', '1', 'user', `+ana+`, 'ana', '', now(), 'ana' `+jig)
	e.sql(t, `INSERT INTO conv_revisions (comment_id, rev, body, action, by_name) SELECT id, 1, 'lo que borré', 'delete', 'ana' FROM conv_comments WHERE body = ''`)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
		SELECT p.id, 'issue', '1', 'user', $1, 'beto', 'gracias @ana' `+jig, beto.ID)
	e.sql(t, `INSERT INTO sanctions (project_id, user_id, level) SELECT p.id, `+ana+`, 'bloqueo' `+jig)
	e.sql(t, `INSERT INTO project_blocks (project_id, user_id) SELECT p.id, `+ana+` `+jig)

	// Estrellas, listas, respuestas guardadas, una máquina conectada y una propuesta sin unir con un archivo.
	e.sql(t, `INSERT INTO stars (user_id, project_id) SELECT `+ana+`, p.id `+jig)
	e.sql(t, `INSERT INTO project_lists (user_id, slug, name) VALUES (`+ana+`, 'vistos', 'Vistos')`)
	e.sql(t, `INSERT INTO saved_replies (user_id, title, body) VALUES (`+ana+`, 'gracias', 'gracias')`)
	e.sql(t, `INSERT INTO oauth_grants (app_id, user_id, scopes, machine) SELECT id, `+ana+`, '{project.read}', 'portátil' FROM oauth_apps WHERE client_id = 'app-ana'`)
	e.sql(t, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
		SELECT p.id, 42, 'sin unir', 1, 'user', `+ana+`, 'ana' `+jig)
	e.sql(t, `INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name, charged_user) SELECT id, 1, 1, 'ana', `+ana+` FROM proposals WHERE number = 42`)
	e.sql(t, `INSERT INTO proposal_changes (revision_id, position, path, op, new_content) SELECT id, 0, 'a.txt', 'add', convert_to('x', 'UTF8') FROM proposal_revisions WHERE by_name = 'ana'`)

	audits := e.cuenta(t, `SELECT count(*) FROM audit_events`)
	expect(t, e.get(t, "/legal/privacidad"), 200, "Allí mismo puedes borrar tu cuenta", "reacciones y votos", "huella de tu correo")
	expect(t, e.get(t, "/ajustes/datos"), 200, "Ver qué pasaría")
	// La pantalla de borrado, en su orden.
	expect(t, e.get(t, "/ajustes/borrar"), 200,
		"No se puede deshacer", "descarga antes tus datos",
		"Tu perfil, tu nombre y tus correos.",
		"1 passkey", "1 cuenta externa", "1 runner", "Un permiso ya entregado a jig caduca en 5 minutos como mucho.",
		"las sesiones de la terminal, los tokens (tuyos y de tus agentes) y las aplicaciones que autorizaste se revocan siempre",
		"Tus agentes: @ana-bot.",
		"Tus preferencias, avisos, estrellas, listas y respuestas guardadas.",
		"Tus reacciones y tus votos.", "Lo que dejaste esperando se anula",
		"Sales de: cedida, equipo.",
		"Se quedan vacías y ocultas, porque solo tú las administras: solo.",
		"firmado como «cuenta borrada»", "Tus propuestas sin unir se cierran y sus archivos se borran.",
		"La historia de jig, con el nombre con el que firmaste",
		"Tu nombre de usuario donde solo quedó escrito como texto",
		"El registro de auditoría, que no se puede editar, y las copias de seguridad.",
		"Nadie podrá volver a usar el nombre ana.",
		"solo/propio")

	form := url.Values{"nombre": {"ana"}}
	var propio string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM projects WHERE slug = 'propio'`).Scan(&propio); err != nil {
		t.Fatal(err)
	}
	form.Add("proyecto", propio)
	cookie := e.cookie
	expect(t, e.cpost(t, "/ajustes/borrar", form), 200, "Cuenta borrada", "cuenta-borrada-")

	const gone = `(SELECT id FROM users WHERE deleted_at IS NOT NULL)`
	for _, c := range []struct {
		phrase, query string
		want          int
	}{
		{"se borra tu perfil", `SELECT count(*) FROM users WHERE handle IN ('ana', 'ana-bot') OR company <> '' OR location <> '' OR (deleted_at IS NOT NULL AND (bio <> '' OR display_name IN ('Ana', 'Bot')))`, 0},
		{"tus correos", `SELECT (SELECT count(*) FROM account_emails WHERE user_id IN ` + gone + `) + (SELECT count(*) FROM users WHERE deleted_at IS NOT NULL AND email IS NOT NULL)`, 0},
		{"tus formas de entrar", `SELECT (SELECT count(*) FROM identities WHERE user_id IN ` + gone + `) + (SELECT count(*) FROM webauthn_credentials WHERE user_id IN ` + gone + `)
			+ (SELECT count(*) FROM user_totp WHERE user_id IN ` + gone + `) + (SELECT count(*) FROM recovery_codes WHERE user_id IN ` + gone + `)`, 0},
		{"sesiones", `SELECT count(*) FROM sessions WHERE user_id IN ` + gone, 0},
		{"tokens", `SELECT count(*) FROM api_tokens WHERE user_id IN ` + gone, 0},
		{"aplicaciones", `SELECT count(*) FROM oauth_apps WHERE client_id = 'app-ana'`, 0},
		{"preferencias y avisos", `SELECT (SELECT count(*) FROM notification_prefs WHERE user_id IN ` + gone + `) + (SELECT count(*) FROM notifications WHERE user_id IN ` + gone + `)`, 0},
		{"tus agentes se cierran", `SELECT count(*) FROM users WHERE kind = 'agent' AND deleted_at IS NOT NULL AND disabled_at IS NOT NULL`, 1},
		{"tus runners se revocan", `SELECT count(*) FROM runners WHERE revoked_at IS NOT NULL AND name = 'runner revocado'`, 1},
		{"los proyectos solo tuyos se borran", `SELECT count(*) FROM projects WHERE slug = 'propio'`, 0},
		{"o los dejas a otra persona", `SELECT count(*) FROM projects WHERE slug IN ('compartido', 'jig')`, 2},
		{"el espacio cedido lo paga quien queda", `SELECT count(*) FROM org_origins g JOIN organizations o ON o.id = g.organization_id WHERE o.slug = 'cedida' AND g.created_by = '` + beto.ID.String() + `'`, 1},
		{"se queda lo que escribiste, firmado como cuenta borrada", `SELECT count(*) FROM conv_comments WHERE body = 'esto se queda' AND author_name LIKE 'cuenta-borrada-%'`, 1},
		{"también el historial de lo borrado", `SELECT count(*) FROM conv_revisions WHERE body = 'lo que borré'`, 1},
		{"el texto de otras personas que te nombre", `SELECT count(*) FROM conv_comments WHERE body = 'gracias @ana' AND author_name = 'beto'`, 1},
		{"tu nombre donde solo quedó como texto", `SELECT count(*) FROM conv_comments WHERE resolved_by = 'ana'`, 1},
		{"las condiciones que aceptaste, sin la IP", `SELECT count(*) FROM terms_acceptances WHERE user_id IN ` + gone + ` AND ip = ''`, 1},
		{"una huella del correo", `SELECT count(*) FROM closed_account_marks`, 1},
		{"las máquinas y aplicaciones autorizadas se revocan siempre", `SELECT count(*) FROM oauth_grants WHERE user_id IN ` + gone, 0},
		{"estrellas, listas y respuestas guardadas", `SELECT (SELECT count(*) FROM stars WHERE user_id IN ` + gone + `) + (SELECT count(*) FROM project_lists WHERE user_id IN ` + gone + `)
			+ (SELECT count(*) FROM saved_replies WHERE user_id IN ` + gone + `)`, 0},
		{"tus propuestas sin unir se cierran", `SELECT count(*) FROM proposals WHERE number = 42 AND state = 'closed' AND author_name LIKE 'cuenta-borrada-%'`, 1},
		{"y sus archivos se borran", `SELECT count(*) FROM proposal_changes`, 0},
		{"sales de las organizaciones que siguen", `SELECT count(*) FROM org_members WHERE user_id IN ` + gone, 0},
		{"las que solo tú administras quedan vacías y ocultas", `SELECT count(*) FROM organizations o WHERE o.slug = 'solo' AND o.private
			AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = o.id)`, 1},
	} {
		if n := e.cuenta(t, c.query); n != c.want {
			t.Errorf("«%s»: %d, se esperaba %d", c.phrase, n, c.want)
		}
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events`); n <= audits {
		t.Errorf("«la auditoría se queda»: %d entradas, había %d", n, audits)
	}
	if err := accounts.CheckNewHandle(ctx, e.q, "ana"); err == nil {
		t.Error("«tu antiguo nombre de usuario, para que nadie lo vuelva a usar»: está libre")
	}
	if code, _ := e.api(t, "/api/v1/user", token); code != 401 {
		t.Errorf("«la CI y los scripts que usen tus tokens dejarán de funcionar»: %d", code)
	}
	e.cookie = cookie
	if w := e.get(t, "/ajustes/perfil"); w.Code != 303 {
		t.Errorf("la sesión de la cuenta borrada sigue sirviendo: %d", w.Code)
	}

	// Volver a registrarse no quita la sanción ni el bloqueo, y a nadie más le llegan.
	for handle, mail := range map[string]string{"carla": "carla@equipo.test", "nueva": "ana@equipo.test"} {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		e.sql(t, `INSERT INTO account_emails (email, user_id) VALUES ($1, $2)`, mail, u.ID)
		want := 0
		if handle == "nueva" {
			want = 1
		}
		for _, table := range []string{"sanctions", "project_blocks"} {
			if n := e.cuenta(t, `SELECT count(*) FROM `+table+` WHERE user_id = $1`, u.ID); n != want {
				t.Errorf("%s de @%s: %d, se esperaba %d", table, handle, n, want)
			}
		}
	}
}
