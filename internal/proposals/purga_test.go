package proposals_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// D106: un título anterior corto solo se quita de su hueco (nunca del «#N», de la marca ni del título vigente), y las entregas
// son del proyecto por su id, aunque se haya renombrado y otro use ahora su nombre.
func TestPurgarCopiasDeUnTituloCorto(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	project := func(slug string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	mine, other := project("nuevo-nombre"), project("app") // «app» era el nombre de mine
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	row := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	// Cada caso: el título antiguo, lo guardado y cómo queda.
	notices := []struct{ old, stored, want string }{
		{"1", "@ana comentó en tu propuesta #1 1", "@ana comentó en tu propuesta #1 (título eliminado)"},
		{"1", "@ana propone: 1", "@ana propone: (título eliminado)"},
		{"1", "@ana proposes: 1", "@ana proposes: (título eliminado)"},
		{"#1", "@ana respondió en #1 #1", "@ana respondió en #1 (título eliminado)"},
		{"1", "@ana comentó en tu propuesta #1 Paso #1 1", "@ana comentó en tu propuesta #1 Paso #1 1"},
		{"1", "@ana propone: Paso #1 1", "@ana propone: Paso #1 1"},
		{"#1", "Sin movimiento hace 3 días: #1 limpio", "Sin movimiento hace 3 días: #1 limpio"},
		{"fue unida", "La propuesta #1 fue unida", "La propuesta #1 fue unida"},
	}
	motives := []struct{ old, stored, want string }{
		{"1", "1 [jh-0a1b] (propuesta #1 de @ana, unida por @beto)", "(título eliminado) [jh-0a1b] (propuesta #1 de @ana, unida por @beto)"},
		{"#1", "#1 [jh-0a1b] (propuesta #1, versión 2)", "(título eliminado) [jh-0a1b] (propuesta #1, versión 2)"},
		{"#1", "limpio [jh-0a1b] (propuesta #1 de @ana, unida por @beto)", "limpio [jh-0a1b] (propuesta #1 de @ana, unida por @beto)"},
		{"de", "de [jh-0a1b] (propuesta #1 de @ana)", "(título eliminado) [jh-0a1b] (propuesta #1 de @ana)"},
		{"1", "Paso 1 [jh-0a1b] (propuesta #1 de @ana)", "Paso 1 [jh-0a1b] (propuesta #1 de @ana)"},
		{"c++ (x)", "c++ (x) [jh-0a1b] (propuesta #1 de @ana)", "(título eliminado) [jh-0a1b] (propuesta #1 de @ana)"},
	}
	for i, c := range notices {
		exec(`DELETE FROM events`)
		exec(`INSERT INTO events (project_id, kind, subject, title, dedupe_key) VALUES ($1, 'propuesta', 'propuesta #1', $2, 'k')`, mine.ID, c.stored)
		if err := proposals.ScrubTitleCopies(ctx, q, mine.ID, 1, c.old); err != nil {
			t.Fatal(err)
		}
		if got := row(`SELECT title FROM events`); got != c.want {
			t.Errorf("aviso %d, quitar «%s» de «%s»: %q", i, c.old, c.stored, got)
		}
	}
	for i, c := range motives {
		exec(`DELETE FROM events`)
		exec(`INSERT INTO events (project_id, kind, title, body, dedupe_key) VALUES ($1, 'land', '@7 ' || $2::text, $2::text, 'k')`, mine.ID, c.stored)
		if err := proposals.ScrubTitleCopies(ctx, q, mine.ID, 1, c.old); err != nil {
			t.Fatal(err)
		}
		if title, body := row(`SELECT title FROM events`), row(`SELECT body FROM events`); title != "@7 "+c.want || body != c.want {
			t.Errorf("motivo %d, quitar «%s» de «%s»: %q | %q", i, c.old, c.stored, title, body)
		}
	}

	// Entregas de un webhook de organización, todas con el nombre viejo en la carga.
	hook := row(`INSERT INTO webhooks (org_id, name, url, format, events, secret_sealed, secret_hint)
		VALUES ($1, 'h', 'https://example.test/h', 'json', ARRAY['proposal.opened'], '\x00', 'abcd') RETURNING id::text`, org.ID)
	delivery := func(project *uuid.UUID) string {
		return row(`INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, project_id)
			VALUES ($1::uuid, gen_random_uuid(), 'proposal.opened', '{"project":{"slug":"app"},"data":{"number":1,"title":"clave"}}', $2) RETURNING id::text`, hook, project)
	}
	moved, theirs, legacy := delivery(&mine.ID), delivery(&other.ID), delivery(nil)
	if err := proposals.ScrubTitleCopies(ctx, q, mine.ID, 1, "clave"); err != nil {
		t.Fatal(err)
	}
	left := func(id string) string {
		return row(`SELECT COALESCE(payload->'data'->>'title', '') FROM webhook_deliveries WHERE id = $1::uuid`, id)
	}
	// La anterior a la columna solo tiene el nombre, y ahora es de otro proyecto: no se toca.
	if left(moved) != "" || left(theirs) != "clave" || left(legacy) != "clave" {
		t.Errorf("entregas: la mía %q, la ajena %q, la anterior %q", left(moved), left(theirs), left(legacy))
	}

	// El lote de reemplazo: cae la fila de la propuesta y la del mismo lote sin propuesta; la de otra propuesta, no.
	batch := uuid.New()
	for _, r := range []struct {
		project  uuid.UUID
		proposal any
	}{{mine.ID, 1}, {other.ID, nil}} {
		exec(`INSERT INTO replace_batch_items (batch_id, project_id, title, state, proposal) VALUES ($1, $2, 'clave', 'proposed', $3)`, batch, r.project, r.proposal)
	}
	exec(`INSERT INTO replace_batch_items (batch_id, project_id, title, state, proposal) VALUES ($1, $2, 'clave', 'proposed', 2)`, uuid.New(), mine.ID)
	if err := proposals.ScrubTitleCopies(ctx, q, mine.ID, 1, "clave"); err != nil {
		t.Fatal(err)
	}
	if got := row(`SELECT string_agg(title, '|' ORDER BY title COLLATE "C") FROM replace_batch_items`); got != "(título eliminado)|(título eliminado)|clave" {
		t.Errorf("lote: %q", got)
	}
}

// El resumen de una versión guarda el motivo entero de cada @N, con el título de la propuesta delante: también se quita, en
// publicadas y borradores, sin tocar el resto del resumen ni los motivos de otra propuesta.
func TestPurgarUnTituloLoQuitaDeLosResumenesDeVersiones(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	const summary = `{"total":3,"tasks":[
		{"task":"a","items":[{"tx":1,"motive":"clave [jh-0a1b] (propuesta #1 de @ana)","agent":"ana"},{"tx":2,"motive":"otra cosa","agent":"ana"}]},
		{"task":"","items":[{"tx":3,"motive":"clave [jh-0a1b] (propuesta #2 de @ana)","agent":"ana"}]}]}`
	for tx, state := range []string{"published", "draft"} {
		if _, err := pool.Exec(ctx, `INSERT INTO releases (project_id, trunk, tag, tx, title, summary, state, created_by)
			VALUES ($1, 'principal', $2, $3, 'v', $4::jsonb, $2, 'ana')`, p.ID, state, tx+3, summary); err != nil {
			t.Fatal(err)
		}
	}
	if err := proposals.ScrubTitleCopies(ctx, q, p.ID, 1, "clave"); err != nil {
		t.Fatal(err)
	}
	const want = "(título eliminado) [jh-0a1b] (propuesta #1 de @ana)|otra cosa|clave [jh-0a1b] (propuesta #2 de @ana)|3"
	for _, state := range []string{"published", "draft"} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT concat_ws('|', summary#>>'{tasks,0,items,0,motive}', summary#>>'{tasks,0,items,1,motive}',
			summary#>>'{tasks,1,items,0,motive}', summary->>'total') FROM releases WHERE state = $1`, state).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: %q", state, got)
		}
	}
}

// D106: al revertir un @N, jig recorta su motivo a 200 bytes en el aviso y a 300 en el de la reversión, y con un título largo no
// queda «(propuesta #n» (ni el título entero). Se quita igual, sin alcanzar a otra propuesta cuyo título empiece igual.
func TestPurgarUnTituloLargoDeSusReversiones(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	row := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	hook := row(`INSERT INTO webhooks (org_id, name, url, format, events, secret_sealed, secret_hint)
		VALUES ($1, 'h', 'https://example.test/h', 'json', ARRAY['revert'], '\x00', 'abcd') RETURNING id::text`, org.ID)

	const mark, tail, gone = "[jh-0a1b2c3d4e5f]", " (propuesta #1 de @ana, unida por @beto)", "(título eliminado)"
	// 200 caracteres y 399 bytes: los dos recortes caen en medio de una «ñ».
	long := "x" + strings.Repeat("ñ", 199)
	// 180 bytes: el recorte a 200 deja el título entero y corta antes de «propuesta».
	mid := strings.Repeat("a", 180)
	// Lo que queda tras quitar el título: en el aviso (cut) y en la reversión del verificador (record).
	cases := []struct{ title, cut, cleanCut, record, cleanRecord string }{
		{
			long,
			"x" + strings.Repeat("ñ", 99) + "…", gone + "…",
			"revertido: TestX (@7: x" + strings.Repeat("ñ", 138) + "…", "revertido: TestX (@7: " + gone + "…",
		},
		{
			mid,
			mid + " " + mark + " (…", gone + " " + mark + " (…",
			"revertido: TestX (@7: " + mid + " " + mark + tail + ")", "revertido: TestX (@7: " + gone + " " + mark + tail + ")",
		},
	}
	for i, c := range cases {
		exec(`DELETE FROM events`)
		exec(`DELETE FROM notifications`)
		exec(`DELETE FROM webhook_deliveries`)
		exec(`DELETE FROM trunk_index`)
		land := func(tx int, kind string, of *int, motive string) {
			exec(`INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at)
				VALUES ($1, $2::bigint, $2::bigint - 1, $3, $4, 'ana', $5, '', '', 1, false, now())`, p.ID, tx, kind, of, motive)
		}
		seven, eight := 7, 8
		// El @8 es de la propuesta #2, con un título que solo se distingue al final: sus recortes son los mismos.
		twin := c.title[:len(c.title)-len("ñ")] + "zz"
		if c.title == mid {
			twin = c.title // el mismo título entero: lo distingue el número, que el recorte se llevó
		}
		theirRecord := strings.Replace(c.record, "(@7: ", "(@8: ", 1)
		land(7, "land", nil, c.title+" "+mark+tail)
		land(8, "land", nil, twin+" "+mark+" (propuesta #2 de @ana, unida por @beto)")
		land(9, "revert", &seven, c.record)
		land(10, "revert", &eight, theirRecord)
		for _, subject := range []string{"@7", "@8"} {
			body := c.cut + "\nTestX falló"
			exec(`INSERT INTO events (project_id, kind, subject, title, body, dedupe_key) VALUES ($1, 'reversion', $2, 'El servidor revirtió', $3, $2)`, p.ID, subject, body)
			exec(`INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, body) VALUES ($1, $2, 'reversion', 'inmediata', $3, 'El servidor revirtió', $4)`, ana.ID, p.ID, subject, body)
			exec(`INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, project_id)
				VALUES ($1::uuid, gen_random_uuid(), 'revert', jsonb_build_object('data', jsonb_build_object('tx', $2::text::int, 'summary', $3::text)), $4)`, hook, subject[1:], body, p.ID)
		}

		if err := proposals.ScrubTitleCopies(ctx, q, p.ID, 1, c.title); err != nil {
			t.Fatal(err)
		}

		for subject, want := range map[string]string{"@7": c.cleanCut + "\nTestX falló", "@8": c.cut + "\nTestX falló"} {
			for table, got := range map[string]string{
				"events":        row(`SELECT body FROM events WHERE subject = $1`, subject),
				"notifications": row(`SELECT body FROM notifications WHERE subject = $1`, subject),
				"entregas":      row(`SELECT payload->'data'->>'summary' FROM webhook_deliveries WHERE payload->'data'->>'tx' = $1`, subject[1:]),
			} {
				if got != want {
					t.Errorf("caso %d, %s de %s: %q", i, table, subject, got)
				}
			}
		}
		if got := row(`SELECT motive FROM trunk_index WHERE tx = 9`); got != c.cleanRecord {
			t.Errorf("caso %d, reversión de @7: %q", i, got)
		}
		if got := row(`SELECT motive FROM trunk_index WHERE tx = 10`); got != theirRecord {
			t.Errorf("caso %d, reversión de @8: %q", i, got)
		}
	}
}
