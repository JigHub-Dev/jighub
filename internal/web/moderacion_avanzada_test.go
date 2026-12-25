package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// modEnv deja a ana (dueña), beto (de fuera) y un agente de ana con rol de dueño en la organización, sobre un proyecto público.
type modEnv struct {
	*env
	beto, bot store.User
	proj      store.Project
	owner     *env // sesión de ana
	other     *env // sesión de beto
	agent     *env // sesión del agente
}

func newModEnv(t *testing.T, opts ...func(*config.Config)) *modEnv {
	t.Helper()
	e := newEnv(t, opts...)
	e.login(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, nil, bus), bus, nil) // los avisos de moderación pasan por el hub
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	// El agente tiene el rol más alto: aun así no modera.
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bot.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	m := &modEnv{env: e, beto: beto, bot: bot, proj: p}
	m.owner = &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl, cookie: e.cookie}
	m.other = &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	m.other.sessionFor(t, beto.ID)
	m.agent = &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	m.agent.sessionFor(t, bot.ID)
	return m
}

func TestLimitesDeInteraccionEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	discuss := func(who *env, title string) string {
		w := who.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"cuerpo de la discusión"}})
		return w.Header().Get("Location")
	}
	if loc := discuss(m.other, "Una pregunta de beto"); !strings.Contains(loc, "/discusiones/1") {
		t.Fatalf("sin límite beto abre discusiones: %s", loc)
	}
	// La pestaña muestra el formulario para quien modera, y se le veda a beto y al agente.
	expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Límite de interacción", "Poner un límite", "Solo miembros", "24 horas", "6 meses")
	if w := m.other.get(t, "/equipo/jig/moderacion"); w.Code != http.StatusForbidden {
		t.Errorf("beto no modera: %d", w.Code)
	}
	if w := m.agent.get(t, "/equipo/jig/moderacion"); w.Code != http.StatusForbidden {
		t.Errorf("un agente no modera, tenga el rol que tenga: %d", w.Code)
	}
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		w := who.cpost(t, "/equipo/jig/moderacion/limite", url.Values{"tipo": {"miembros"}, "plazo": {"24h"}})
		if w.Code != http.StatusForbidden {
			t.Errorf("%s no pone límites: %d", name, w.Code)
		}
	}
	if _, err := m.q.ActiveInteractionLimit(context.Background(), m.proj.ID); err == nil {
		t.Fatal("nadie debería haber puesto un límite todavía")
	}

	// Ana pone «solo miembros» 24 horas.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/limite", url.Values{"tipo": {"miembros"}, "plazo": {"24h"}, "motivo": {"oleada de spam"}}), 303)
	b := expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Vigente", "Solo miembros", "oleada de spam", "Quitar el límite")
	if strings.Contains(b, "Poner un límite") && !strings.Contains(b, "Cambiar el límite") {
		t.Error("con un límite vigente se ofrece cambiarlo")
	}
	// Beto: no puede abrir discusiones ni comentar, y el aviso dice hasta cuándo.
	if loc := discuss(m.other, "Otra de beto"); strings.Contains(loc, "/discusiones/2") {
		t.Fatalf("beto no abre discusiones con el límite: %s", loc)
	}
	w := m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"un comentario"}})
	if strings.Contains(w.Header().Get("Location"), "#c-") {
		t.Fatalf("beto no comenta con el límite: %s", w.Header().Get("Location"))
	}
	var flash string
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_aviso" || strings.Contains(c.Name, "flash") {
			flash = c.Value
		}
	}
	if flash == "" {
		t.Error("beto recibe un aviso con el motivo")
	}
	// La vista previa no publica nada: el límite no la frena.
	expect(t, m.other.post(t, "/equipo/jig/vista-previa", url.Values{"body": {"hola **mundo**"}}, map[string]string{"HX-Request": "true"}), 200, "<strong>mundo</strong>")
	// Los reportes siguen abiertos.
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"spam"}}), 303)
	// Quien mantiene sigue participando.
	if loc := discuss(m.owner, "Anuncio de ana"); !strings.Contains(loc, "/discusiones/") || strings.Contains(loc, "/discusiones/1") {
		t.Errorf("ana participa con el límite puesto: %s", loc)
	}
	// Quitarlo.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/limite/quitar", url.Values{}), 303)
	if loc := discuss(m.other, "Otra de beto de nuevo"); !strings.Contains(loc, "/discusiones/") {
		t.Errorf("sin límite beto vuelve a participar: %s", loc)
	}
	if w := m.owner.cpost(t, "/equipo/jig/moderacion/limite", url.Values{"tipo": {"miembros"}, "plazo": {"2d"}}); w.Code != 303 {
		t.Errorf("un plazo inválido vuelve con un aviso: %d", w.Code)
	}
	if _, err := m.q.ActiveInteractionLimit(context.Background(), m.proj.ID); err == nil {
		t.Error("un plazo inválido no pone nada")
	}
	// Quedó en la auditoría.
	var n int
	if err := m.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action IN ('moderation.limit.set','moderation.limit.lift')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("eventos de auditoría = %d (%v), quiero 2", n, err)
	}
}

func TestInterruptorGeneralDelProyecto(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	propose := func(who *env, title string) string {
		w := who.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {title}, "descripcion": {"cuerpo"}, "modo": {"archivo"}, "ruta": {"docs/" + strings.ReplaceAll(strings.ToLower(title), " ", "-") + ".md", "", ""}, "contenido": {"x\n", "", ""}})
		b := body(w)
		if i := strings.Index(b, "prop-alerta"); i >= 0 { // solo el aviso de la página, no todo el HTML
			b = b[i:min(len(b), i+600)]
		}
		return w.Header().Get("Location") + "|" + b
	}
	// Por defecto, una persona de fuera propone.
	if r := propose(m.other, "Primera"); !strings.HasPrefix(r, "/equipo/jig/propuestas/1|") {
		t.Fatalf("por defecto beto propone: %.200s", r)
	}
	b := expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Interruptor general", "Apagar lo de fuera", "Personas y agentes con responsable")
	if strings.Contains(b, "Volver a lo normal") {
		t.Error("con la política por defecto no hay nada que restaurar")
	}
	// Ni beto ni un agente mueven el interruptor.
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/equipo/jig/moderacion/interruptor", url.Values{"accion": {"apagar"}}); w.Code != http.StatusForbidden {
			t.Errorf("%s no mueve el interruptor: %d", name, w.Code)
		}
	}
	var off int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM project_interaction`).Scan(&off); err != nil || off != 0 {
		t.Fatalf("nadie debería haber tocado el interruptor: %d %v", off, err)
	}

	// Un clic apaga lo de fuera.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/interruptor", url.Values{"accion": {"apagar"}}), 303)
	expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Apagado", "Volver a lo normal")
	if r := propose(m.other, "Segunda"); strings.HasPrefix(r, "/equipo/jig/propuestas/2|") || !strings.Contains(r, "no recibe propuestas de fuera") {
		t.Fatalf("apagado: beto no propone y se le dice por qué: %.300s", r)
	}
	if w := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Hola desde fuera"}, "texto": {"x"}}); strings.Contains(w.Header().Get("Location"), "/discusiones/1") {
		t.Errorf("apagado: beto no abre discusiones: %s", w.Header().Get("Location"))
	}
	// La lista de propuestas lo dice en vez de ofrecer el botón.
	expect(t, m.other.get(t, "/equipo/jig/propuestas"), 200, "Propuestas de fuera cerradas por ahora")
	if r := propose(m.owner, "De ana"); !strings.HasPrefix(r, "/equipo/jig/propuestas/2|") {
		t.Errorf("apagado: quien mantiene sigue proponiendo: %.200s", r)
	}
	if w := m.owner.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Anuncio de ana"}, "texto": {"x"}}); !strings.Contains(w.Header().Get("Location"), "/discusiones/1") {
		t.Errorf("apagado: ana sigue abriendo discusiones: %s", w.Header().Get("Location"))
	}

	// Solo personas: el agente de beto no propone, beto sí.
	bbot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot-beto", DisplayName: "robot-beto", ResponsibleUserID: &m.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	betoBot := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	betoBot.sessionFor(t, bbot.ID)
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/interruptor", url.Values{"accion": {"guardar"}, "quien": {"humanos"}, "discusiones": {"1"}, "comentarios": {"1"}}), 303)
	if r := propose(betoBot, "Del robot"); !strings.Contains(r, "solo recibe propuestas de personas") {
		t.Fatalf("humanos: el agente no propone: %.300s", r)
	}
	if r := propose(m.other, "Tercera"); !strings.HasPrefix(r, "/equipo/jig/propuestas/3|") {
		t.Fatalf("humanos: beto propone: %.200s", r)
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/interruptor", url.Values{"accion": {"guardar"}, "quien": {"agentes-con-responsable"}, "discusiones": {"1"}, "comentarios": {"1"}}), 303)
	if r := propose(betoBot, "Del robot otra vez"); !strings.HasPrefix(r, "/equipo/jig/propuestas/4|") {
		t.Fatalf("agentes con responsable: el robot propone: %.300s", r)
	}

	// Exigir una issue aceptada (se liberan los cupos de propuestas abiertas de beto).
	if _, err := m.pool(t).Exec(ctx, `UPDATE proposals SET state = 'closed' WHERE state = 'open'`); err != nil {
		t.Fatal(err)
	}
	for i, acc := range []bool{false, true} {
		if _, err := m.pool(t).Exec(ctx, `INSERT INTO issues (project_id, number, title, author_kind, author_name, accepted) VALUES ($1, $2, $3, 'user', 'ana', $4)`, m.proj.ID, 100+i, "una issue", acc); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/interruptor", url.Values{"accion": {"guardar"}, "quien": {"agentes-con-responsable"}, "exige_issue": {"1"}, "discusiones": {"1"}, "comentarios": {"1"}}), 303)
	if r := propose(m.other, "Sin issue"); !strings.Contains(r, "issue aceptada") {
		t.Fatalf("sin issue: se pide una: %.300s", r)
	}
	if r := propose(m.other, "Con issue sin aceptar #100"); !strings.Contains(r, "issue aceptada") {
		t.Fatalf("una issue sin aceptar no vale: %.300s", r)
	}
	if r := propose(m.other, "Resuelve #101"); !strings.HasPrefix(r, "/equipo/jig/propuestas/5|") {
		t.Fatalf("con una issue aceptada propone: %.300s", r)
	}
	if r := propose(m.owner, "Sin issue de ana"); !strings.HasPrefix(r, "/equipo/jig/propuestas/6|") {
		t.Fatalf("quien mantiene no necesita issue: %.300s", r)
	}
	// Volver a lo normal.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/interruptor", url.Values{"accion": {"restaurar"}}), 303)
	if r := propose(m.other, "Otra más sin issue"); !strings.HasPrefix(r, "/equipo/jig/propuestas/7|") {
		t.Fatalf("restaurado: beto propone sin issue: %.200s", r)
	}
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'moderation.switch'`).Scan(&n); err != nil || n != 5 {
		t.Errorf("la auditoría del interruptor = %d (%v), quiero 5", n, err)
	}
}

func TestOcultarYBloquearConversacionesEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	if w := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una discusión"}, "texto": {"abre beto"}}); !strings.Contains(w.Header().Get("Location"), "/discusiones/1") {
		t.Fatalf("beto abre la discusión: %s", w.Header().Get("Location"))
	}
	loc := m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"compra pastillas-xyz"}}).Header().Get("Location")
	if !strings.Contains(loc, "#c-") {
		t.Fatalf("beto comenta: %s", loc)
	}
	cid := loc[strings.Index(loc, "#c-")+3:]

	// Beto ni el agente (aunque sea dueño de la organización) ocultan.
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		who.cpost(t, "/equipo/jig/comentarios/"+cid+"/ocultar", url.Values{"motivo": {"spam"}})
		if n := hiddenCount(t, m); n != 0 {
			t.Fatalf("%s ocultó un comentario", name)
		}
	}
	expect(t, m.owner.get(t, "/equipo/jig/discusiones/1"), 200, "pastillas-xyz", "Ocultar")
	// Ana lo marca como spam: sale del servidor solo para quien modera y cuesta reputación.
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/ocultar", url.Values{"motivo": {"spam"}}), 303)
	if hiddenCount(t, m) != 1 {
		t.Fatal("el comentario debe quedar oculto")
	}
	for name, who := range map[string]*env{"beto": m.other, "anónimo": {srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}} {
		b := body(who.get(t, "/equipo/jig/discusiones/1"))
		if strings.Contains(b, "pastillas-xyz") || !strings.Contains(b, "Comentario oculto por moderación") || strings.Contains(b, "Restaurar") || strings.Contains(b, "com-oculto-det") {
			t.Errorf("%s no debe ver el texto ni los controles: oculto=%v", name, strings.Contains(b, "pastillas-xyz"))
		}
	}
	b := expect(t, m.owner.get(t, "/equipo/jig/discusiones/1"), 200, "Comentario oculto por moderación", "spam", "Mostrar", "Restaurar", "pastillas-xyz")
	if strings.Contains(b, "hx-confirm=\"¿Borrar este comentario") && strings.Contains(b, "pastillas-xyz") && !strings.Contains(b, "com-oculto-det") {
		t.Error("lo oculto va plegado para quien modera")
	}
	var score int32
	if err := m.pool(t).QueryRow(ctx, `SELECT coalesce(sum(weight), 0) FROM reputation_marks WHERE user_id = $1 AND kind = 'spam'`, m.beto.ID).Scan(&score); err != nil || score != -10 {
		t.Errorf("la marca de spam = %d (%v), quiero -10", score, err)
	}
	// Ocultar otra vez no suma otra marca.
	m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/ocultar", url.Values{"motivo": {"spam"}})
	if err := m.pool(t).QueryRow(ctx, `SELECT coalesce(sum(weight), 0) FROM reputation_marks WHERE user_id = $1`, m.beto.ID).Scan(&score); err != nil || score != -10 {
		t.Errorf("sin doble marca: %d (%v)", score, err)
	}
	// Restaurar devuelve los puntos y lo ven todos.
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/mostrar", url.Values{}), 303)
	if err := m.pool(t).QueryRow(ctx, `SELECT coalesce(sum(weight), 0) FROM reputation_marks WHERE user_id = $1`, m.beto.ID).Scan(&score); err != nil || score != 0 {
		t.Errorf("restaurado: la reputación vuelve a 0, es %d (%v)", score, err)
	}
	expect(t, m.other.get(t, "/equipo/jig/discusiones/1"), 200, "pastillas-xyz")
	// Con otro motivo no hay marca.
	m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/ocultar", url.Values{"motivo": {"fuera-de-tema"}})
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM reputation_marks WHERE user_id = $1`, m.beto.ID).Scan(&score); err != nil || score != 2 {
		t.Errorf("solo las dos marcas anteriores: %d (%v)", score, err)
	}
	expect(t, m.other.get(t, "/equipo/jig/discusiones/1"), 200, "Comentario oculto por moderación")

	// Un reporte resuelto con «ocultar» oculta, no borra.
	m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/mostrar", url.Values{})
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/reportar", url.Values{"motivo": {"abuso"}, "detalle": {"tono"}}), 303)
	rows, _ := m.q.ListReportsOfProject(ctx, store.ListReportsOfProjectParams{ProjectID: &m.proj.ID, OnlyOpen: true, Limit: 5})
	if len(rows) != 1 {
		t.Fatalf("reportes abiertos = %d", len(rows))
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/"+rows[0].ID.String()+"/resolver", url.Values{"resolucion": {"ocultado"}}), 303)
	var deleted bool
	if err := m.pool(t).QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM conv_comments WHERE id = $1`, cid).Scan(&deleted); err != nil || deleted {
		t.Errorf("ocultar por reporte no borra el comentario: borrado=%v %v", deleted, err)
	}
	var reason string
	if err := m.pool(t).QueryRow(ctx, `SELECT reason FROM conv_moderation WHERE comment_id = $1 AND kind = 'hidden'`, cid).Scan(&reason); err != nil || reason != "abuso" {
		t.Errorf("el motivo del reporte pasa al comentario oculto: %q %v", reason, err)
	}
	m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/mostrar", url.Values{})

	// Bloquear el hilo de una propuesta.
	if w := m.other.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "descripcion": {"x"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# x\n", "", ""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("beto propone: %d", w.Code)
	}
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		who.cpost(t, "/equipo/jig/conversacion/bloqueo", url.Values{"tipo": {"proposal"}, "clave": {"1"}, "accion": {"bloquear"}, "motivo": {"acalorado"}})
		var locked int
		if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_moderation WHERE kind = 'locked'`).Scan(&locked); err != nil || locked != 0 {
			t.Fatalf("%s no bloquea hilos (%d, %v)", name, locked, err)
		}
	}
	b = expect(t, m.owner.get(t, "/equipo/jig/propuestas/1"), 200, "Bloquear la conversación")
	if strings.Contains(b, "La conversación está bloqueada") {
		t.Error("todavía no está bloqueada")
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/conversacion/bloqueo", url.Values{"tipo": {"proposal"}, "clave": {"1"}, "accion": {"bloquear"}, "motivo": {"acalorado"}}), 303)
	expect(t, m.other.get(t, "/equipo/jig/propuestas/1"), 200, "La conversación está bloqueada", "no se pueden añadir comentarios", "bloqueó la conversación")
	w := m.other.cpost(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"sigo comentando"}})
	if strings.Contains(w.Header().Get("Location"), "#c-") {
		t.Fatalf("beto no comenta en el hilo bloqueado: %s", w.Header().Get("Location"))
	}
	if strings.Contains(body(m.owner.get(t, "/equipo/jig/propuestas/1")), "sigo comentando") {
		t.Error("el comentario bloqueado no se guardó")
	}
	if w := m.owner.cpost(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"aviso de ana"}}); !strings.Contains(w.Header().Get("Location"), "#c-") {
		t.Errorf("ana comenta en un hilo bloqueado: %s", w.Header().Get("Location"))
	}
	expect(t, m.owner.get(t, "/equipo/jig/propuestas/1"), 200, "Desbloquear", "aviso de ana")
	expect(t, m.owner.cpost(t, "/equipo/jig/conversacion/bloqueo", url.Values{"tipo": {"proposal"}, "clave": {"1"}, "accion": {"desbloquear"}}), 303)
	if w := m.other.cpost(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"ya puedo"}}); !strings.Contains(w.Header().Get("Location"), "#c-") {
		t.Errorf("desbloqueado, beto comenta: %s", w.Header().Get("Location"))
	}
	// Los issues y las discusiones tienen su propio bloqueo.
	m.owner.cpost(t, "/equipo/jig/conversacion/bloqueo", url.Values{"tipo": {"issue"}, "clave": {"1"}, "accion": {"bloquear"}})
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'moderation.comment.%' OR action LIKE 'moderation.thread.%'`).Scan(&n); err != nil || n < 7 {
		t.Errorf("la auditoría registra ocultar, restaurar y bloquear: %d (%v)", n, err)
	}
}

func hiddenCount(t *testing.T, m *modEnv) int {
	t.Helper()
	var n int
	if err := m.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM conv_moderation WHERE kind = 'hidden'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (m *modEnv) notices(t *testing.T, userID any, kind, state string) int {
	t.Helper()
	var n int
	q := `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = $2`
	args := []any{userID, kind}
	if state != "" {
		q += ` AND state = $3`
		args = append(args, state)
	}
	if err := m.pool(t).QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSancionesYApelacionEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	org, _ := m.q.GetOrgBySlug(ctx, "equipo")
	ana, _ := m.q.GetUserByHandle(ctx, "ana")
	cora, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "cora", DisplayName: "Cora"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: cora.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	second := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	second.sessionFor(t, cora.ID)
	botBeto, _ := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot-beto", DisplayName: "robot-beto", ResponsibleUserID: &m.beto.ID})
	betoBot := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	betoBot.sessionFor(t, botBeto.ID)
	sanctions := func() int {
		var n int
		_ = m.pool(t).QueryRow(ctx, `SELECT count(*) FROM sanctions`).Scan(&n)
		return n
	}
	form := url.Values{"cuenta": {"beto"}, "nivel": {"limite"}, "plazo": {"24h"}, "nota": {"Cuida el tono en las issues."}}

	// Nadie que no sea una persona que modera sanciona.
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/equipo/jig/moderacion/bloqueos", form); w.Code != http.StatusForbidden {
			t.Errorf("%s no sanciona: %d", name, w.Code)
		}
	}
	// Sin nota no hay sanción: la persona la va a leer.
	bad := url.Values{"cuenta": {"beto"}, "nivel": {"limite"}, "plazo": {"24h"}, "nota": {""}}
	m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", bad)
	if sanctions() != 0 {
		t.Fatal("una sanción sin nota no se aplica")
	}
	// No se sanciona a quien mantiene el proyecto.
	m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", url.Values{"cuenta": {"cora"}, "nivel": {"aviso"}, "nota": {"x"}})
	if sanctions() != 0 {
		t.Fatal("no se sanciona a un mantenedor")
	}

	b := expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Escala de sanciones", "Sancionar a una cuenta", "Aviso", "Límite", "Bloqueo")
	if strings.Contains(b, "<h2 id=\"ap-t\">") {
		t.Error("sin apelaciones no hay sección de apelaciones")
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", form), 303)
	if sanctions() != 1 {
		t.Fatal("la sanción debe quedar registrada")
	}
	var snID string
	if err := m.pool(t).QueryRow(ctx, `SELECT id FROM sanctions`).Scan(&snID); err != nil {
		t.Fatal(err)
	}
	if n := m.notices(t, m.beto.ID, "sancion", ""); n != 1 {
		t.Errorf("beto recibe un aviso de la sanción: %d", n)
	}
	// El límite corta la participación y el mensaje manda a la pestaña Comunidad.
	w := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Reclamo"}, "texto": {"x"}})
	if strings.Contains(w.Header().Get("Location"), "/discusiones/1") {
		t.Fatalf("limitado no abre discusiones: %s", w.Header().Get("Location"))
	}
	b = expect(t, m.other.get(t, "/equipo/jig/sancion"), 200, "Tu situación en jig", "Cuida el tono en las issues.", "Límite", "Vigente", "Apelar", "Cómo sanciona este proyecto")
	expect(t, m.other.get(t, "/equipo/jig/comunidad"), 200, "Tienes sanciones en este proyecto", "Ver mi situación")
	// Su agente ve lo mismo, pero no apela: lo hace su responsable.
	b = expect(t, betoBot.get(t, "/equipo/jig/sancion"), 200, "Cuida el tono en las issues.", "responde por este agente")
	if strings.Contains(b, "Enviar la apelación") {
		t.Error("un agente no apela")
	}
	if w := betoBot.cpost(t, "/equipo/jig/sancion/"+snID+"/apelar", url.Values{"texto": {"apelo"}}); w.Code != http.StatusSeeOther {
		t.Errorf("apelar como agente vuelve con un aviso: %d", w.Code)
	}
	var apps int
	_ = m.pool(t).QueryRow(ctx, `SELECT count(*) FROM appeals`).Scan(&apps)
	if apps != 0 {
		t.Fatal("el agente no apeló")
	}
	// Una persona ajena a la sanción no la apela.
	m.owner.cpost(t, "/equipo/jig/sancion/"+snID+"/apelar", url.Values{"texto": {"yo no soy beto"}})
	_ = m.pool(t).QueryRow(ctx, `SELECT count(*) FROM appeals`).Scan(&apps)
	if apps != 0 {
		t.Fatal("solo apela la persona sancionada")
	}
	// Beto apela; solo una vez.
	expect(t, m.other.cpost(t, "/equipo/jig/sancion/"+snID+"/apelar", url.Values{"texto": {"Fue un malentendido con Ana."}}), 303)
	m.other.cpost(t, "/equipo/jig/sancion/"+snID+"/apelar", url.Values{"texto": {"otra vez"}})
	_ = m.pool(t).QueryRow(ctx, `SELECT count(*) FROM appeals`).Scan(&apps)
	if apps != 1 {
		t.Fatalf("una apelación por sanción: %d", apps)
	}
	expect(t, m.other.get(t, "/equipo/jig/sancion"), 200, "Tu apelación", "Fue un malentendido con Ana.", "Otra persona que modera el proyecto")
	// El aviso llega a quien puede resolverla (Cora), no a quien puso la sanción.
	if m.notices(t, cora.ID, "apelacion", "nueva") != 1 || m.notices(t, ana.ID, "apelacion", "") != 0 {
		t.Errorf("el aviso de la apelación va a Cora: cora=%d ana=%d", m.notices(t, cora.ID, "apelacion", ""), m.notices(t, ana.ID, "apelacion", ""))
	}
	var apID string
	_ = m.pool(t).QueryRow(ctx, `SELECT id FROM appeals`).Scan(&apID)

	// Ana ve la apelación pero no puede resolverla; el contador del menú del proyecto cuenta 1.
	b = expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Apelaciones", "Fue un malentendido con Ana.", "la resuelve otra persona")
	if strings.Contains(b, `name="decision"`) {
		t.Error("quien puso la sanción no ve el formulario de resolver")
	}
	if !strings.Contains(body(m.owner.get(t, "/equipo/jig/comunidad")), `class="cifra cifra-aviso">1<span`) {
		t.Error("el menú del proyecto cuenta la apelación abierta")
	}
	m.owner.cpost(t, "/equipo/jig/moderacion/apelaciones/"+apID+"/resolver", url.Values{"decision": {"aceptar"}, "nota": {"me arrepiento"}})
	var state string
	_ = m.pool(t).QueryRow(ctx, `SELECT state FROM appeals`).Scan(&state)
	if state != "abierta" {
		t.Fatalf("Ana no resuelve la apelación de su propia sanción: %s", state)
	}
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/equipo/jig/moderacion/apelaciones/"+apID+"/resolver", url.Values{"decision": {"aceptar"}, "nota": {"x"}}); w.Code != http.StatusForbidden {
			t.Errorf("%s no resuelve apelaciones: %d", name, w.Code)
		}
	}
	// Cora la resuelve: acepta.
	expect(t, second.get(t, "/equipo/jig/moderacion"), 200, `name="decision"`)
	rejectFirst := second.cpost(t, "/equipo/jig/moderacion/apelaciones/"+apID+"/resolver", url.Values{"decision": {"aceptar"}, "nota": {""}})
	if rejectFirst.Code != http.StatusSeeOther {
		t.Fatalf("sin motivo vuelve con un aviso: %d", rejectFirst.Code)
	}
	_ = m.pool(t).QueryRow(ctx, `SELECT state FROM appeals`).Scan(&state)
	if state != "abierta" {
		t.Fatalf("sin motivo no se resuelve: %s", state)
	}
	expect(t, second.cpost(t, "/equipo/jig/moderacion/apelaciones/"+apID+"/resolver", url.Values{"decision": {"aceptar"}, "nota": {"Tiene razón: fue un malentendido."}}), 303)
	_ = m.pool(t).QueryRow(ctx, `SELECT state FROM appeals`).Scan(&state)
	if state != "aceptada" {
		t.Fatalf("estado = %s", state)
	}
	if loc := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Ya puedo"}, "texto": {"x"}}).Header().Get("Location"); !strings.Contains(loc, "/discusiones/1") {
		t.Errorf("aceptada la apelación, beto vuelve a participar: %s", loc)
	}
	expect(t, m.other.get(t, "/equipo/jig/sancion"), 200, "Tiene razón: fue un malentendido.", "Levantada", "Respuesta de @cora")
	if m.notices(t, m.beto.ID, "apelacion-resuelta", "") != 1 {
		t.Error("beto recibe la respuesta")
	}
	if m.notices(t, cora.ID, "apelacion", "nueva") != 0 {
		t.Error("el aviso de la apelación se cierra al resolverla")
	}
	var score int32
	if err := m.pool(t).QueryRow(ctx, `SELECT coalesce(sum(weight), 0) FROM reputation_marks WHERE user_id = $1`, m.beto.ID).Scan(&score); err != nil || score != 0 {
		t.Errorf("la reputación vuelve a 0: %d %v", score, err)
	}

	// Reportes: avisan una vez a quien modera (no a quien reportó) y se cierran al resolverlos.
	loc := m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"un comentario discutible"}}).Header().Get("Location")
	cid := loc[strings.Index(loc, "#c-")+3:]
	expect(t, second.cpost(t, "/equipo/jig/comentarios/"+cid+"/reportar", url.Values{"motivo": {"abuso"}, "detalle": {"tono"}}), 303)
	if m.notices(t, ana.ID, "reporte", "nueva") != 1 || m.notices(t, cora.ID, "reporte", "") != 0 {
		t.Errorf("el reporte avisa a Ana y no a Cora, que lo hizo: ana=%d cora=%d", m.notices(t, ana.ID, "reporte", ""), m.notices(t, cora.ID, "reporte", ""))
	}
	if !strings.Contains(body(m.owner.get(t, "/equipo/jig/comunidad")), `class="cifra cifra-aviso">1<span`) {
		t.Error("el menú cuenta el reporte abierto")
	}
	rows, _ := m.q.ListReportsOfProject(ctx, store.ListReportsOfProjectParams{ProjectID: &m.proj.ID, OnlyOpen: true, Limit: 5})
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/"+rows[0].ID.String()+"/resolver", url.Values{"resolucion": {"aviso"}, "nota": {"Cuida las formas, por favor."}}), 303)
	if m.notices(t, ana.ID, "reporte", "nueva") != 0 {
		t.Error("el aviso del reporte se cierra al resolverlo")
	}
	expect(t, m.other.get(t, "/equipo/jig/sancion"), 200, "Cuida las formas, por favor.", "Aviso")

	// Escala del proyecto: sin el paso «bloqueo» no se aplica.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/conducta", url.Values{"paso": {"aviso", "limite"}, "nota": {"Primero avisamos; bloqueamos solo si el proyecto lo necesita."}}), 303)
	before := sanctions()
	m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", url.Values{"cuenta": {"beto"}, "nivel": {"bloqueo"}, "nota": {"x"}})
	if sanctions() != before {
		t.Error("el proyecto ya no usa el bloqueo")
	}
	expect(t, m.other.get(t, "/equipo/jig/sancion"), 200, "No lo usa este proyecto", "Primero avisamos")
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/equipo/jig/moderacion/conducta", url.Values{"paso": {"aviso"}}); w.Code != http.StatusForbidden {
			t.Errorf("%s no cambia la escala: %d", name, w.Code)
		}
	}
	// Auditoría.
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('moderation.sanction','moderation.appeal','moderation.appeal.resolve','moderation.conduct.set')`).Scan(&n); err != nil || n < 4 {
		t.Errorf("auditoría de sanciones: %d (%v)", n, err)
	}
	// Quien no está sancionado ve una página vacía y nadie anónimo la ve.
	expect(t, m.owner.get(t, "/equipo/jig/sancion"), 200, "No tienes sanciones aquí")
	if w := (&env{h: m.h, q: m.q}).get(t, "/equipo/jig/sancion"); w.Code != http.StatusSeeOther {
		t.Errorf("sin cuenta pide entrar: %d", w.Code)
	}
}
