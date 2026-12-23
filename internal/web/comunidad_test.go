package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/store"
)

// Pantallas de la capa de comunidad con un jigd de juguete: lo que ve un anónimo, perfiles, estrellas, discusiones,
// reportes y la regla de que un derivado nunca es más visible que su origen.
func TestComunidadAnonimoYPerfiles(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Un proyecto público que pide aparecer en Explorar.
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public', listed=true, description='Control de versiones para agentes', topics='{agentes,jig}' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	// Sin cuenta, con la instalación ya estrenada: el inicio enseña lo público.
	estrenada(t, e)
	expect(t, e.get(t, "/"), 200, "jighub aloja proyectos de jig", "Control de versiones para agentes", `href="/?tema=agentes"`)
	expect(t, e.get(t, "/buscar?q=jig"), 200, "equipo/jig")
	expect(t, e.get(t, "/equipo"), 200, "Equipo", "jig")
	expect(t, e.get(t, "/equipo/jig/comunidad"), 200, "Archivos de comunidad", "Léame")
	expect(t, e.get(t, "/equipo/jig/discusiones"), 200, "Discusiones")
	if w := e.get(t, "/equipo/jig/moderacion"); w.Code != http.StatusSeeOther && w.Code != http.StatusForbidden {
		t.Errorf("la moderación no es anónima: %d", w.Code)
	}
	if w := e.get(t, "/moderacion"); w.Code != http.StatusSeeOther {
		t.Errorf("la cola de la instalación pide entrar: %d", w.Code)
	}
	// Sin cuenta, la portada no ofrece lo que pide una (visitante_test.go).
	nada(t, "/equipo/jig/ sin cuenta", expect(t, e.get(t, "/equipo/jig/"), 200), ">Destacar<", ">Observar<", `/derivar"`)

	e.login(t) // ana, dueña
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID, Bio: "hace migraciones"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/u/ana"), 200, "Ana", "Sus agentes", "Proyectos", "Destacados")
	// El agente es privado hasta que su responsable lo activa.
	if w := e.get(t, "/u/robot"); w.Code != 200 { // ana es su responsable: lo ve
		t.Fatalf("el responsable ve su agente: %d", w.Code)
	} else if b := body(w); !strings.Contains(b, "Actúa a nombre de") || !strings.Contains(b, "Ana") {
		t.Errorf("el perfil del agente muestra a su responsable: %.300s", b)
	}
	anon := &env{h: e.h, q: e.q}
	if w := anon.get(t, "/u/robot"); w.Code != 404 {
		t.Errorf("un agente sin perfil público no se ve sin cuenta: %d", w.Code)
	}
	expect(t, e.cpost(t, "/u/robot/ajustes", url.Values{"publico": {"on"}, "modelo": {"claude-sonnet-5-5"}}), 303)
	expect(t, anon.get(t, "/u/robot"), 200, "Agente", "Actúa a nombre de", "claude-sonnet-5-5", "declarado")
	if hits := body(anon.get(t, "/buscar?q=robot")); !strings.Contains(hits, "robot") {
		t.Errorf("el agente público se encuentra en la búsqueda: %.300s", hits)
	}
	_ = bot

	// Estrella, observar y seguir.
	expect(t, e.cpost(t, "/equipo/jig/estrella", url.Values{"accion": {"poner"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/observar", url.Values{"nivel": {"todo"}}), 303)
	b := expect(t, e.get(t, "/equipo/jig/"), 200, "Destacado", "Observando todo")
	if !strings.Contains(b, `aria-pressed="true"`) {
		t.Errorf("la estrella queda marcada")
	}
	expect(t, e.cpost(t, "/u/robot/seguir", url.Values{"accion": {"seguir"}}), 303)
	expect(t, e.get(t, "/u/robot?pestana=seguidores"), 200, "Seguidores")
	if n, _ := e.q.CountStars(ctx, p.ID); n != 1 {
		t.Errorf("estrellas = %d", n)
	}
	// Solo los dueños mueven la presentación y los temas se validan.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/presentacion", url.Values{"descripcion": {"Nueva"}, "temas": {"con ñ"}, "listar": {"on"}}), 303)
	if p2, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"}); p2.Description != "Control de versiones para agentes" {
		t.Errorf("un tema inválido no guarda nada: %q", p2.Description)
	}
	expect(t, e.cpost(t, "/equipo/jig/ajustes/presentacion", url.Values{"descripcion": {"Nueva"}, "temas": {"a-b, jig"}, "listar": {"on"}, "discusiones": {"on"}}), 303)
	if p2, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"}); p2.Description != "Nueva" || len(p2.Topics) != 2 || !p2.Listed {
		t.Errorf("presentación guardada: %+v", p2)
	}
	expect(t, e.get(t, "/equipo/jig/ajustes/presentacion"), 200, "Presentación", "Aparecer en el inicio")
	_ = auth.CookieName
}

func TestComunidadDiscusionesModeracionYDerivados(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	// Discusiones: abrir, responder, marcar respuesta, cerrar, bloquear.
	w := e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"preguntas"}, "titulo": {"¿Cómo se prueba?"}, "texto": {"Quiero correr las pruebas de un tronco corto."}})
	if w.Code != 303 || w.Header().Get("Location") != "/equipo/jig/discusiones/1" {
		t.Fatalf("abrir una discusión: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "¿Cómo se prueba?", "Quiero correr las pruebas", "Responder")
	if w := e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"preguntas"}, "titulo": {"Sin texto"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("una discusión sin texto no se abre: %d %s", w.Code, w.Header().Get("Location"))
	}
	cm := e.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"Con `jig test` y luego `jig land`."}})
	if cm.Code != 303 || !strings.Contains(cm.Header().Get("Location"), "#c-") {
		t.Fatalf("responder: %d %s", cm.Code, cm.Header().Get("Location"))
	}
	cid := strings.TrimPrefix(cm.Header().Get("Location")[strings.Index(cm.Header().Get("Location"), "#c-"):], "#c-")
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/respuesta", url.Values{"comentario": {cid}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "Respuesta marcada")
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"bloquear"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "bloqueada")
	if w := e.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"otra más"}}); w.Code != 303 || strings.Contains(w.Header().Get("Location"), "#c-") {
		t.Errorf("una discusión bloqueada no admite respuestas: %s", w.Header().Get("Location"))
	}
	expect(t, e.get(t, "/equipo/jig/discusiones?categoria=preguntas"), 200, "¿Cómo se prueba?", "Respondida")

	// Reportes: una persona no puede reportar lo propio; lo que escribió quien modera va a quien administra la instalación y lo
	// demás llega a la cola del proyecto.
	if w := e.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"spam"}}); w.Code != 303 {
		t.Fatalf("reportar lo propio: %d", w.Code)
	}
	if n, _ := e.q.CountOpenReportsOfProject(ctx, &p.ID); n != 0 {
		t.Errorf("no se puede reportar lo propio: %d reportes", n)
	}
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if _, err := e.q.GetUser(ctx, beto.ID); err != nil {
		t.Fatal(err)
	}
	rep := &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	rep.sessionFor(t, beto.ID)
	expect(t, rep.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"spam"}}), 303)
	if n, _ := e.q.CountOpenReportsOfProject(ctx, &p.ID); n != 0 {
		t.Errorf("un reporte contra quien mantiene no le llega a ella: %d en la cola del proyecto", n)
	}
	if w := rep.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Oferta"}, "texto": {"Compra aquí."}}); w.Header().Get("Location") != "/equipo/jig/discusiones/2" {
		t.Fatalf("la discusión de beto: %d %s", w.Code, w.Header().Get("Location"))
	}
	carla, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	tercera := &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	tercera.sessionFor(t, carla.ID)
	expect(t, tercera.cpost(t, "/equipo/jig/discusiones/2/reportar", url.Values{"motivo": {"spam"}, "detalle": {"publicidad"}}), 303)
	if n, _ := e.q.CountOpenReportsOfProject(ctx, &p.ID); n != 1 {
		t.Fatalf("reportes abiertos = %d", n)
	}
	expect(t, e.get(t, "/equipo/jig/moderacion"), 200, "Moderación de jig", "publicidad", "Spam o ruido")
	// Beto no modera: la cola le está vedada.
	if w := rep.get(t, "/equipo/jig/moderacion"); w.Code != http.StatusForbidden {
		t.Errorf("la cola de moderación es de quien mantiene: %d", w.Code)
	}
	rows, _ := e.q.ListReportsOfProject(ctx, store.ListReportsOfProjectParams{ProjectID: &p.ID, OnlyOpen: true, Limit: 5})
	expect(t, e.cpost(t, "/equipo/jig/moderacion/"+rows[0].ID.String()+"/resolver", url.Values{"resolucion": {"ocultado"}, "nota": {"spam"}}), 303)
	if w := (&env{h: e.h, q: e.q}).get(t, "/equipo/jig/discusiones/2"); w.Code != 404 {
		t.Errorf("la discusión oculta no se ve sin ser moderador: %d", w.Code)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones/2"), 200, "Oculta")

	// Bloqueo de proyecto: beto ya no puede abrir discusiones ni estrellar.
	expect(t, e.cpost(t, "/equipo/jig/moderacion/bloqueos", url.Values{"cuenta": {"beto"}, "motivo": {"reincidente"}}), 303)
	if w := rep.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Hola otra vez"}, "texto": {"x"}}); strings.Contains(w.Header().Get("Location"), "/discusiones/3") {
		t.Errorf("un bloqueado no abre discusiones: %s", w.Header().Get("Location"))
	}
	if n, _ := e.q.CountStars(ctx, p.ID); n != 0 {
		t.Fatal("sin estrellas todavía")
	}
	rep.cpost(t, "/equipo/jig/estrella", url.Values{"accion": {"poner"}})
	if n, _ := e.q.CountStars(ctx, p.ID); n != 0 {
		t.Error("un bloqueado no estrella")
	}

	// Derivados: nace privado, pendiente y con su origen; un derivado no es más visible que su origen.
	expect(t, e.get(t, "/equipo/jig/derivar"), 200, "Derivar jig", "Nombre del proyecto de jig", "No copiar las notas largas")
	if w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"jig"}}); w.Header().Get("Location") != "/equipo/jig/derivar" || len(lastJigd.copies) != 0 {
		t.Errorf("un nombre que jig ya usa no pide la copia: %s %v", w.Header().Get("Location"), lastJigd.copies)
	}
	d := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"jig-ana"}, "titulo": {"jig de Ana"}, "corte": {"2"}})
	if d.Code != 303 || d.Header().Get("Location") != "/equipo/jig-ana/derivados" {
		t.Fatalf("derivar: %d %s", d.Code, d.Header().Get("Location"))
	}
	// jig hizo la copia de verdad (project_copy) con el corte pedido; no hay rodeo ni estado pendiente.
	if len(lastJigd.copies) != 1 || lastJigd.copies[0] != "jig-ana" || lastJigd.lastCopy["project"] != "jig" || lastJigd.lastCopy["until"] != float64(2) || lastJigd.lastCopy["agent"] != "ana" {
		t.Fatalf("project_copy = %v %v", lastJigd.copies, lastJigd.lastCopy)
	}
	b := expect(t, e.get(t, "/equipo/jig-ana/derivados"), 200, "derivado de", "cortado en @2")
	for _, banned := range []string{"jig git export", "Falta copiar"} {
		if strings.Contains(b, banned) {
			t.Errorf("ya no hay rodeo: %q", banned)
		}
	}
	expect(t, e.get(t, "/equipo/jig/derivados"), 200, "Derivados de jig")
	der, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig-ana"})
	if der.Visibility != "private" || der.OriginProjectID == nil || *der.OriginProjectID != p.ID || der.ForkVia == nil || *der.ForkVia != "copia" {
		t.Fatalf("derivado mal registrado: %+v", der)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	// El original pasa a privado: el derivado no puede abrirse más que él.
	e.cpost(t, "/equipo/jig-ana/ajustes/visibilidad", url.Values{"visibilidad": {"public"}})
	if der2, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig-ana"}); der2.Visibility == "public" {
		t.Error("un derivado no puede ser más visible que su origen")
	}
}

// P6: un proyecto copiado fuera de jighub aparece en jighub con su origen.
func TestComunidadOrigenesAdoptados(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	lastJigd.copies = append(lastJigd.copies, "jig-copia")
	lastJigd.origins["jig-copia"] = map[string]any{"project": "jig", "trunk": "principal", "cut_tx": float64(2)}
	e.srv.Resync(ctx)
	cp, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig-copia"})
	if err != nil || cp.OriginProjectID == nil || *cp.OriginProjectID != p.ID || cp.OriginTx == nil || *cp.OriginTx != 2 {
		t.Fatalf("origen adoptado de jig: %+v %v", cp, err)
	}
}
