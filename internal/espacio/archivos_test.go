package espacio_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/espacio"
	"jighub/internal/rls"
)

// revision mete en p una propuesta de author con size bytes de contenido, a cargo de charged (nil: una fila de antes de que se
// anotara quién paga).
func (e *env) revision(p uuid.UUID, number int, author uuid.UUID, charged *uuid.UUID, size int) {
	e.t.Helper()
	var proposal, rev uuid.UUID
	ctx := context.Background()
	if err := e.pool.QueryRow(ctx, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, responsible_id)
		VALUES ($1, $2, 'x', 1, 'user', $3, 'x', $3) RETURNING id`, p, number, author).Scan(&proposal); err != nil {
		e.t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name, charged_user) VALUES ($1, 1, 1, 'x', $2) RETURNING id`,
		proposal, charged).Scan(&rev); err != nil {
		e.t.Fatal(err)
	}
	e.exec(`INSERT INTO proposal_changes (revision_id, position, path, op, new_content) VALUES ($1, 0, '', 'add', convert_to(repeat('a', $2::int), 'UTF8'))`, rev, size)
}

// Lo que un extraño propone en un proyecto ajeno se le cobra a él: ni llena el espacio del dueño del proyecto ni se libra del suyo.
func TestPropuestaLaPagaQuienLaSube(t *testing.T) {
	e := newEnv(t, 8)
	ana, bea := e.person("ana"), e.person("bea")
	p := e.project(e.org("ana", "gratis", ana), "a")
	e.org("bea", "gratis", bea)
	e.revision(p.ID, 1, bea.ID, &bea.ID, 6*mb)
	e.revision(p.ID, 2, bea.ID, nil, mb) // fila antigua: la paga el responsable

	if st := e.balance(espacio.Person(ana.ID)); st.Used() != 0 {
		t.Errorf("a la dueña del proyecto se le cobra lo ajeno: %d", st.Used())
	}
	if st := e.balance(espacio.Person(bea.ID)); st.Used() != 7*mb || st.Other.Proposals != 7*mb {
		t.Errorf("quien propone no paga lo suyo: %+v", st.Other)
	}
	_, err := e.svc.Balance(context.Background(), espacio.Person(bea.ID), 2*mb, nil)
	wantFull(t, err)
}

// La nota de cada versión también ocupa: la paga quien la sube.
func TestLaNotaDeUnaVersionCuenta(t *testing.T) {
	e := newEnv(t, 8)
	ana, bea := e.person("ana"), e.person("bea")
	p := e.project(e.org("ana", "gratis", ana), "a")
	e.org("bea", "gratis", bea)
	e.revision(p.ID, 1, bea.ID, &bea.ID, mb)
	e.exec(`UPDATE proposal_revisions SET note = repeat('n', $1::int)`, mb)
	if st := e.balance(espacio.Person(bea.ID)); st.Other.Proposals != 2*mb {
		t.Errorf("la nota no cuenta: %+v", st.Other)
	}
}

// Portadas, logos y clones de espejos cuentan, y se liberan al borrar el proyecto.
func TestPortadasLogosYEspejosCuentan(t *testing.T) {
	e := newEnv(t, 8)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	p := e.project(org, "a")
	e.exec(`INSERT INTO project_covers (project_id, mime, data, version) VALUES ($1, 'image/jpeg', convert_to(repeat('a', $2::int), 'UTF8'), 'v')`, p.ID, mb)
	e.exec(`INSERT INTO oauth_apps (client_id, name, owner_user_id, confidential, redirect_uris, scopes, logo)
		VALUES ('c1', 'app', $1, false, '{https://a.test/r}', '{read}', convert_to(repeat('a', $2::int), 'UTF8'))`, ana.ID, mb)
	e.exec(`INSERT INTO project_mirrors (org_id, project_id, url, branch, interval_secs, clone_bytes) VALUES ($1, $2, 'https://a.test/r.git', 'main', 900, $3)`,
		org.ID, p.ID, int64(2*mb))

	st := e.balance(espacio.Person(ana.ID))
	if st.Other.Covers != mb || st.Other.Logos != mb || st.Other.Mirrors != 2*mb || st.Used() != 4*mb {
		t.Fatalf("no cuentan: %+v (%d)", st.Other, st.Used())
	}
	e.exec(`DELETE FROM projects WHERE id = $1`, p.ID)
	if st := e.balance(espacio.Person(ana.ID)); st.Used() != mb {
		t.Errorf("borrar el proyecto libera su portada y su espejo: queda %d", st.Used())
	}
}

// Borrar la cuenta no deja en el disco lo que subió sin unir: crear, subir y borrar la cuenta no llena el disco.
func TestBorrarLaCuentaBorraSusPropuestas(t *testing.T) {
	e := newEnv(t, 8)
	ana, bea := e.person("ana"), e.person("bea")
	p := e.project(e.org("ana", "gratis", ana), "a")
	e.revision(p.ID, 1, bea.ID, &bea.ID, 6*mb)
	if err := e.q.BajaPropuestas(rls.Maintenance(context.Background(), "prueba"), []uuid.UUID{bea.ID}); err != nil {
		t.Fatal(err)
	}
	var left int
	var state string
	if err := e.pool.QueryRow(context.Background(), "SELECT (SELECT count(*)::int FROM proposal_changes), state FROM proposals").Scan(&left, &state); err != nil {
		t.Fatal(err)
	}
	if left != 0 || state != "closed" {
		t.Errorf("quedan %d archivos, propuesta %s", left, state)
	}
}

// Borrar la cuenta no le carga a nadie lo que ella subió a la propuesta de otra persona: se borra y la propuesta se cierra.
func TestBorrarLaCuentaNoPasaSusArchivosAOtra(t *testing.T) {
	e := newEnv(t, 8)
	ana, bea := e.person("ana"), e.person("bea")
	p := e.project(e.org("ana", "gratis", ana), "a")
	e.revision(p.ID, 1, ana.ID, &bea.ID, 6*mb) // propuesta de ana, versión vigente subida por bea
	e.revision(p.ID, 2, bea.ID, &ana.ID, mb)   // propuesta de bea, versión que paga ana
	if err := e.q.BajaPropuestas(rls.Maintenance(context.Background(), "prueba"), []uuid.UUID{bea.ID}); err != nil {
		t.Fatal(err)
	}
	if st := e.balance(espacio.Person(ana.ID)); st.Other.Proposals != mb {
		t.Errorf("ana solo paga lo que subió ella: %d", st.Other.Proposals)
	}
	var closed, files int
	if err := e.pool.QueryRow(context.Background(), "SELECT (SELECT count(*)::int FROM proposals WHERE state = 'closed'), (SELECT count(*)::int FROM proposal_changes)").Scan(&closed, &files); err != nil {
		t.Fatal(err)
	}
	if closed != 2 || files != 1 {
		t.Errorf("cerradas %d, archivos %d", closed, files)
	}
}
