package web_test

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// D108: retoques de moderación que dejó la revisión de D86.

// lineas cuenta las líneas de auditoría de una acción y falla si alguna lleva texto del que se moderó.
func (m *modEnv) lineas(t *testing.T, action string) int {
	t.Helper()
	ctx := context.Background()
	var n, conTexto int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE detail::text LIKE '%secreto%') FROM audit_events WHERE action = $1`, action).Scan(&n, &conTexto); err != nil {
		t.Fatal(err)
	}
	if conTexto != 0 {
		t.Errorf("%s lleva el texto moderado en la auditoría", action)
	}
	return n
}

func TestBorrarLoPropioEnUnaDiscusionOculta(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	carla := m.carla(t)
	extraña := m.anonimo()
	extraña.sessionFor(t, carla.ID)

	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"secreto-apertura"}}), 303)
	loc := m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"secreto-respuesta"}}).Header().Get("Location")
	cid := loc[strings.Index(loc, "#c-")+3:]
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"ocultar"}}), 303)

	borrado := func() bool {
		var si bool
		if err := m.pool(t).QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM conv_comments WHERE id = $1`, cid).Scan(&si); err != nil {
			t.Fatal(err)
		}
		return si
	}
	// A quien no lo escribió se le responde como si no existiera.
	expect(t, extraña.cpost(t, "/equipo/jig/comentarios/"+cid+"/borrar", url.Values{}), 404)
	expect(t, extraña.cpost(t, "/equipo/jig/comentarios/"+cid+"/versiones/1/borrar", url.Values{"confirmar": {"si"}}), 404)
	if borrado() {
		t.Fatal("otra persona no lo borra")
	}
	// Eliminar de verdad sigue las reglas de siempre (D28: oculto, se guarda), dicho fuera del hilo.
	w := m.other.cpost(t, "/equipo/jig/comentarios/"+cid+"/versiones/1/borrar", url.Values{"confirmar": {"si"}})
	expect(t, w, 303)
	if to := w.Header().Get("Location"); to != "/equipo/jig/discusiones" {
		t.Errorf("no vuelve al historial, que le da 404: %s", to)
	}
	if b := body(m.other.getAfter(t, "/equipo/jig/discusiones", w)); !strings.Contains(b, "no se puede eliminar") || strings.Contains(b, "secreto-") {
		t.Error("debe decir por qué no se elimina, sin enseñar el hilo")
	}
	// Borrar sí puede, y la respuesta no pinta nada del hilo ni lo lleva a él.
	w = m.other.cpost(t, "/equipo/jig/comentarios/"+cid+"/borrar", url.Values{"volver": {"/equipo/jig/discusiones/1"}})
	expect(t, w, 303)
	if to := w.Header().Get("Location"); to != "/equipo/jig/discusiones" || !borrado() {
		t.Fatalf("borrar lo propio: %s, borrado=%v", to, borrado())
	}
	if b := body(w); strings.Contains(b, "secreto-") {
		t.Error("la respuesta lleva texto del hilo")
	}
	expect(t, m.other.get(t, "/equipo/jig/discusiones/1"), 404)
	if n := m.lineas(t, "moderation.comment.delete"); n != 0 {
		t.Errorf("borrar lo propio no es moderar: %d", n)
	}
}

func TestCadaAccionDeModeracionDejaLinea(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"secreto-apertura"}}), 303)
	loc := m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"secreto-respuesta"}}).Header().Get("Location")
	cid := loc[strings.Index(loc, "#c-")+3:]
	for _, c := range []struct{ accion, linea string }{
		{"bloquear", "moderation.thread.lock"}, {"desbloquear", "moderation.thread.unlock"},
		{"ocultar", "moderation.discussion.hide"}, {"mostrar", "moderation.discussion.show"},
		{"cerrar", "moderation.thread.close"}, {"reabrir", "moderation.thread.reopen"},
	} {
		expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {c.accion}}), 303)
		if n := m.lineas(t, c.linea); n != 1 {
			t.Errorf("%s: %d líneas de %s", c.accion, n, c.linea)
		}
	}
	// Quien modera borra lo que escribió otra persona.
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/borrar", url.Values{}), 303)
	if n := m.lineas(t, "moderation.comment.delete"); n != 1 {
		t.Errorf("borrar lo ajeno: %d líneas", n)
	}
	// El candado de un issue y quitar un bloqueo del proyecto.
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Un issue"}, "body": {"texto"}}), 303)
	for _, c := range []struct{ accion, linea string }{{"bloquear", "moderation.thread.lock"}, {"desbloquear", "moderation.thread.unlock"}} {
		before := m.lineas(t, c.linea)
		expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/bloqueo", url.Values{"accion": {c.accion}}), 303)
		if n := m.lineas(t, c.linea); n != before+1 {
			t.Errorf("issue %s: %d líneas nuevas", c.accion, n-before)
		}
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", url.Values{"cuenta": {"beto"}, "nota": {"ruido repetido"}}), 303)
	var uid string
	if err := m.pool(t).QueryRow(ctx, `SELECT user_id::text FROM project_blocks WHERE project_id = $1`, m.proj.ID).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos/"+uid+"/quitar", url.Values{}), 303)
	if n := m.lineas(t, "moderation.unblock"); n != 1 {
		t.Errorf("desbloquear: %d líneas", n)
	}
	// Sin bloqueo que quitar no se anota nada.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos/"+uid+"/quitar", url.Values{}), 303)
	if n := m.lineas(t, "moderation.unblock"); n != 1 {
		t.Errorf("desbloquear sin bloqueo: %d líneas", n)
	}
}

// El reporte sigue abierto porque el título copiado no se oculta, pero lo que sí se ocultó queda anotado; y con el issue
// trasladado el título se busca donde está ahora.
func TestTituloCopiadoYTrasladado(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	org, err := m.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"titulo-malo"}, "texto": {"secreto-apertura"}}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/transferir", url.Values{"proyecto": {"otro"}}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"spam"}}), 303)
	report := m.reporteAbierto(t)

	if aviso := m.ocultar(t, report); !strings.Contains(aviso, "se trasladó") || m.abiertos(t) != 1 {
		t.Fatalf("el título sigue a la vista en el destino: el reporte sigue abierto")
	}
	if a, b := m.lineas(t, "moderation.discussion.hide"), m.lineas(t, "moderation.comment.hide"); a != 1 || b != 1 {
		t.Errorf("lo ocultado queda anotado aunque el reporte siga abierto: discusión=%d descripción=%d", a, b)
	}
	// Repetirlo no anota otra vez lo que ya estaba oculto.
	m.ocultar(t, report)
	if a, b := m.lineas(t, "moderation.discussion.hide"), m.lineas(t, "moderation.comment.hide"); a != 1 || b != 1 {
		t.Errorf("repetido: discusión=%d descripción=%d", a, b)
	}
	expect(t, m.owner.cpost(t, "/equipo/otro/issues/1/titulo", url.Values{"titulo": {"Otro título"}}), 303)
	m.ocultar(t, report)
	if m.abiertos(t) != 0 {
		t.Error("con el título cambiado en el destino el reporte se cierra")
	}
}

// Reabrir comprueba la issue aceptada con el texto guardado, no con lo que ve un visitante.
func TestReabrirConLaDescripcionOculta(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	if _, err := m.pool(t).Exec(ctx, `INSERT INTO issues (project_id, number, title, author_kind, author_name, accepted) VALUES ($1, 101, 'una issue', 'user', 'ana', true)`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/interruptor", url.Values{"accion": {"guardar"}, "quien": {"agentes-con-responsable"}, "exige_issue": {"1"}, "discusiones": {"1"}, "comentarios": {"1"}}), 303)
	loc := m.other.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una propuesta"}, "descripcion": {"Resuelve #101"}, "modo": {"archivo"}, "ruta": {"docs/a.md", "", ""}, "contenido": {"a\n", "", ""}}).Header().Get("Location")
	num := regexp.MustCompile(`/propuestas/(\d+)`).FindStringSubmatch(loc)
	if num == nil {
		t.Fatalf("propuesta: %s", loc)
	}
	base := "/equipo/jig/propuestas/" + num[1]
	m.other.postForm(t, base+"/cerrar", url.Values{})
	id := m.descripcionDe(t, "proposal", num[1])
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+id+"/reportar", url.Values{"motivo": {"abuso"}}), 303)
	m.ocultar(t, m.reporteAbierto(t))
	m.other.postForm(t, base+"/reabrir", url.Values{})
	var state string
	if err := m.pool(t).QueryRow(ctx, `SELECT state FROM proposals WHERE project_id = $1 AND number = $2::int`, m.proj.ID, num[1]).Scan(&state); err != nil || state != "open" {
		t.Errorf("con la descripción oculta, quien la propuso la reabre: %q (%v)", state, err)
	}
}

func TestResolverDesdeLaInstalacionAnotaLaOrganizacion(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"texto"}}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"spam"}}), 303)
	if _, err := m.pool(t).Exec(context.Background(), `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, m.owner.cpost(t, "/moderacion/"+m.reporteAbierto(t)+"/resolver", url.Values{"resolucion": {"sin-accion"}}), 303)
	var n int
	if err := m.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'moderation.resolve' AND org_id = $1`, m.proj.OrgID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("línea con organización: %d (%v)", n, err)
	}
}

func TestNadieDecideUnReporteContraSiEnLaInstalacion(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"texto"}}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"spam"}}), 303)
	admin(t, m.env, "beto")
	expect(t, m.other.cpost(t, "/moderacion/"+m.reporteAbierto(t)+"/resolver", url.Values{"resolucion": {"sin-accion"}}), 404)
	if n := m.abiertos(t); n != 1 {
		t.Fatalf("el reporte sigue abierto: %d", n)
	}
}
