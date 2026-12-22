package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/store"
)

// D106: un título anterior de una propuesta se elimina como el de un issue (siempre, sin JIGHUB_PURGA) y no queda en ninguna
// tabla.
func TestEliminarUnTituloDePropuesta(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := m.pool(t).Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// where son las tablas que guardan text en alguna fila.
	where := func(text string) []string {
		t.Helper()
		rows, err := m.pool(t).Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
		if err != nil {
			t.Fatal(err)
		}
		var tables, found []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			tables = append(tables, name)
		}
		rows.Close()
		for _, name := range tables {
			var n int
			if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM "`+name+`" x WHERE strpos(x::text, $1) > 0`, text).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				found = append(found, name)
			}
		}
		return found
	}
	exec(`INSERT INTO webhooks (org_id, name, url, format, events, secret_sealed, secret_hint)
		SELECT org_id, 'prueba', 'https://example.test/h', 'json', ARRAY['proposal.opened','proposal.updated','comment.created'], '\x00', 'abcd' FROM projects WHERE id = $1`, m.proj.ID)

	const secret, other = "zzclave-en-el-titulo", "zzotra-clave"
	const base = "/equipo/jig/propuestas/1"
	w := m.other.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {secret}, "descripcion": {"cuerpo"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	expect(t, w, http.StatusSeeOther)
	expect(t, m.owner.cpost(t, base+"/comentarios", url.Values{"body": {"Gracias"}}), 303)
	if _, err := m.q.InsertComment(ctx, store.InsertCommentParams{ProjectID: m.proj.ID, SubjectKind: "issue", SubjectKey: "99", Role: "comment", AuthorKind: "user", AuthorName: "ana", Body: "ajeno"}); err != nil {
		t.Fatal(err)
	}
	expect(t, m.other.cpost(t, base+"/titulo", url.Values{"titulo": {"limpio"}}), 303)
	exec(`INSERT INTO reputation_marks (user_id, kind, weight, project_id, ref, note) VALUES ($1, 'propuesta-unida', 5, $2, '#1', $3)`, m.beto.ID, m.proj.ID, secret)
	before := strings.Join(where(secret), " ")
	for _, table := range []string{"conv_events", "events", "notifications", "webhook_deliveries", "reputation_marks"} {
		if !strings.Contains(" "+before+" ", " "+table+" ") {
			t.Errorf("la prueba no dejó copia en %s: %s", table, before)
		}
	}

	expect(t, m.other.get(t, base), 200, "Eliminar un título anterior")
	page := expect(t, m.other.get(t, base+"/titulos"), 200, secret, "Volver a la propuesta", "no se puede deshacer")
	cambio := regexp.MustCompile(`name="cambio" value="(\d+)"`).FindStringSubmatch(page)
	campo := regexp.MustCompile(`name="campo" value="(\w+)"`).FindStringSubmatch(page)
	if cambio == nil || campo == nil {
		t.Fatal("falta el formulario")
	}
	form := url.Values{"cambio": {cambio[1]}, "campo": {campo[1]}, "confirmar": {"si"}}

	// Sin permiso: un tercero con sesión, un agente y quien no entró.
	carla, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	third := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	third.sessionFor(t, carla.ID)
	expect(t, third.get(t, base+"/titulos"), 403)
	expect(t, third.cpost(t, base+"/titulos/borrar", form), 303)
	expect(t, m.agent.get(t, base+"/titulos"), 403)
	expect(t, m.agent.cpost(t, base+"/titulos/borrar", form), 403)
	anon := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	expect(t, anon.postForm(t, base+"/titulos/borrar", form), 303)
	// Sin la casilla tampoco.
	expect(t, m.other.cpost(t, base+"/titulos/borrar", url.Values{"cambio": {cambio[1]}, "campo": {campo[1]}}), 303)
	if got := strings.Join(where(secret), " "); got != before {
		t.Fatalf("sin permiso o sin confirmar, cambió algo: %s", got)
	}

	expect(t, m.other.cpost(t, base+"/titulos/borrar", form), 303)
	if left := where(secret); len(left) > 0 {
		t.Fatalf("el título sigue en: %v", left)
	}
	expect(t, m.owner.get(t, base), 200, "un título eliminado", "limpio")
	// El rastro dice quién y cuándo (la búsqueda en todas las tablas de arriba ya vio que no dice qué).
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'conversation.version_purge' AND actor_id = $1 AND resource_kind = 'proposal' AND at > now() - interval '1 minute'`, m.beto.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría: %d %v", n, err)
	}

	// El vigente no se elimina, y lo que otra persona cambió lo elimina quien modera, no quien abrió la propuesta.
	expect(t, m.other.cpost(t, base+"/titulo", url.Values{"titulo": {other}}), 303)
	expect(t, m.owner.cpost(t, base+"/titulo", url.Values{"titulo": {"corregido"}}), 303)
	page = expect(t, m.owner.get(t, base+"/titulos"), 200, other)
	var event string
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM conv_events WHERE kind = 'renamed' AND data->>'from' = $1`, other).Scan(&event); err != nil {
		t.Fatal(err)
	}
	expect(t, m.other.cpost(t, base+"/titulos/borrar", url.Values{"cambio": {event}, "campo": {"to"}, "confirmar": {"si"}}), 303)
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", url.Values{"cambio": {event}, "campo": {"to"}, "confirmar": {"si"}}), 303) // «corregido» es el vigente
	if len(where(other)) == 0 || len(where("corregido")) == 0 {
		t.Fatal("se eliminó lo guardado por la moderación o el título vigente")
	}
	// El título es de beto (D111): ana, que está sola, lo pide, espera siete días y lo repite.
	old := url.Values{"cambio": {event}, "campo": {"from"}, "confirmar": {"si"}}
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", old), 303)
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", old), 303)
	if len(where(other)) == 0 {
		t.Fatal("una sola persona eliminó sin esperar el título de otra")
	}
	expect(t, m.owner.get(t, base+"/titulos"), 200, "Eliminación pedida por ana")
	exec(`UPDATE purge_requests SET requested_at = now() - interval '8 days', alone_since = CASE WHEN alone_since IS NOT NULL THEN now() - interval '8 days' END`)
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", old), 303)
	if left := where(other); len(left) > 0 {
		t.Fatalf("pasado el plazo: el título sigue en %v", left)
	}
}

// D106: sin descripción previa la eliminación la crea en blanco antes de su transacción (conv.TitleHoldOf la bloquea), y con
// ella reportada, quien abrió la propuesta no elimina ningún título. La confirmación nombra el tronco que lleva el título.
func TestEliminarUnTituloDePropuestaSinDescripcion(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	const base = "/equipo/jig/propuestas/1"
	w := m.other.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"zzprimero"}, "descripcion": {""}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	expect(t, w, http.StatusSeeOther)
	expect(t, m.other.cpost(t, base+"/titulo", url.Values{"titulo": {"zzsegundo"}}), 303)
	description := func() string {
		t.Helper()
		var id string
		if err := m.pool(t).QueryRow(ctx, `SELECT coalesce(min(id::text), '') FROM conv_comments WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '1' AND role = 'description'`, m.proj.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if description() != "" {
		t.Fatal("la propuesta ya tenía descripción")
	}
	var event string
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM conv_events WHERE kind = 'renamed' AND data->>'from' = 'zzprimero'`).Scan(&event); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"cambio": {event}, "campo": {"from"}, "confirmar": {"si"}}
	left := func() (n int) {
		t.Helper()
		if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_events WHERE data->>'from' = 'zzprimero' OR data->>'to' = 'zzprimero'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// El tronco se apunta a mano: no depende de lo que haga el jig de mentira.
	if _, err := m.pool(t).Exec(ctx, `DELETE FROM proposal_trunks`); err != nil {
		t.Fatal(err)
	}
	if page := expect(t, m.other.get(t, base+"/titulos"), 200, "zzprimero"); strings.Contains(page, "historial del proyecto") {
		t.Error("sin tronco ni unión, avisa del historial")
	}
	id := description()
	if id == "" {
		t.Fatal("mirar qué se puede eliminar no creó la descripción")
	}
	if _, err := m.pool(t).Exec(ctx, `INSERT INTO proposal_trunks (proposal_id, gen, name, origin_tx) SELECT id, 1, 'propuesta/1', 1 FROM proposals WHERE project_id = $1 AND number = 1`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, m.other.get(t, base+"/titulos"), 200, "El tronco propuesta/1", "historial del proyecto", "cámbiala")

	// Con la descripción reportada, ni quien la abrió.
	ana, err := m.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &ana.ID, TargetKind: "comment", TargetID: id, ProjectID: &m.proj.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
	expect(t, m.other.cpost(t, base+"/titulos/borrar", form), 303)
	if left() == 0 {
		t.Fatal("eliminó un título que guarda la moderación")
	}
	// Con el reporte abierto tampoco quien modera: el texto es de otra persona (D111).
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", form), 303)
	if left() == 0 {
		t.Fatal("con un reporte abierto se eliminó un título ajeno")
	}
	if _, err := m.pool(t).Exec(ctx, `DELETE FROM reports`); err != nil {
		t.Fatal(err)
	}
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", form), 303)
	if _, err := m.pool(t).Exec(ctx, `UPDATE purge_requests SET requested_at = now() - interval '8 days', alone_since = CASE WHEN alone_since IS NOT NULL THEN now() - interval '8 days' END`); err != nil {
		t.Fatal(err)
	}
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", form), 303)
	if n := left(); n != 0 {
		t.Fatalf("sin reporte y pasado el plazo: quedan %d", n)
	}
}

// renameEvent es el cambio de título que dejó ese título en una propuesta.
func renameEvent(t *testing.T, m *modEnv, title string) string {
	t.Helper()
	var id string
	if err := m.pool(t).QueryRow(context.Background(), `SELECT min(id)::text FROM conv_events WHERE kind = 'renamed' AND data->>'to' = $1`, title).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// titled cuenta los cambios de título que todavía lo guardan.
func titled(t *testing.T, m *modEnv, title string) (n int) {
	t.Helper()
	if err := m.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM conv_events WHERE data->>'from' = $1 OR data->>'to' = $1`, title).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func secondOwner(t *testing.T, m *modEnv) *env {
	t.Helper()
	ctx := context.Background()
	carla, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: m.proj.OrgID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	e.sessionFor(t, carla.ID)
	return e
}

func openProposal(t *testing.T, m *modEnv, title, file string) {
	t.Helper()
	w := m.other.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {title}, "descripcion": {"cuerpo"}, "modo": {"archivo"}, "ruta": {file, "", ""}, "contenido": {"# Guía\n", "", ""}})
	expect(t, w, http.StatusSeeOther)
}

// D106: quien modera no elimina un título que él mismo escribió mientras la moderación guarda la propuesta. Con el reporte
// abierto tampoco otra persona (D111); resuelto, hacen falta dos.
func TestModeradoraNoEliminaElTituloQueEscribio(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	const base = "/equipo/jig/propuestas/1"
	openProposal(t, m, "zzde-beto", "docs/guia.md")
	expect(t, m.owner.cpost(t, base+"/titulo", url.Values{"titulo": {"zzde-ana"}}), 303)
	expect(t, m.owner.cpost(t, base+"/titulo", url.Values{"titulo": {"limpio"}}), 303)
	var description string
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM conv_comments WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '1' AND role = 'description'`, m.proj.ID).Scan(&description); err != nil {
		t.Fatal(err)
	}
	if _, err := m.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &m.beto.ID, TargetKind: "comment", TargetID: description, ProjectID: &m.proj.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"cambio": {renameEvent(t, m, "zzde-ana")}, "campo": {"to"}, "confirmar": {"si"}}
	expect(t, m.owner.cpost(t, base+"/titulos/borrar", form), 303)
	if titled(t, m, "zzde-ana") == 0 {
		t.Fatal("quien modera eliminó lo que escribió y la moderación guarda")
	}
	carla, dora := secondOwner(t, m), segundaPersona(t, m)
	expect(t, carla.cpost(t, base+"/titulos/borrar", form), 303)
	if titled(t, m, "zzde-ana") == 0 {
		t.Fatal("con un reporte abierto se eliminó un título ajeno")
	}
	if _, err := m.pool(t).Exec(ctx, `DELETE FROM reports`); err != nil {
		t.Fatal(err)
	}
	expect(t, carla.cpost(t, base+"/titulos/borrar", form), 303)
	expect(t, dora.cpost(t, base+"/titulos/borrar", form), 303)
	if n := titled(t, m, "zzde-ana"); n != 0 {
		t.Fatalf("otras dos personas que moderan: quedan %d", n)
	}
}

// D106: el «cambio» de otra propuesta no elimina nada.
func TestEliminarConUnCambioDeOtraPropuestaNoTocaNada(t *testing.T) {
	m := newModEnv(t)
	openProposal(t, m, "zzuno", "docs/uno.md")
	openProposal(t, m, "zzdos", "docs/dos.md")
	for n, title := range []string{"zzuno-b", "zzdos-b"} {
		expect(t, m.other.cpost(t, "/equipo/jig/propuestas/"+strconv.Itoa(n+1)+"/titulo", url.Values{"titulo": {title}}), 303)
	}
	form := url.Values{"cambio": {renameEvent(t, m, "zzdos-b")}, "campo": {"from"}, "confirmar": {"si"}}
	expect(t, m.owner.cpost(t, "/equipo/jig/propuestas/1/titulos/borrar", form), http.StatusNotFound)
	for _, title := range []string{"zzuno", "zzuno-b", "zzdos", "zzdos-b"} {
		if titled(t, m, title) == 0 {
			t.Errorf("se eliminó %s", title)
		}
	}
}

// D106: al eliminar un título la cuota vuelve a quien pagó cada cambio, no a quien abrió la propuesta; si esa cuenta ya no está,
// a nadie.
func TestEliminarUnTituloDevuelveLaCuotaAQuienLoPago(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	const base = "/equipo/jig/propuestas/1"
	openProposal(t, m, "zzorigen", "docs/guia.md")
	dora := segundaPersona(t, m)
	// beto no tiene rol: lo suyo cuenta como de fuera. ana mantiene el proyecto.
	const theirs, ours, last = "zzpagado-por-beto", "zzpagado-por-ana", "zzde-una-cuenta-borrada"
	rename := func(who *env, title string) {
		t.Helper()
		expect(t, who.cpost(t, base+"/titulo", url.Values{"titulo": {title}}), 303)
	}
	rename(m.other, theirs)
	rename(m.owner, ours)
	rename(m.other, theirs)
	rename(m.other, last)
	rename(m.owner, "limpio")
	used := func() (bytes, outside int64) {
		t.Helper()
		if err := m.pool(t).QueryRow(ctx, `SELECT bytes, outside_bytes FROM project_text WHERE project_id = $1`, m.proj.ID).Scan(&bytes, &outside); err != nil {
			t.Fatal(err)
		}
		return bytes, outside
	}
	purge := func(title string) (bytes, outside int64) {
		t.Helper()
		beforeBytes, beforeOutside := used()
		// La propuesta es de beto: ana pide y dora confirma (D111).
		form := url.Values{"cambio": {renameEvent(t, m, title)}, "campo": {"to"}, "confirmar": {"si"}}
		expect(t, m.owner.cpost(t, base+"/titulos/borrar", form), 303)
		expect(t, dora.cpost(t, base+"/titulos/borrar", form), 303)
		if n := titled(t, m, title); n != 0 {
			t.Fatalf("%s: quedan %d", title, n)
		}
		afterBytes, afterOutside := used()
		return beforeBytes - afterBytes, beforeOutside - afterOutside
	}

	// Se puso dos veces: se devuelve dos veces.
	if bytes, outside := purge(theirs); bytes != int64(2*len(theirs)) || outside != int64(2*len(theirs)) {
		t.Errorf("lo de beto: %d, de fuera %d", bytes, outside)
	}
	if _, outside := purge(ours); outside != 0 {
		t.Errorf("lo que pagó ana salió de la cuota de fuera: %d", outside)
	}
	if _, err := m.pool(t).Exec(ctx, `UPDATE users SET disabled_at = now(), deleted_at = now() WHERE id = $1`, m.beto.ID); err != nil {
		t.Fatal(err)
	}
	if bytes, outside := purge(last); bytes != 0 || outside != 0 {
		t.Errorf("de una cuenta borrada se devolvió %d, de fuera %d", bytes, outside)
	}
}
