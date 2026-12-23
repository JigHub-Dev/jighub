package onboarding_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/onboarding"
)

// Lo pendiente de importar y de espejo entrante se cancela al arrancar, sin borrar filas: suelta secretos, plaza y trabajos,
// y avisa una sola vez a quien lo pidió.
func TestArrancarCancelaLoPendienteDeImportar(t *testing.T) {
	e := newRLSEnv(t)
	e.limit(t, 2)
	ctx := context.Background()
	p, err := e.create("espejado")
	if err != nil {
		t.Fatal(err)
	}
	user := e.c.Actor.ID
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`WITH i AS (INSERT INTO project_imports (org_id, requested_by, source_url, slug, name, visibility, jigd_project, state, token_sealed)
			VALUES ($1, $2, 'https://git.example.com/x.git', 'a-medias', 'a-medias', 'private', 'acme.a-medias', 'importing', 'x') RETURNING id, org_id)
		INSERT INTO project_import_writes (import_id, org_id, jigd_project) SELECT id, org_id, 'acme.a-medias' FROM i`, e.org.ID, user)
	exec(`INSERT INTO project_mirrors (org_id, project_id, url, branch, token_sealed, created_by)
		VALUES ($1, $2, 'https://git.example.com/y.git', 'main', 'x', $3)`, e.org.ID, p.ID, user)
	exec(`INSERT INTO river_job (kind, args, max_attempts, queue) VALUES ('import_project', '{}', 4, 'importar')`)
	// Una cuenta a medias (su repositorio ya tiene migración: avisa la tanda) y una migración suelta en cola, sin proyecto.
	migracion := `INSERT INTO migrations (org_id, requested_by, provider, source, repo, pieces, target, slug, name, visibility, state, token_sealed)
		VALUES ($1, $2, 'github', 'github.com/a/b', 'a/b', '{issues}', 'new', $3, $3, 'private', $4, 'x')`
	exec(migracion, e.org.ID, user, "suelta", "queued")
	exec(migracion, e.org.ID, user, "de-cuenta", "running")
	exec(`WITH a AS (INSERT INTO account_imports (id, org_id, requested_by, provider, account, state, token_sealed)
			VALUES (gen_random_uuid(), $1, $2, 'github', 'acme', 'running', 'x') RETURNING id)
		INSERT INTO account_import_repos (id, batch_id, position, path, name, selected, state, migration_id)
		SELECT gen_random_uuid(), a.id, 1, 'acme/b', 'de-cuenta', true, 'running', m.id FROM a, migrations m WHERE m.slug = 'de-cuenta'`, e.org.ID, user)

	for range 2 {
		if err := e.svc.RetireImports(ctx, "https://jigd.ejemplo.dev"); err != nil {
			t.Fatal(err)
		}
	}

	count := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := e.admin.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for what, c := range map[string]struct {
		sql  string
		want int
	}{
		"importación cancelada y sin token": {`SELECT count(*) FROM project_imports WHERE state = 'canceled' AND token_sealed IS NULL`, 1},
		"espejo parado y sin token":         {`SELECT count(*) FROM project_mirrors WHERE pause_reason = 'retirado' AND token_sealed IS NULL`, 1},
		"trabajo cancelado":                 {`SELECT count(*) FROM river_job WHERE kind = 'import_project' AND state = 'cancelled'`, 1},
		"avisos":                            {`SELECT count(*) FROM notifications WHERE kind = '` + onboarding.KindImportRetired + `'`, 4},
		"cuenta cancelada y sin token":      {`SELECT count(*) FROM account_imports WHERE state = 'canceled' AND token_sealed IS NULL`, 1},
		"su repositorio cancelado":          {`SELECT count(*) FROM account_import_repos WHERE state = 'canceled'`, 1},
		"migraciones canceladas, sin token": {`SELECT count(*) FROM migrations WHERE state = 'canceled' AND token_sealed IS NULL`, 2},
		"la orden para su proyecto":         {`SELECT count(*) FROM notifications WHERE body LIKE '%git upload . --project ` + p.JigdProject + `'`, 1},
	} {
		if got := count(c.sql); got != c.want {
			t.Errorf("%s: %d, se esperaba %d", what, got, c.want)
		}
	}
	var body string
	if err := e.admin.QueryRow(ctx, `SELECT body FROM notifications WHERE title LIKE 'Importación cancelada:%'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "/nuevo") {
		t.Errorf("sin proyecto, el aviso lleva a /nuevo: %q", body)
	}
	if _, err := e.create("otro"); err != nil {
		t.Fatalf("lo cancelado sigue ocupando plaza: %v", err)
	}
}

// Se borran los secretos de importar y del espejo entrante, también de lo terminado o fallado; los del envío a fuera, no.
func TestArrancarBorraLosSecretosDeEntradaYNoLosDelEnvio(t *testing.T) {
	e := newRLSEnv(t)
	e.limit(t, 10)
	ctx := context.Background()
	project := func(name string) uuid.UUID {
		t.Helper()
		p, err := e.create(name)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	entrada, porSSH, porHTTPS, apagado := project("entrada"), project("por-ssh"), project("por-https"), project("apagado")
	user := e.c.Actor.ID
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for slug, state := range map[string]string{"fallada": "failed", "terminada": "done"} {
		exec(`INSERT INTO project_imports (org_id, requested_by, source_url, slug, name, visibility, jigd_project, state, error, token_sealed, ssh_key_sealed)
			VALUES ($1, $2, 'https://git.example.com/x.git', $3, $3, 'private', 'acme.' || $3, $4, 'motivo', 'x', 'x')`, e.org.ID, user, slug, state)
	}
	exec(`INSERT INTO account_imports (id, org_id, requested_by, provider, account, state, token_sealed)
		VALUES (gen_random_uuid(), $1, $2, 'github', 'acme', 'done', 'x')`, e.org.ID, user)
	exec(`INSERT INTO migrations (org_id, project_id, requested_by, provider, source, repo, pieces, target, slug, name, visibility, state, token_sealed)
		VALUES ($1, $2, $3, 'github', 'github.com/a/b', 'a/b', '{issues}', 'existing', 'entrada', 'entrada', 'private', 'failed', 'x')`, e.org.ID, entrada, user)
	for _, p := range []uuid.UUID{entrada, porSSH} {
		exec(`INSERT INTO project_mirrors (org_id, project_id, url, branch, status, token_sealed, hook_sealed)
			VALUES ($1, $2, 'git@git.example.com:a/y.git', 'main', 'pausado', 'x', 'x')`, e.org.ID, p)
	}
	for _, p := range []uuid.UUID{entrada, porSSH, porHTTPS, apagado} {
		exec(`INSERT INTO project_deploy_keys (project_id, org_id, public_key, key_sealed) VALUES ($1, $2, 'ssh-ed25519 AAAA', 'x')`, p, e.org.ID)
	}
	// Estas dos llaves vienen de importar. La de «apagado» la usó además un envío por ssh que se apagó: solo queda su alta.
	for slug, p := range map[string]uuid.UUID{"por-https": porHTTPS, "apagado": apagado} {
		exec(`INSERT INTO project_imports (org_id, project_id, source_url, slug, name, visibility, jigd_project, state, ssh_public_key)
			VALUES ($1, $2, 'git@git.example.com:a/z.git', $3, $3, 'private', 'acme.' || $3, 'done', 'ssh-ed25519 AAAA')`, e.org.ID, p, slug)
	}
	exec(`INSERT INTO audit_events (org_id, action, resource_kind, resource_id, detail)
		VALUES ($1, 'project.push_mirror.enabled', 'project', 'apagado', '{"con_llave": true}')`, e.org.ID)
	for p, url := range map[uuid.UUID]string{porSSH: "git@git.example.com:a/b.git", porHTTPS: "https://git.example.com/a/b.git"} {
		exec(`INSERT INTO project_push_mirrors (org_id, project_id, url, branch, token_sealed) VALUES ($1, $2, $3, 'main', 'x')`, e.org.ID, p, url)
	}

	for range 2 {
		if err := e.svc.RetireImports(ctx, ""); err != nil {
			t.Fatal(err)
		}
	}

	for what, c := range map[string]struct {
		sql  string
		want int
	}{
		"importaciones sin secretos y con su motivo": {`SELECT count(*) FROM project_imports WHERE token_sealed IS NULL AND ssh_key_sealed IS NULL AND error = 'motivo'`, 2},
		"cuenta sin token":                           {`SELECT count(*) FROM account_imports WHERE token_sealed IS NULL`, 1},
		"migración terminada sin token":              {`SELECT count(*) FROM migrations WHERE token_sealed IS NULL`, 1},
		"espejos entrantes sin secretos":             {`SELECT count(*) FROM project_mirrors WHERE token_sealed IS NULL AND hook_sealed IS NULL`, 2},
		"envíos con su token":                        {`SELECT count(*) FROM project_push_mirrors WHERE token_sealed = 'x'`, 2},
		"llaves vaciadas":                            {`SELECT count(*) FROM project_deploy_keys WHERE octet_length(key_sealed) = 0`, 2},
	} {
		var got int
		if err := e.admin.QueryRow(ctx, c.sql).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: %d, se esperaba %d", what, got, c.want)
		}
	}
	for what, p := range map[string]uuid.UUID{"encendido": porSSH, "apagado": apagado} {
		var kept []byte
		if err := e.admin.QueryRow(ctx, `SELECT key_sealed FROM project_deploy_keys WHERE project_id = $1`, p).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		if string(kept) != "x" {
			t.Errorf("el envío por ssh %s perdió su llave", what)
		}
	}
}

// Un nombre que antes fue de otro no vacía la llave de quien lo tiene ahora, y renombrar no le quita la suya a un envío.
func TestArrancarNoVaciaLlavesPorElNombre(t *testing.T) {
	e := newRLSEnv(t)
	e.limit(t, 10)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	project := func(name string) uuid.UUID {
		t.Helper()
		p, err := e.create(name)
		if err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO project_deploy_keys (project_id, org_id, public_key, key_sealed) VALUES ($1, $2, 'ssh-ed25519 AAAA', 'x')`, p.ID, e.org.ID)
		return p.ID
	}
	heredado, propio, renombrado := project("heredado"), project("propio"), project("renombrado")
	// days: con dos días la línea es anterior a los proyectos y no lleva identificador, como las de antes.
	alta := func(action, slug string, days int) {
		t.Helper()
		exec(`INSERT INTO audit_events (org_id, at, action, resource_kind, resource_id, detail)
			VALUES ($1, now() - make_interval(days => $2), $3, 'project', $4, '{"con_llave": true}')`, e.org.ID, days, action, slug)
	}
	alta("project.mirror.enabled", "heredado", 2) // la de otro que se llamaba así
	alta("project.mirror.enabled", "propio", 0)
	// «renombrado» trajo el código con su llave y después la usó para un envío que se apagó, con el nombre de entonces.
	exec(`INSERT INTO project_imports (org_id, project_id, source_url, slug, name, visibility, jigd_project, state, ssh_public_key)
		VALUES ($1, $2, 'git@git.example.com:a/z.git', 'renombrado', 'renombrado', 'private', 'acme.renombrado', 'done', 'ssh-ed25519 AAAA')`, e.org.ID, renombrado)
	alta("project.push_mirror.enabled", "renombrado", 2)
	exec(`INSERT INTO renamed_names (kind, slug, subject) VALUES ('project', 'renombrado', $1)`, renombrado)
	exec(`UPDATE projects SET slug = 'otro-nombre' WHERE id = $1`, renombrado)

	if err := e.svc.RetireImports(ctx, ""); err != nil {
		t.Fatal(err)
	}

	for what, c := range map[string]struct {
		id   uuid.UUID
		want string
	}{"heredado": {heredado, "x"}, "propio": {propio, ""}, "renombrado": {renombrado, "x"}} {
		var got []byte
		if err := e.admin.QueryRow(ctx, `SELECT key_sealed FROM project_deploy_keys WHERE project_id = $1`, c.id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("llave de «%s»: %q, se esperaba %q", what, got, c.want)
		}
	}
}
