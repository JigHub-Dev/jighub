package web_test

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// D86: resolver un reporte con «ocultar» oculta de verdad lo reportado en todas las vías, o el reporte sigue abierto.

// anonimo es una sesión sin cuenta sobre el mismo servidor.
func (m *modEnv) anonimo() *env {
	return &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
}

// descripcionDe es la fila de la descripción de un sujeto.
func (m *modEnv) descripcionDe(t *testing.T, kind, key string) string {
	t.Helper()
	var id uuid.UUID
	if err := m.pool(t).QueryRow(context.Background(), `SELECT id FROM conv_comments WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND role = 'description'`, m.proj.ID, kind, key).Scan(&id); err != nil {
		t.Fatalf("descripción de %s %s: %v", kind, key, err)
	}
	return id.String()
}

// reporteAbierto es el único reporte abierto del proyecto.
func (m *modEnv) reporteAbierto(t *testing.T) string {
	t.Helper()
	rows, err := m.q.ListReportsOfProject(context.Background(), store.ListReportsOfProjectParams{ProjectID: &m.proj.ID, OnlyOpen: true, Limit: 10})
	if err != nil || len(rows) != 1 {
		t.Fatalf("reportes abiertos = %d (%v)", len(rows), err)
	}
	return rows[0].ID.String()
}

func (m *modEnv) abiertos(t *testing.T) int {
	t.Helper()
	n, err := m.q.CountOpenReportsOfProject(context.Background(), &m.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	return int(n)
}

// ocultar resuelve el reporte con «ocultar» y devuelve el aviso que ve quien modera.
func (m *modEnv) ocultar(t *testing.T, report string) string {
	t.Helper()
	w := m.owner.cpost(t, "/equipo/jig/moderacion/"+report+"/resolver", url.Values{"resolucion": {"ocultado"}})
	expect(t, w, 303)
	return body(m.owner.getAfter(t, "/equipo/jig/moderacion", w))
}

// ocultarDesdeLaInstalacion resuelve con «ocultar» el reporte que subió a la instalación, con una cuenta que la administra.
func (m *modEnv) ocultarDesdeLaInstalacion(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	var report string
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM reports WHERE state = 'abierto' AND project_id = $1 AND escalated`, m.proj.ID).Scan(&report); err != nil {
		t.Fatalf("el reporte escalado: %v", err)
	}
	u, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "raiz", DisplayName: "Raíz"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.pool(t).Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	admin := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	admin.sessionFor(t, u.ID)
	w := admin.cpost(t, "/moderacion/"+report+"/resolver", url.Values{"resolucion": {"ocultado"}})
	expect(t, w, 303)
	return body(admin.getAfter(t, "/moderacion", w))
}

// carla es la mencionada: sus avisos y su correo no deben llevar el extracto de lo oculto.
func (m *modEnv) carla(t *testing.T) store.User {
	t.Helper()
	ctx := context.Background()
	u, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.pool(t).Exec(ctx, `UPDATE users SET email = 'carla@ejemplo.test' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	return u
}

// extractos son los extractos que salen hoy hacia una persona, en sus avisos y en el correo pendiente.
func (m *modEnv) extractos(t *testing.T, u store.User) string {
	t.Helper()
	ctx := context.Background()
	rows, err := m.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.Excerpt + "\n")
	}
	mail, err := m.q.ListPendingNoticeMail(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range mail {
		if r.UserID == u.ID {
			b.WriteString(r.Excerpt + "\n")
		}
	}
	return b.String()
}

func TestOcultarUnaDescripcionReportadaEnTodasPartes(t *testing.T) {
	m := newModEnv(t)
	carla := m.carla(t)
	anon := m.anonimo()

	// Un issue y una propuesta de beto, una discusión de beto y la descripción de un cambio, que escribe ana.
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Un issue"}, "body": {"secreto-issue @carla"}}), 303)
	m.descripcionDe(t, "issue", "1")
	prop := m.other.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una propuesta"}, "descripcion": {"secreto-propuesta @carla"}, "modo": {"archivo"}, "ruta": {"docs/a.md", "", ""}, "contenido": {"a\n", "", ""}}).Header().Get("Location")
	num := regexp.MustCompile(`/propuestas/(\d+)`).FindStringSubmatch(prop)
	if num == nil {
		t.Fatalf("propuesta: %s", prop)
	}
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"secreto-discusion @carla"}}), 303)
	expect(t, m.owner.cpost(t, "/equipo/jig/cambio/2/descripcion", url.Values{"body": {"secreto-cambio @carla"}}), 303)
	// El agente asignado al issue recibe un encargo con su descripción.
	m.owner.cpost(t, "/equipo/jig/issues/1/asignados", url.Values{"agente": {"robot"}})
	if n := strings.Count(body(m.agent.get(t, "/equipo/jig/issues/1")), "secreto-issue"); n < 2 {
		t.Fatalf("la descripción sale en la ficha y en el encargo, salió %d veces", n)
	}

	cases := []struct {
		name, kind, key, secret, page, api string
		reporter, stays                    string
	}{
		{"issue", "issue", "1", "secreto-issue", "/equipo/jig/issues/1", "/api/v1/projects/equipo/jig/issues/1", "owner", "el título sigue a la vista"},
		{"propuesta", "proposal", num[1], "secreto-propuesta", "/equipo/jig/propuestas/" + num[1], "/api/v1/projects/equipo/jig/proposals/" + num[1], "owner", "el título sigue a la vista"},
		{"discusión", "discussion", "1", "secreto-discusion", "/equipo/jig/discusiones/1", "", "owner", "el título sigue a la vista"},
		{"cambio", "land", "2", "secreto-cambio", "/equipo/jig/cambio/2", "/api/v1/projects/equipo/jig/changes/2", "other", "siguen a la vista"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			id := m.descripcionDe(t, c.kind, c.key)
			expect(t, anon.get(t, c.page), 200, c.secret)
			if c.api != "" {
				expect(t, anon.get(t, c.api), 200, c.secret)
			}
			if !strings.Contains(m.extractos(t, carla), c.secret) {
				t.Fatalf("la mención debía llevar el extracto")
			}
			who := m.owner
			if c.reporter == "other" {
				who = m.other
			}
			expect(t, who.cpost(t, "/equipo/jig/comentarios/"+id+"/reportar", url.Values{"motivo": {"abuso"}}), 303)
			// La descripción del cambio la escribió quien mantiene: ese reporte no va a su cola, lo resuelve quien administra la
			// instalación.
			propio := c.kind == "land"
			var before int
			var aviso string
			if propio {
				if n := m.abiertos(t); n != 0 {
					t.Fatalf("un reporte contra quien mantiene no le llega a ella: %d", n)
				}
				before = hiddenCount(t, m)
				aviso = m.ocultarDesdeLaInstalacion(t)
			} else {
				report := m.reporteAbierto(t)
				before = hiddenCount(t, m)
				aviso = m.ocultar(t, report)
			}
			if hiddenCount(t, m) != before+1 || m.abiertos(t) != 0 {
				t.Fatalf("debía quedar oculta y cerrado el reporte: ocultos=%d abiertos=%d", hiddenCount(t, m)-before, m.abiertos(t))
			}
			if !strings.Contains(aviso, c.stays) || !strings.Contains(aviso, "no se pueden retirar") {
				t.Errorf("quien modera debe saber qué sigue a la vista (%q)", c.stays)
			}

			for name, who := range map[string]*env{"anónimo": anon, "beto": m.other, "agente": m.agent} {
				b := expect(t, who.get(t, c.page), 200, "Descripción oculta por moderación")
				if strings.Contains(b, c.secret) || strings.Contains(b, "Restaurar") {
					t.Errorf("%s no debe ver el texto ni los controles", name)
				}
				if w := who.get(t, "/equipo/jig/comentarios/"+id+"/historial"); w.Code == 200 && strings.Contains(body(w), c.secret) {
					t.Errorf("%s lee el texto en el historial", name)
				}
			}
			if c.api != "" {
				if b := expect(t, anon.get(t, c.api), 200); strings.Contains(b, c.secret) {
					t.Errorf("la API lo sigue dando: %.300s", b)
				}
			}
			if b := m.extractos(t, carla); strings.Contains(b, c.secret) {
				t.Errorf("avisos o correo lo siguen llevando: %q", b)
			}
			for _, q := range []string{"/equipo/jig/issues?q=", "/equipo/jig/propuestas?q=", "/buscar?q="} {
				b := body(anon.get(t, q+c.secret))
				// La página repite lo buscado; lo que no puede salir es el resultado.
				if strings.Contains(b, `href="`+c.page+`"`) {
					t.Errorf("la búsqueda %s encuentra la descripción oculta", q)
				}
			}
			if propio {
				// Lo ocultó otra persona: quien lo escribió lo lee, pero no lo restaura.
				expect(t, m.owner.get(t, c.page), 200, "Descripción oculta por moderación", c.secret)
				expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+id+"/mostrar", url.Values{}), 403)
				if b := body(anon.get(t, c.page)); strings.Contains(b, c.secret) {
					t.Errorf("sigue oculta")
				}
				return
			}
			expect(t, m.owner.get(t, c.page), 200, "Descripción oculta por moderación", "Restaurar", c.secret)

			// Reversible.
			expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+id+"/mostrar", url.Values{}), 303)
			expect(t, anon.get(t, c.page), 200, c.secret)
		})
	}
}

func TestOcultarUnaDiscusionReportada(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	carla := m.carla(t)
	anon := m.anonimo()
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"titulo-malo"}, "texto": {"secreto-apertura @carla"}}), 303)
	loc := m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"secreto-respuesta @carla"}}).Header().Get("Location")
	cid := loc[strings.Index(loc, "#c-")+3:]
	// Convertida en issue antes del reporte: el texto queda copiado allí.
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	expect(t, anon.get(t, "/equipo/jig/issues/1"), 200, "secreto-apertura")

	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"spam"}}), 303)
	report := m.reporteAbierto(t)
	// El issue conserva el título, que no se puede ocultar: el reporte sigue abierto.
	if aviso := m.ocultar(t, report); !strings.Contains(aviso, "un título no se puede ocultar") || m.abiertos(t) != 1 {
		t.Fatalf("con el título copiado el reporte sigue abierto")
	}
	if b := expect(t, anon.get(t, "/equipo/jig/issues/1"), 200, "Descripción oculta por moderación"); strings.Contains(b, "secreto-apertura") {
		t.Error("la copia del issue sigue a la vista")
	}
	if w := anon.get(t, "/equipo/jig/discusiones/1"); w.Code != 404 {
		t.Errorf("la discusión oculta: %d", w.Code)
	}
	for _, p := range []string{"/equipo/jig/discusiones", "/equipo/jig/discusiones.atom", "/buscar?q=secreto-apertura"} {
		b := body(anon.get(t, p))
		if strings.Contains(b, "/discusiones/1\"") || strings.Contains(b, "titulo-malo</") {
			t.Errorf("%s sigue enseñando la discusión", p)
		}
	}
	if b := m.extractos(t, carla); strings.Contains(b, "secreto-") {
		t.Errorf("avisos o correo siguen llevando el texto: %q", b)
	}
	var since pgtype.Timestamptz
	if err := m.pool(t).QueryRow(ctx, `SELECT now()`).Scan(&since); err != nil {
		t.Fatal(err)
	}
	published, err := m.q.CommentTextPublished(ctx, store.CommentTextPublishedParams{ID: uuid.MustParse(cid), Since: since})
	if err != nil || published {
		t.Errorf("una entrega de webhook pendiente seguiría llevando el texto: %v %v", published, err)
	}
	for name, who := range map[string]*env{"beto": m.other, "anónimo": anon} {
		if w := who.get(t, "/equipo/jig/comentarios/"+cid+"/historial"); w.Code != 404 {
			t.Errorf("%s: historial de una respuesta en discusión oculta = %d", name, w.Code)
		}
	}
	w := m.other.post(t, "/equipo/jig/comentarios/"+cid+"/reaccion", nil, map[string]string{"json": `{"emoji":"+1"}`, "Accept": "application/json"})
	if w.Code != 404 || strings.Contains(w.Body.String(), "secreto-") {
		t.Errorf("reaccionar no devuelve el hilo de una discusión oculta: %d %.200s", w.Code, w.Body.String())
	}

	// Cambiado el título del issue, la misma resolución ya puede cerrar.
	expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/titulo", url.Values{"titulo": {"Otro título"}}), 303)
	m.ocultar(t, report)
	if m.abiertos(t) != 0 {
		t.Error("con el título cambiado el reporte se cierra")
	}
}

// Oculta, quien la escribió ya no la elimina de verdad (D28): es lo que la moderación guarda.
func TestUnaDescripcionOcultaNoSeEliminaDeVerdad(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Un issue"}, "body": {"version-uno"}}), 303)
	id := m.descripcionDe(t, "issue", "1")
	for _, text := range []string{"version-dos", "version-tres"} {
		m.other.cpost(t, "/equipo/jig/issues/1/descripcion", url.Values{"body": {text}})
	}
	rows, err := m.q.ListRevisions(ctx, uuid.MustParse(id))
	if err != nil || len(rows) != 2 {
		t.Fatalf("versiones = %d (%v)", len(rows), err)
	}
	purge := func(rev int64) string {
		m.other.cpost(t, "/equipo/jig/comentarios/"+id+"/versiones/"+strconv.FormatInt(rev, 10)+"/borrar", url.Values{"confirmar": {"si"}})
		var text string
		if err := m.pool(t).QueryRow(ctx, `SELECT body FROM conv_revisions WHERE id = $1`, rev).Scan(&text); err != nil {
			t.Fatal(err)
		}
		return text
	}
	// Sin moderación por medio, lo suyo sí lo elimina: la prueba de abajo no pasa por otra razón.
	if got := purge(rows[0].ID); got != "" {
		t.Fatalf("antes de ocultar la elimina: %q", got)
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+id+"/reportar", url.Values{"motivo": {"abuso"}}), 303)
	m.ocultar(t, m.reporteAbierto(t))
	if got := purge(rows[1].ID); got != "version-dos" {
		t.Errorf("oculta, quien la escribió no la elimina: %q", got)
	}
}

// Una descripción oculta no se copia al convertir la discusión, tampoco cuando convierte quien modera.
func TestConvertirNoCopiaUnaDescripcionOculta(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"secreto-oculto"}}), 303)
	id := m.descripcionDe(t, "discussion", "1")
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+id+"/reportar", url.Values{"motivo": {"abuso"}}), 303)
	m.ocultar(t, m.reporteAbierto(t))
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	if b := expect(t, m.anonimo().get(t, "/equipo/jig/issues/1"), 200); strings.Contains(b, "secreto-oculto") {
		t.Error("la conversión copió el texto oculto")
	}
}

func TestLoQueNoSePuedeOcultarDejaElReporteAbierto(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	loc := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"texto"}}).Header().Get("Location")
	if !strings.Contains(loc, "/discusiones/1") {
		t.Fatalf("discusión: %s", loc)
	}
	loc = m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"respuesta"}}).Header().Get("Location")
	cid := loc[strings.Index(loc, "#c-")+3:]
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/reportar", url.Values{"motivo": {"spam"}}), 303)
	report := m.reporteAbierto(t)

	// El texto ya no está: no se puede dar por ocultado.
	if _, err := m.pool(t).Exec(ctx, `DELETE FROM conv_comments WHERE id = $1`, cid); err != nil {
		t.Fatal(err)
	}
	if aviso := m.ocultar(t, report); !strings.Contains(aviso, "no hay nada que ocultar") || m.abiertos(t) != 1 {
		t.Error("sin texto que ocultar el reporte sigue abierto y se dice")
	}
	// Una cuenta y un proyecto no se ocultan desde un reporte.
	for _, kind := range []string{"user", "project"} {
		if _, err := m.pool(t).Exec(ctx, `UPDATE reports SET target_kind = $1 WHERE id = $2`, kind, report); err != nil {
			t.Fatal(err)
		}
		m.ocultar(t, report)
		if m.abiertos(t) != 1 || hiddenCount(t, m) != 0 {
			t.Errorf("%s: el reporte sigue abierto y nada oculto", kind)
		}
	}
}
