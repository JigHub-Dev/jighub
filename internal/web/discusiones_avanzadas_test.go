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

var optionIDRe = regexp.MustCompile(`name="opcion" value="([0-9a-f-]{36})"`)

// discEnv deja un proyecto público con la dueña dentro (e) y a Beto, una persona sin rol, con su propia sesión (beto).
func discEnv(t *testing.T) (e, beto *env, p store.Project) {
	t.Helper()
	ctx := context.Background()
	e = newEnv(t)
	e.login(t)
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	b, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	beto = &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	beto.sessionFor(t, b.ID)
	return e, beto, p
}

func openDisc(t *testing.T, e *env, cat, title, text string, extra url.Values) string {
	t.Helper()
	form := url.Values{"categoria": {cat}, "titulo": {title}, "texto": {text}}
	for k, v := range extra {
		form[k] = v
	}
	w := e.cpost(t, "/equipo/jig/discusiones", form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("abrir %q: %d", title, w.Code)
	}
	return w.Header().Get("Location")
}

func TestDiscusionesVotosYOrden(t *testing.T) {
	e, beto, _ := discEnv(t)
	if loc := openDisc(t, e, "ideas", "Primera idea", "Texto de la primera.", nil); loc != "/equipo/jig/discusiones/1" {
		t.Fatalf("Location = %s", loc)
	}
	openDisc(t, e, "ideas", "Segunda idea", "Texto de la segunda.", nil)

	b := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "A favor", `aria-pressed="false"`, `btn-cuenta">0</span>`)
	if strings.Contains(b, `aria-pressed="true"`) {
		t.Error("nadie votó todavía")
	}
	// Sin sesión se ve la cuenta y un enlace para entrar, no un botón que no funciona.
	expect(t, e.anon(t, "/equipo/jig/discusiones/1"), 200, "Entra para votar a favor", `href="/entrar"`)

	// Un voto por persona: repetir no suma, y el botón queda pulsado con un solo voto.
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/voto", url.Values{"accion": {"votar"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/voto", url.Values{"accion": {"votar"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, `aria-pressed="true"`, `btn-cuenta">1</span>`, "Quitar tu voto a favor")
	expect(t, beto.cpost(t, "/equipo/jig/discusiones/1/voto", url.Values{"accion": {"votar"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, `btn-cuenta">2</span>`)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/2/voto", url.Values{"accion": {"votar"}}), 303)

	// Orden: recientes pone arriba la segunda; más votadas, la primera (2 votos contra 1).
	list := expect(t, e.get(t, "/equipo/jig/discusiones"), 200, "Más votadas", "Recientes", "Primera idea", "Segunda idea")
	if strings.Index(list, "Segunda idea") > strings.Index(list, "Primera idea") {
		t.Error("por defecto van las recientes primero")
	}
	byVotes := expect(t, e.get(t, "/equipo/jig/discusiones?orden=votos"), 200, "Primera idea", "Segunda idea")
	if strings.Index(byVotes, "Primera idea") > strings.Index(byVotes, "Segunda idea") {
		t.Error("con orden=votos va primero la que tiene más votos")
	}
	expect(t, e.get(t, "/equipo/jig/discusiones?orden=cualquiera"), 200, "Primera idea")

	// Quitar el voto.
	expect(t, beto.cpost(t, "/equipo/jig/discusiones/1/voto", url.Values{"accion": {"quitar"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, `btn-cuenta">1</span>`)

	// Votos a una respuesta: el botón lleva el id del comentario, y un comentario ajeno a la discusión se rechaza.
	cm := e.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"Una respuesta."}})
	loc := cm.Header().Get("Location")
	cid := loc[strings.Index(loc, "#c-")+3:]
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, `name="comentario" value="`+cid+`"`)
	expect(t, beto.cpost(t, "/equipo/jig/discusiones/1/voto", url.Values{"comentario": {cid}, "accion": {"votar"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "Una respuesta.")
	votes, _ := e.q.DiscussionVoteCounts(context.Background(), mustDisc(t, e, 1).ID)
	got := map[string]int32{}
	for _, v := range votes {
		got[v.TargetID.String()] = v.Votes
	}
	if got[cid] != 1 {
		t.Errorf("votos a la respuesta = %v", got)
	}
	expect(t, beto.cpost(t, "/equipo/jig/discusiones/2/voto", url.Values{"comentario": {cid}, "accion": {"votar"}}), 303)
	votes, _ = e.q.DiscussionVoteCounts(context.Background(), mustDisc(t, e, 2).ID)
	for _, v := range votes {
		if v.TargetID.String() == cid {
			t.Error("no se vota en una discusión un comentario de otra")
		}
	}

	// Bloqueada: la cuenta se ve, sin botón.
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"bloquear"}}), 303)
	b = expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "voto a favor")
	if strings.Contains(b, `/discusiones/1/voto"`) {
		t.Error("una discusión bloqueada no ofrece votar")
	}
}

func mustDisc(t *testing.T, e *env, n int32) store.Discussion {
	t.Helper()
	org, _ := e.q.GetOrgBySlug(context.Background(), "equipo")
	p, _ := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	d, err := e.q.GetDiscussion(context.Background(), store.GetDiscussionParams{ProjectID: p.ID, Number: n})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDiscusionesEncuestas(t *testing.T) {
	e, beto, _ := discEnv(t)
	expect(t, e.get(t, "/equipo/jig/discusiones/nueva"), 200, "Opciones de encuesta", `value="encuestas"`)

	// Opciones que no valen: no se abre nada.
	for name, opts := range map[string]string{"una sola": "Solo esta", "siete": "a\nb\nc\nd\ne\nf\ng", "repetidas": "Sí\nsí"} {
		w := e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"ideas"}, "titulo": {"Mala " + name}, "texto": {"x"}, "opciones": {opts}})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/discusiones/nueva" {
			t.Errorf("%s: %d %s", name, w.Code, w.Header().Get("Location"))
		}
	}
	if w := e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"encuestas"}, "titulo": {"Sin opciones"}, "texto": {"x"}}); w.Header().Get("Location") != "/equipo/jig/discusiones/nueva" {
		t.Errorf("la categoría Encuestas exige opciones: %s", w.Header().Get("Location"))
	}
	if b := body(e.get(t, "/equipo/jig/discusiones")); strings.Contains(b, "Mala ") || strings.Contains(b, "Sin opciones") {
		t.Error("las encuestas malas no se abren")
	}

	loc := openDisc(t, e, "encuestas", "¿Qué sistema primero?", "Elige uno.", url.Values{"opciones": {"Linux\r\n<b>macOS</b>\r\n\r\nWindows"}})
	if loc != "/equipo/jig/discusiones/1" {
		t.Fatalf("Location = %s", loc)
	}
	page := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "Encuesta", "Linux", "Windows", `type="radio"`, "0 votos", "encuesta abierta", "&lt;b&gt;macOS&lt;/b&gt;")
	if strings.Contains(page, "<b>macOS</b>") {
		t.Error("las opciones se escapan")
	}
	ids := optionIDRe.FindAllStringSubmatch(page, -1)
	if len(ids) != 3 {
		t.Fatalf("opciones con radio = %d", len(ids))
	}
	linux, mac := ids[0][1], ids[1][1]
	expect(t, e.get(t, "/equipo/jig/discusiones?categoria=encuestas"), 200, "Encuesta", "¿Qué sistema primero?")

	// Un voto por persona; cambiarlo mueve el voto.
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"votar"}, "opcion": {linux}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"votar"}, "opcion": {mac}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "1 voto · 100 %", "Cambiar mi voto", "Quitar mi voto", `width="100"`)
	expect(t, beto.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"votar"}, "opcion": {linux}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "2 votos", "50 %", `width="50"`)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"votar"}, "opcion": {"no-es-un-id"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"quitar"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "1 voto · 100 %")

	// Cerrar es de quien mantiene; cerrada no admite votos ni cambios y conserva los resultados.
	if w := beto.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"cerrar"}}); w.Code != http.StatusForbidden {
		t.Errorf("cerrar una encuesta sin ser quien mantiene: %d", w.Code)
	}
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"cerrar"}}), 303)
	expect(t, beto.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"quitar"}}), 303)
	closed := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "encuesta cerrada", "1 voto", "Reabrir la encuesta")
	if strings.Contains(closed, `type="radio"`) {
		t.Error("una encuesta cerrada no ofrece votar")
	}
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"votar"}, "opcion": {linux}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "1 voto · 100 %")
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/encuesta", url.Values{"accion": {"reabrir"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "encuesta abierta", "Cerrar la encuesta")

	// Una discusión sin opciones no es encuesta: no hay ruta que valga.
	openDisc(t, e, "general", "Una charla", "Sin encuesta.", nil)
	if b := body(e.get(t, "/equipo/jig/discusiones/2")); strings.Contains(b, "encuesta-lista") {
		t.Error("sin opciones no hay encuesta")
	}
}

func TestDiscusionesConvertirEnIssue(t *testing.T) {
	e, beto, _ := discEnv(t)
	openDisc(t, e, "ideas", "Falta un modo offline", "Quiero trabajar sin red.\n\nEl `jig land` debería esperar.", nil)
	openDisc(t, e, "ideas", "Otra idea", "Más texto.", nil)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "Convertir en issue")
	if b := body(beto.get(t, "/equipo/jig/discusiones/1")); strings.Contains(b, "Convertir en issue") {
		t.Error("convertir es de quien mantiene el proyecto")
	}
	// Quien no mantiene no convierte.
	beto.cpost(t, "/equipo/jig/discusiones/2/convertir", url.Values{})
	if mustDisc(t, e, 2).ConvertedIssue != nil {
		t.Fatal("beto no puede convertir")
	}

	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	d := mustDisc(t, e, 1)
	if d.ConvertedIssue == nil || d.State != "cerrada" {
		t.Fatalf("la discusión queda cerrada y enlazada: %+v", d)
	}
	n := strconv.Itoa(int(*d.ConvertedIssue))
	expect(t, e.get(t, "/equipo/jig/issues/"+n), 200, "Falta un modo offline", "Quiero trabajar sin red.", "/equipo/jig/discusiones/1")
	page := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "Convertida en issue", "Issue #"+n, "/equipo/jig/issues/"+n, "Cerrada")
	if strings.Contains(page, "Convertir en issue") || strings.Contains(page, `value="reabrir"`) {
		t.Error("una convertida no se convierte otra vez ni se reabre")
	}
	expect(t, e.get(t, "/equipo/jig/discusiones"), 200, "Convertida")

	// Convertir dos veces no abre otro issue.
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	if again := mustDisc(t, e, 1); *again.ConvertedIssue != *d.ConvertedIssue {
		t.Errorf("el issue cambió: %d a %d", *d.ConvertedIssue, *again.ConvertedIssue)
	}
	expect(t, e.get(t, "/equipo/jig/issues/"+strconv.Itoa(int(*d.ConvertedIssue)+1)), 404)
	// Reabrirla a la fuerza tampoco.
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"reabrir"}}), 303)
	if mustDisc(t, e, 1).State != "cerrada" {
		t.Error("una convertida sigue cerrada")
	}
}

func TestDiscusionesCategoriasEditables(t *testing.T) {
	e, beto, _ := discEnv(t)
	expect(t, e.get(t, "/equipo/jig/ajustes/discusiones"), 200, "Categorías", "Encuestas", "De origen", "Categoría nueva")
	if w := beto.get(t, "/equipo/jig/ajustes/discusiones"); w.Code != http.StatusForbidden {
		t.Errorf("las categorías son de quien mantiene: %d", w.Code)
	}
	if w := beto.cpost(t, "/equipo/jig/ajustes/discusiones", url.Values{"nombre": {"Intrusa"}, "tipo": {"general"}}); w.Code != http.StatusForbidden {
		t.Errorf("crear categorías sin mantener: %d", w.Code)
	}

	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones", url.Values{"nombre": {"Diseño"}, "descripcion": {"Pantallas"}, "tipo": {"general"}}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/discusiones"), 200, "Diseño", "diseno")
	expect(t, e.get(t, "/equipo/jig/discusiones/nueva"), 200, `<option value="diseno"`)

	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/diseno", url.Values{"accion": {"renombrar"}, "nombre": {"Diseño y UX"}, "descripcion": {"Pantallas y flujos"}}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/discusiones"), 200, "Diseño y UX")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/diseno", url.Values{"accion": {"subir"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/diseno", url.Values{"accion": {"bajar"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/diseno", url.Values{"accion": {"raro"}}), 404)

	// Archivada: no sale para abrir discusiones nuevas ni se abre en ella, pero lo que tenía se sigue viendo.
	openDisc(t, e, "diseno", "Paleta", "Los colores.", nil)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/diseno", url.Values{"accion": {"archivar"}}), 303)
	if b := body(e.get(t, "/equipo/jig/discusiones/nueva")); strings.Contains(b, `<option value="diseno"`) {
		t.Error("una archivada no admite discusiones nuevas")
	}
	w := e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"diseno"}, "titulo": {"En archivada"}, "texto": {"x"}})
	if w.Header().Get("Location") != "/equipo/jig/discusiones/nueva" {
		t.Errorf("abrir en una archivada: %s", w.Header().Get("Location"))
	}
	expect(t, e.get(t, "/equipo/jig/discusiones?categoria=diseno"), 200, "Paleta")
	expect(t, e.get(t, "/equipo/jig/discusiones"), 200, "Paleta")
	if b := body(e.get(t, "/equipo/jig/discusiones")); strings.Contains(b, `categoria=diseno"`) {
		t.Error("una archivada no sale en la barra de categorías mientras no se mira")
	}

	// Con discusiones no se borra; las de origen tampoco.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/diseno", url.Values{"accion": {"borrar"}}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/discusiones"), 200, "Diseño y UX")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/general", url.Values{"accion": {"borrar"}}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/discusiones"), 200, "General")

	// Una propia y vacía sí se borra.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones", url.Values{"nombre": {"Temporal"}, "tipo": {"pregunta"}}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/discusiones"), 200, "Temporal")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/discusiones/temporal", url.Values{"accion": {"borrar"}}), 303)
	if b := body(e.get(t, "/equipo/jig/ajustes/discusiones")); strings.Contains(b, "Temporal") {
		t.Error("la categoría vacía se borró")
	}
}

func TestDiscusionesFeedAtom(t *testing.T) {
	e, _, p := discEnv(t)
	openDisc(t, e, "ideas", "Una idea pública", "Texto **importante** de la idea.", nil)
	openDisc(t, e, "ideas", "Una oculta", "Esto no se publica.", nil)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/2/estado", url.Values{"accion": {"ocultar"}}), 303)

	// Se lee sin cuenta; solo salen las no ocultas.
	w := e.anon(t, "/equipo/jig/discusiones.atom")
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/atom+xml") {
		t.Fatalf("tipo del feed: %q", ct)
	}
	b := expect(t, w, 200, "<feed", "Discusiones de equipo/jig", "<entry>", "http://localhost:8080/equipo/jig/discusiones/1", "<title>Una idea pública</title>", `term="Ideas"`, `rel="self"`, "&lt;strong&gt;importante&lt;/strong&gt;")
	if strings.Contains(b, "Una oculta") || strings.Contains(b, "no se publica") {
		t.Errorf("una discusión oculta no va en el feed: %s", b)
	}
	if w.Header().Get("Last-Modified") == "" || !strings.Contains(w.Header().Get("Cache-Control"), "public") {
		t.Errorf("cabeceras: %v", w.Header())
	}
	// La lista lo anuncia a los lectores de feeds.
	expect(t, e.anon(t, "/equipo/jig/discusiones"), 200, `type="application/atom+xml"`, "/equipo/jig/discusiones.atom", "Feed Atom")

	// Un proyecto privado, o con las discusiones apagadas, no deja rastro.
	ctx := context.Background()
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET discussions_on=false WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.anon(t, "/equipo/jig/discusiones.atom"), 404)
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET discussions_on=true, visibility='private' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones.atom"), 404)
	if b := body(e.get(t, "/equipo/jig/discusiones")); strings.Contains(b, "discusiones.atom") {
		t.Error("un proyecto privado no anuncia feed")
	}
}
