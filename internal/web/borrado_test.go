package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/store"
)

var (
	// El artículo de un comentario. La descripción no lo es, aunque su menú lleve enlaces /comentarios/{id}/.
	comentarioID = regexp.MustCompile(`<article [^>]*id="c-([0-9a-f-]{36})"`)
	versionForm  = regexp.MustCompile(`action="(/equipo/jig/comentarios/[0-9a-f-]{36}/versiones/\d+/borrar)"`)
)

// D28: eliminar una versión es de una persona con sesión y con confirmación; la página avisa de lo que no se recoge.
func TestEliminarUnaVersionEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	const secret = "zzclavefiltrada"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo"}})
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"la clave es " + secret}}), 303)
	found := comentarioID.FindStringSubmatch(body(m.other.get(t, "/equipo/jig/issues/1")))
	if found == nil {
		t.Fatal("el issue no muestra el comentario")
	}
	com := "/equipo/jig/comentarios/" + found[1]
	expect(t, m.other.cpost(t, com+"/editar", url.Values{"body": {"ya la quité"}}), 303)

	page := expect(t, m.other.get(t, com+"/historial"), 200, secret, "Eliminar esta versión", "cámbiala", "no se puede deshacer")
	f := versionForm.FindStringSubmatch(page)
	if f == nil {
		t.Fatal("falta el formulario de eliminar la versión")
	}
	action := f[1]

	// Sin la casilla no se elimina nada.
	expect(t, m.other.cpost(t, action, url.Values{}), 303)
	expect(t, m.other.get(t, com+"/historial"), 200, secret)

	// El agente, ni con el rol más alto: no ve el botón ni puede.
	if strings.Contains(body(m.agent.get(t, com+"/historial")), "/versiones/") {
		t.Error("un agente no debe ver el formulario")
	}
	if w := m.agent.cpost(t, action, url.Values{"confirmar": {"si"}}); w.Code != http.StatusForbidden {
		t.Errorf("agente: %d", w.Code)
	}
	// Con un token, tampoco, aunque venga con la sesión de quien escribió.
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+action, strings.NewReader("confirmar=si"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	r.Header.Set("Authorization", "Bearer jighub_pat_cualquiera")
	r.AddCookie(m.other.cookie)
	w := httptest.NewRecorder()
	m.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized {
		t.Errorf("con token: %d", w.Code)
	}
	expect(t, m.other.get(t, com+"/historial"), 200, secret)

	expect(t, m.other.cpost(t, action, url.Values{"confirmar": {"si"}}), 303)
	after := expect(t, m.other.get(t, com+"/historial"), 200, "Versión eliminada por beto")
	if strings.Contains(after, secret) || strings.Contains(after, action) {
		t.Errorf("sigue el texto o el formulario: %.600s", after)
	}
	var n int
	if err := m.pool(t).QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events a WHERE action = 'conversation.version_purge' AND actor_id = $2 AND at > now() - interval '1 minute'
		   AND a::text NOT LIKE '%' || $1 || '%'`, secret, m.beto.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría con quién y cuándo, sin el texto: %d %v", n, err)
	}
}

// D28: un título anterior se elimina también de la línea de tiempo.
func TestEliminarUnTituloEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	const secret = "zztitulofiltrado"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {secret}, "body": {"cuerpo"}})
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/titulo", url.Values{"titulo": {"limpio"}}), 303)
	expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, secret, "Eliminar un título anterior")

	page := expect(t, m.other.get(t, "/equipo/jig/issues/1/titulos"), 200, secret, "cámbiala", "no se puede deshacer")
	cambio := regexp.MustCompile(`name="cambio" value="(\d+)"`).FindStringSubmatch(page)
	campo := regexp.MustCompile(`name="campo" value="(\w+)"`).FindStringSubmatch(page)
	if cambio == nil || campo == nil {
		t.Fatal("falta el formulario")
	}
	// Sin la casilla no se elimina.
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/titulos/borrar", url.Values{"cambio": {cambio[1]}, "campo": {campo[1]}}), 303)
	expect(t, m.other.get(t, "/equipo/jig/issues/1/titulos"), 200, secret)
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/titulos/borrar", url.Values{"cambio": {cambio[1]}, "campo": {campo[1]}, "confirmar": {"si"}}), 303)
	after := expect(t, m.owner.get(t, "/equipo/jig/issues/1"), 200, "título eliminado")
	if strings.Contains(after, secret) {
		t.Error("el título sigue en la página")
	}
	var n int
	if err := m.pool(t).QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events a WHERE action = 'conversation.version_purge' AND actor_id = $2 AND a::text NOT LIKE '%' || $1 || '%'`,
		secret, m.beto.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría con quién, sin el título: %d %v", n, err)
	}
}

// Lo de un agente cuenta como propio de quien responde por él, mientras pueda leer el proyecto; lo reportado, no. La
// auditoría dice quién eliminó y de qué agente era, nunca el texto.
func TestElResponsableEliminaLoDeSuAgente(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	bot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "ayudante", ResponsibleUserID: &m.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	const oldText, oldTitle = "zzversionagente", "zztituloagente"
	m.owner.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {oldTitle}, "body": {"cuerpo"}})
	expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/titulo", url.Values{"titulo": {"limpio"}}), 303)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := m.pool(t).Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE issues SET author_id = $1, author_kind = 'agent', author_name = 'ayudante' WHERE project_id = $2 AND number = 1`, bot.ID, m.proj.ID)
	// El título también lo cambió el agente: si lo hubiera cambiado otra persona, el anterior quedaría guardado.
	exec(`UPDATE conv_events SET actor_kind = 'agent', actor_name = 'ayudante' WHERE kind = 'renamed' AND project_id = $1`, m.proj.ID)
	c, err := m.q.InsertComment(ctx, store.InsertCommentParams{ProjectID: m.proj.ID, SubjectKind: "issue", SubjectKey: "1", Role: "comment",
		AuthorKind: "agent", AuthorID: &bot.ID, AuthorName: "ayudante", Body: "texto vigente"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO conv_revisions (comment_id, rev, body, action, by_name) VALUES ($1, 1, $2, 'edit', 'ayudante')`, c.ID, oldText)
	exec(`UPDATE conv_comments SET edited_at = now() WHERE id = $1`, c.ID)
	history, titles := "/equipo/jig/comentarios/"+c.ID.String()+"/historial", "/equipo/jig/issues/1/titulos"

	// Con un reporte abierto, ser responsable no da nada.
	exec(`INSERT INTO reports (target_kind, target_id, project_id, reason) VALUES ('comment', $1, $2, 'abuso')`, c.ID.String(), m.proj.ID)
	got := expect(t, m.other.get(t, history), 200, "Texto editado")
	if strings.Contains(got, oldText) || strings.Contains(got, "/versiones/") {
		t.Errorf("reportado: %.600s", got)
	}
	exec(`UPDATE reports SET state = 'descartado'`)

	page := expect(t, m.other.get(t, history), 200, oldText, "/versiones/")
	f := versionForm.FindStringSubmatch(page)
	if f == nil {
		t.Fatal("falta el formulario de eliminar la versión")
	}
	action := f[1]
	page = expect(t, m.other.get(t, titles), 200, oldTitle)
	cambio := regexp.MustCompile(`name="cambio" value="(\d+)"`).FindStringSubmatch(page)
	campo := regexp.MustCompile(`name="campo" value="(\w+)"`).FindStringSubmatch(page)
	if cambio == nil || campo == nil {
		t.Fatal("falta el formulario del título")
	}
	titleForm := url.Values{"cambio": {cambio[1]}, "campo": {campo[1]}, "confirmar": {"si"}}

	// Pierde el acceso al proyecto: ni ve ni elimina, por responsable que sea.
	exec(`UPDATE projects SET visibility = 'private' WHERE id = $1`, m.proj.ID)
	for _, path := range []string{history, titles} {
		if w := m.other.get(t, path); w.Code == http.StatusOK || strings.Contains(body(w), "zz") {
			t.Errorf("sin acceso, %s: %d", path, w.Code)
		}
	}
	for path, form := range map[string]url.Values{action: {"confirmar": {"si"}}, titles + "/borrar": titleForm} {
		if w := m.other.cpost(t, path, form); w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
			t.Errorf("sin acceso, eliminar %s: %d", path, w.Code)
		}
	}
	expect(t, m.owner.get(t, history), 200, oldText)

	exec(`UPDATE projects SET visibility = 'public' WHERE id = $1`, m.proj.ID)
	expect(t, m.other.cpost(t, action, url.Values{"confirmar": {"si"}}), 303)
	expect(t, m.other.get(t, history), 200, "Versión eliminada por beto")
	expect(t, m.other.cpost(t, titles+"/borrar", titleForm), 303)
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events a WHERE action = 'conversation.version_purge' AND actor_id = $1
		AND a::text LIKE '%ayudante%' AND a::text NOT LIKE '%zz%'`, m.beto.ID).Scan(&n); err != nil || n != 2 {
		t.Errorf("auditoría con quién y de qué agente, sin el texto: %d %v", n, err)
	}
}

// D25: apagada, la página cuenta lo que hay, no promete plazos ni deja eliminar; encendida, avisa del plazo y elimina.
func TestAjustesBorrado(t *testing.T) {
	for _, mode := range []string{config.PurgeCount, config.PurgeDelete} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t, func(c *config.Config) { c.Purge = mode })
			e.login(t)
			e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo"}})
			expect(t, e.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"zzborrable"}}), 303)
			found := comentarioID.FindStringSubmatch(body(e.get(t, "/equipo/jig/issues/1")))
			if found == nil {
				t.Fatal("el issue no muestra el comentario")
			}
			expect(t, e.cpost(t, "/equipo/jig/comentarios/"+found[1]+"/borrar", url.Values{}), 303)

			const trash, purge = "/equipo/jig/ajustes/borrado", "/equipo/jig/ajustes/borrado/eliminar"
			page := expect(t, e.get(t, trash), 200, "Guardados: 1")
			if strings.Contains(page, "zzborrable") {
				t.Error("la lista no lleva el texto")
			}
			stored := func() (n int) {
				if err := e.pool(t).QueryRow(context.Background(), "SELECT count(*) FROM conv_comments WHERE body = 'zzborrable'").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			if mode == config.PurgeCount {
				if strings.Contains(page, "30 días") || strings.Contains(page, purge) {
					t.Errorf("apagada no promete ni ofrece eliminar: %.600s", page)
				}
				expect(t, e.cpost(t, purge, url.Values{"confirmar": {"si"}}), 303)
				if stored() != 1 {
					t.Fatal("apagada no elimina")
				}
				return
			}
			if !strings.Contains(page, "30 días") || !strings.Contains(page, purge) {
				t.Errorf("encendida dice el plazo y ofrece eliminar: %.600s", page)
			}
			expect(t, e.cpost(t, purge, url.Values{}), 303)
			if stored() != 1 {
				t.Fatal("sin confirmación no elimina")
			}
			if _, err := e.pool(t).Exec(context.Background(),
				`INSERT INTO reports (target_kind, target_id, project_id, reason) SELECT 'comment', id::text, project_id, 'abuso' FROM conv_comments WHERE id = $1`,
				found[1]); err != nil {
				t.Fatal(err)
			}
			// Lo propio reportado: el mismo mensaje que por cualquier otro motivo, sin decir cuál.
			const held = "eliminar del todo por ahora"
			for _, form := range []url.Values{{"confirmar": {"si"}}, {"confirmar": {"si"}, "id": {found[1]}}} {
				w := e.cpost(t, purge, form)
				expect(t, w, 303)
				next := expect(t, e.getAfter(t, trash, w), 200)
				if !strings.Contains(strings.ToLower(next), held) {
					t.Errorf("no lo dice: %.600s", next)
				}
				if stored() != 1 {
					t.Fatal("eliminó algo con un reporte abierto")
				}
			}
			if _, err := e.pool(t).Exec(context.Background(), "UPDATE reports SET state = 'descartado'"); err != nil {
				t.Fatal(err)
			}
			// Vaciar pide además confirmar quién eres.
			e.pideAlgoParaConfirmar(t)
			expect(t, e.cpost(t, purge, url.Values{"confirmar": {"si"}}), 200, pideConfirmar)
			if stored() != 1 {
				t.Fatal("eliminó sin confirmar quién es")
			}
			e.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
			expect(t, e.cpost(t, purge, url.Values{"confirmar": {"si"}}), 303)
			if stored() != 0 {
				t.Fatal("no eliminó")
			}
			if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'conversation.purge' AND detail->>'comentario' = $1`, found[1]); n != 1 {
				t.Errorf("la auditoría dice qué comentario: %d", n)
			}
		})
	}
}

// pideAlgoParaConfirmar da a las cuentas un segundo factor y caduca la confirmación de sus sesiones.
func (e *env) pideAlgoParaConfirmar(t *testing.T) {
	t.Helper()
	e.sql(t, `INSERT INTO user_totp (user_id, secret_sealed, confirmed_at) SELECT id, '\x00', now() FROM users WHERE kind = 'person' ON CONFLICT DO NOTHING`)
	e.sql(t, `UPDATE sessions SET confirmed_at = NULL, confirmed_method = ''`)
}

// segundaPersona deja otra persona con permiso y devuelve su sesión.
func segundaPersona(t *testing.T, m *modEnv) *env {
	t.Helper()
	ctx := context.Background()
	u, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "dora", DisplayName: "Dora"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: m.proj.OrgID, UserID: u.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	e := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	e.sessionFor(t, u.ID)
	return e
}

// Lo que borró quien modera no lo destruye quien lo escribió; y eliminar el texto de otra persona pide confirmar quién eres y
// una segunda persona.
func TestLoQueBorroLaModeracionEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	dora := segundaPersona(t, m)
	const secret = "zzprueba"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo"}})
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {secret}}), 303)
	found := comentarioID.FindStringSubmatch(body(m.other.get(t, "/equipo/jig/issues/1")))
	if found == nil {
		t.Fatal("el issue no muestra el comentario")
	}
	com := "/equipo/jig/comentarios/" + found[1]
	expect(t, m.other.cpost(t, com+"/editar", url.Values{"body": {"nada"}}), 303)
	f := versionForm.FindStringSubmatch(body(m.other.get(t, com+"/historial")))
	if f == nil {
		t.Fatal("falta el formulario de eliminar la versión")
	}
	expect(t, m.owner.cpost(t, com+"/borrar", url.Values{}), 303)

	page := expect(t, m.other.get(t, com+"/historial"), 200, secret, "Este texto no se puede eliminar del todo por ahora", "Pregunta a quien modera")
	if strings.Contains(page, "/versiones/") {
		t.Errorf("ofrece eliminar lo que borró la moderación: %.600s", page)
	}
	expect(t, m.other.cpost(t, f[1], url.Values{"confirmar": {"si"}}), 303)
	expect(t, m.owner.get(t, com+"/historial"), 200, secret)

	m.owner.pideAlgoParaConfirmar(t)
	expect(t, m.owner.cpost(t, f[1], url.Values{"confirmar": {"si"}}), 200, pideConfirmar)
	expect(t, m.owner.get(t, com+"/historial"), 200, secret)
	m.owner.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
	// Una sola persona no elimina: queda pedido, y repetirlo tampoco.
	for range 2 {
		w := m.owner.cpost(t, f[1], url.Values{"confirmar": {"si"}})
		expect(t, w, 303)
		expect(t, m.owner.getAfter(t, com+"/historial", w), 200, secret, "No se eliminó todavía", "Eliminación pedida por ana")
	}
	if n := m.owner.cuenta(t, `SELECT count(*) FROM audit_events a WHERE action = 'conversation.purge_request' AND a::text NOT LIKE '%zz%'`); n != 1 {
		t.Errorf("la petición se audita una vez, sin el texto: %d", n)
	}
	// Quien lo escribió lo ve pedido, sin el texto de nadie, y puede reportarlo.
	expect(t, m.other.get(t, "/equipo/jig/eliminaciones"), 200, "pedida por ana", "Reportar")

	expect(t, dora.get(t, com+"/historial"), 200, "Confirmar y eliminar")
	expect(t, dora.get(t, "/equipo/jig/eliminaciones"), 200, "pedida por ana", "Confirmar y eliminar")
	expect(t, dora.cpost(t, f[1], url.Values{"confirmar": {"si"}}), 303)
	if got := body(m.owner.get(t, com+"/historial")); strings.Contains(got, secret) {
		t.Errorf("con la segunda persona sí: %.600s", got)
	}
	page = expect(t, m.owner.get(t, "/equipo/jig/eliminaciones"), 200, "Confirmada y eliminada por dora")
	if strings.Contains(page, secret) {
		t.Error("el rastro lleva el texto")
	}
}

// D111: quien escribió reporta lo que otra persona hizo con su texto, y el reporte lo retiene; lo que ocultó otra persona no lo
// restaura él.
func TestLaVictimaReportaYNoRestaura(t *testing.T) {
	m := newModEnv(t)
	dora := segundaPersona(t, m)
	const secret = "zzlomio"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo"}})
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {secret}}), 303)
	found := comentarioID.FindStringSubmatch(body(m.other.get(t, "/equipo/jig/issues/1")))
	if found == nil {
		t.Fatal("el issue no muestra el comentario")
	}
	com := "/equipo/jig/comentarios/" + found[1]
	// Sin que nadie lo toque, lo suyo no se reporta.
	m.other.cpost(t, com+"/reportar", url.Values{"motivo": {"abuso"}})
	if n := m.owner.cuenta(t, `SELECT count(*) FROM reports`); n != 0 {
		t.Fatalf("reportó lo suyo sin tocar: %d", n)
	}
	expect(t, m.owner.cpost(t, com+"/editar", url.Values{"body": {"pisado"}}), 303)
	expect(t, m.owner.cpost(t, com+"/ocultar", url.Values{"motivo": {"abuso"}}), 303)
	expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, "Comentario oculto por moderación", com+"/reportar")

	m.other.cpost(t, com+"/mostrar", url.Values{}) // no modera
	expect(t, m.other.cpost(t, com+"/reportar", url.Values{"motivo": {"abuso"}}), 303)
	if n := m.owner.cuenta(t, `SELECT count(*) FROM reports WHERE state = 'abierto' AND target_user_id IS NULL`); n != 1 {
		t.Fatalf("el reporte de quien lo escribió, sin ir contra su cuenta: %d", n)
	}
	var rev string
	if err := m.pool(t).QueryRow(context.Background(), `SELECT id::text FROM conv_revisions WHERE comment_id = $1 AND body = $2`, found[1], secret).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	m.owner.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
	// Quien escribió dentro (ana lo editó) y cualquier otra persona: ninguna lo elimina.
	for who, says := range map[*env]string{m.owner: "eliminar del todo por ahora", dora: "reporte abierto"} {
		w := who.cpost(t, com+"/versiones/"+rev+"/borrar", url.Values{"confirmar": {"si"}})
		expect(t, w, 303)
		expect(t, who.getAfter(t, com+"/historial", w), 200, says)
	}
	if n := m.owner.cuenta(t, `SELECT count(*) FROM conv_revisions WHERE body = $1`, secret); n != 1 {
		t.Fatalf("lo reportado sigue: %d", n)
	}
}

// Una discusión que ocultó otra persona no la restaura quien escribió en ella.
func TestNoRestauraLaDiscusionQueOcultoOtraPersona(t *testing.T) {
	m := newModEnv(t)
	dora := segundaPersona(t, m)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Hilo"}, "texto": {"de ana"}}), 303)
	expect(t, dora.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"ocultar"}}), 303)
	if w := m.owner.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"mostrar"}}); w.Code != http.StatusForbidden {
		t.Fatalf("quien escribió: %d", w.Code)
	}
	expect(t, dora.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"mostrar"}}), 303)
}

// A quien no puede eliminar lo suyo se le dice lo mismo sea cual sea el motivo, con dónde preguntar.
func TestElMensajeDeLoGuardadoNoDiceElMotivo(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.AbuseContact = "abuso@prueba.test" })
	e.login(t)
	e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo"}})
	expect(t, e.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"primero"}}), 303)
	found := comentarioID.FindStringSubmatch(body(e.get(t, "/equipo/jig/issues/1")))
	if found == nil {
		t.Fatal("el issue no muestra el comentario")
	}
	com := "/equipo/jig/comentarios/" + found[1]
	expect(t, e.cpost(t, com+"/editar", url.Values{"body": {"segundo"}}), 303)
	f := versionForm.FindStringSubmatch(body(e.get(t, com+"/historial")))
	if f == nil {
		t.Fatal("falta el formulario de eliminar la versión")
	}
	e.sql(t, `INSERT INTO reports (target_kind, target_id, project_id, reason) SELECT 'comment', id::text, project_id, 'abuso' FROM conv_comments WHERE id = $1`, found[1])
	page := expect(t, e.get(t, com+"/historial"), 200, "Este texto no se puede eliminar del todo por ahora", `href="/legal/abuso"`)
	// El menú enlaza los reportes de seguridad del proyecto en todas sus páginas: ese enlace no es el motivo.
	told := strings.ReplaceAll(page, "/equipo/jig/reportes-de-seguridad", "")
	if strings.Contains(told, "/versiones/") || strings.Contains(told, "reporte") {
		t.Errorf("ofrece eliminar o dice el motivo: %.900s", page)
	}
	w := e.cpost(t, f[1], url.Values{"confirmar": {"si"}})
	expect(t, w, 303)
	expect(t, e.getAfter(t, com+"/historial", w), 200, "Este texto no se puede eliminar del todo por ahora")
	if n := e.cuenta(t, `SELECT count(*) FROM conv_revisions WHERE body = 'primero'`); n != 1 {
		t.Fatalf("la versión sigue: %d", n)
	}
}

// Quien modera y escribió dentro del comentario de otra persona, borrado por moderación, no lo elimina por la web: ni la
// versión, ni la fila por su id, ni «eliminar todo».
func TestEliminarLoQueQuienModeraEscribioEnLoAjeno(t *testing.T) {
	m := newModEnv(t, func(c *config.Config) { c.Purge = config.PurgeDelete })
	const secret = "zzpuesto"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo"}})
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"limpio"}}), 303)
	found := comentarioID.FindStringSubmatch(body(m.other.get(t, "/equipo/jig/issues/1")))
	if found == nil {
		t.Fatal("el issue no muestra el comentario")
	}
	com := "/equipo/jig/comentarios/" + found[1]
	expect(t, m.owner.cpost(t, com+"/editar", url.Values{"body": {secret}}), 303)
	expect(t, m.owner.cpost(t, com+"/editar", url.Values{"body": {"otro"}}), 303)
	forms := versionForm.FindAllStringSubmatch(body(m.owner.get(t, com+"/historial")), -1)
	if len(forms) != 2 {
		t.Fatalf("sin nada que guardar ofrece las dos versiones: %v", forms)
	}
	expect(t, m.owner.cpost(t, com+"/borrar", url.Values{}), 303)

	page := expect(t, m.owner.get(t, com+"/historial"), 200, "Este texto no se puede eliminar del todo por ahora")
	if strings.Contains(page, forms[1][1]) {
		t.Errorf("ofrece la versión con lo que escribió: %.900s", page)
	}
	const trash, purge = "/equipo/jig/ajustes/borrado", "/equipo/jig/ajustes/borrado/eliminar"
	if list := expect(t, m.owner.get(t, trash), 200, "Este texto no se puede eliminar del todo por ahora"); strings.Contains(list, purge) {
		t.Errorf("ofrece eliminar: %.900s", list)
	}
	m.owner.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
	expect(t, m.owner.cpost(t, forms[1][1], url.Values{"confirmar": {"si"}}), 303)
	expect(t, m.owner.cpost(t, purge, url.Values{"confirmar": {"si"}, "id": {found[1]}}), 303)
	expect(t, m.owner.cpost(t, purge, url.Values{"confirmar": {"si"}}), 303)
	if n := m.owner.cuenta(t, `SELECT count(*) FROM conv_comments WHERE id = $1 AND purged_at IS NULL`, found[1]); n != 1 {
		t.Fatal("eliminó la fila")
	}
	if n := m.owner.cuenta(t, `SELECT count(*) FROM conv_revisions WHERE comment_id = $1 AND body = $2`, found[1], secret); n != 1 {
		t.Fatalf("la versión sigue: %d", n)
	}
}

// La copia que dejó un traslado no ofrece «eliminar» si lo que el servidor mira está en el original: un reporte, o algo oculto
// donde quien mira escribió.
func TestAjustesBorradoNoOfreceLoQueRechazaEnUnaCopia(t *testing.T) {
	m := newModEnv(t, func(c *config.Config) { c.Purge = config.PurgeDelete })
	const trash, purge = "/equipo/jig/ajustes/borrado", "/equipo/jig/ajustes/borrado/eliminar"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo"}})
	seen := map[string]bool{}
	comment := func(text string) string {
		t.Helper()
		expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {text}}), 303)
		for _, f := range comentarioID.FindAllStringSubmatch(body(m.other.get(t, "/equipo/jig/issues/1")), -1) {
			if !seen[f[1]] {
				seen[f[1]] = true
				return f[1]
			}
		}
		t.Fatal("el issue no muestra el comentario")
		return ""
	}
	// Dos pares (original, copia), los cuatro borrados por quien los escribió y unidos como los deja un traslado.
	reported, reportedCopy := comment("uno"), comment("uno bis")
	wrote, wroteCopy := comment("dos"), comment("dos bis")
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+wrote+"/editar", url.Values{"body": {"zzpuesto"}}), 303)
	for _, id := range []string{reported, reportedCopy, wrote, wroteCopy} {
		expect(t, m.other.cpost(t, "/equipo/jig/comentarios/"+id+"/borrar", url.Values{}), 303)
	}
	m.owner.sql(t, `UPDATE conv_comments SET moved_to = $2 WHERE id = $1`, reported, reportedCopy)
	m.owner.sql(t, `UPDATE conv_comments SET moved_to = $2 WHERE id = $1`, wrote, wroteCopy)
	m.owner.sql(t, `INSERT INTO reports (target_kind, target_id, project_id, reason) SELECT 'comment', id::text, project_id, 'abuso' FROM conv_comments WHERE id = $1`, reported)
	m.owner.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, comment_id, kind, reason, by_name)
		SELECT project_id, subject_kind, subject_key, id, 'hidden', 'abuso', 'eva' FROM conv_comments WHERE id = $1`, wrote)

	page := expect(t, m.owner.get(t, trash), 200, "Guardados: 4", "reporte abierto")
	offers := func(id string) bool { return strings.Contains(page, `name="id" value="`+id+`"`) }
	for _, id := range []string{reported, reportedCopy, wrote, wroteCopy} {
		if offers(id) {
			t.Errorf("ofrece eliminar %s: %.1500s", id, page)
		}
	}
	m.owner.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
	for _, id := range []string{reportedCopy, wroteCopy} {
		expect(t, m.owner.cpost(t, purge, url.Values{"confirmar": {"si"}, "id": {id}}), 303)
		if n := m.owner.cuenta(t, `SELECT count(*) FROM conv_comments WHERE id = $1 AND purged_at IS NULL`, id); n != 1 {
			t.Fatalf("el servidor lo eliminó: %s", id)
		}
	}
}

// El título eliminado de un issue devuelve la cuota a quien pagó cada vez, como en las propuestas: el de apertura a quien lo
// abrió y cada cambio a quien lo puso.
func TestEliminarUnTituloDeIssueDevuelveLaCuotaAQuienLoPago(t *testing.T) {
	m := newModEnv(t)
	dora := segundaPersona(t, m)
	const opening, ours = "zzpagado-al-abrir-por-beto", "zzpagado-por-ana"
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {opening}, "body": {"cuerpo"}})
	expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/titulo", url.Values{"titulo": {ours}}), 303)
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/titulo", url.Values{"titulo": {"limpio"}}), 303)
	used := func() (bytes, outside int64) {
		t.Helper()
		if err := m.pool(t).QueryRow(context.Background(), `SELECT bytes, outside_bytes FROM project_text WHERE project_id = $1`, m.proj.ID).Scan(&bytes, &outside); err != nil {
			t.Fatal(err)
		}
		return bytes, outside
	}
	// El issue es de beto: ana pide y dora confirma.
	purge := func(event, field string) (bytes, outside int64) {
		t.Helper()
		beforeBytes, beforeOutside := used()
		form := url.Values{"cambio": {event}, "campo": {field}, "confirmar": {"si"}}
		expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/titulos/borrar", form), 303)
		expect(t, dora.cpost(t, "/equipo/jig/issues/1/titulos/borrar", form), 303)
		afterBytes, afterOutside := used()
		return beforeBytes - afterBytes, beforeOutside - afterOutside
	}
	set := renameEvent(t, m, ours)
	if bytes, outside := purge(set, "from"); bytes != int64(len(opening)) || outside != int64(len(opening)) {
		t.Errorf("el de apertura, de beto: %d, de fuera %d", bytes, outside)
	}
	if bytes, outside := purge(set, "to"); bytes != int64(len(ours)) || outside != 0 {
		t.Errorf("el que pagó ana: %d, de fuera %d", bytes, outside)
	}
}
