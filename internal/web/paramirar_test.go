package web_test

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

type bandeja struct {
	e   *env
	ctx context.Context
	u   store.User
	p   store.Project
	p2  store.Project
}

func newBandeja(t *testing.T) *bandeja {
	t.Helper()
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	u, _ := e.q.GetUserByHandle(ctx, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	p2, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	return &bandeja{e: e, ctx: ctx, u: u, p: p, p2: p2}
}

func (b *bandeja) add(t *testing.T, p store.Project, kind, title string) store.Notification {
	t.Helper()
	n, err := b.e.q.InsertNotification(b.ctx, store.InsertNotificationParams{UserID: b.u.ID, ProjectID: &p.ID, Kind: kind, Urgency: "inmediata", Subject: title, Title: title, Href: "/equipo/" + p.Slug, Detail: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func key(n store.Notification) string { return "a" + strconv.FormatInt(n.ID, 10) }

func (b *bandeja) page(t *testing.T, query string) string {
	t.Helper()
	return body(b.e.get(t, "/para-mirar"+query))
}

func (b *bandeja) badge(t *testing.T) int64 {
	t.Helper()
	n, _ := b.e.q.CountOpenNotifications(b.ctx, b.u.ID)
	return n
}

func TestInboxFiltersByTypeAndProjectKeepTheURLAndShowCounters(t *testing.T) {
	b := newBandeja(t)
	b.add(t, b.p, "aprobacion", "A3 espera aprobación")
	b.add(t, b.p, "incidente", "Incidente abierto en jig")
	b.add(t, b.p2, "aprobacion", "A9 espera aprobación en acuario")
	b.add(t, b.p2, "parado", "robot lleva más de 2 h sin actividad en jig-01")

	all := b.page(t, "")
	for _, want := range []string{"A3 espera aprobación", "Incidente abierto en jig", "A9 espera", "robot lleva", "Aprobaciones", "Parados", "Todos los proyectos", "Agente parado", "equipo/jig", "equipo/acuario"} {
		if !strings.Contains(all, want) {
			t.Errorf("sin filtros falta %q", want)
		}
	}
	if !strings.Contains(all, `href="/para-mirar?tipo=aprobacion"`) {
		t.Error("las pestañas llevan el tipo en la URL")
	}
	tipo := b.page(t, "?tipo=aprobacion")
	if !strings.Contains(tipo, "A3 espera aprobación") || !strings.Contains(tipo, "A9 espera") || strings.Contains(tipo, "Incidente abierto en jig") || strings.Contains(tipo, "robot lleva") {
		t.Errorf("?tipo=aprobacion solo deja las aprobaciones")
	}
	proy := b.page(t, "?tipo=aprobacion&proyecto=equipo%2Facuario")
	if strings.Contains(proy, "A3 espera aprobación") || !strings.Contains(proy, "A9 espera") {
		t.Errorf("?proyecto=equipo/acuario deja solo lo de ese proyecto")
	}
	if !strings.Contains(proy, `href="/para-mirar?proyecto=equipo%2Facuario&amp;tipo=parado"`) && !strings.Contains(proy, `href="/para-mirar?proyecto=equipo%2Facuario&tipo=parado"`) {
		t.Error("cambiar de pestaña conserva el proyecto")
	}
	if !strings.Contains(proy, `name="tipo" value="aprobacion"`) || !strings.Contains(proy, `name="proyecto" value="equipo/acuario"`) {
		t.Error("las acciones de la vista previa llevan los filtros para volver a la misma lista")
	}
	if !strings.Contains(proy, "Marcar lo mostrado como hecho") {
		t.Error("con filtro, el botón dice que cierra solo lo mostrado")
	}
	if !strings.Contains(proy, "/para-mirar/vivo?") || !strings.Contains(proy, "proyecto=equipo%2Facuario") || !strings.Contains(proy[strings.Index(proy, "/para-mirar/vivo?"):][:120], "tipo=aprobacion") {
		t.Errorf("el sondeo conserva los filtros")
	}
	if none := b.page(t, "?tipo=reversion"); !strings.Contains(none, "Nada con estos filtros") {
		t.Error("un filtro sin resultados lo dice y ofrece quitarlo")
	}
	// Valores desconocidos se ignoran: no rompen ni filtran.
	if odd := b.page(t, "?tipo=x%22%3E&proyecto=nada"); !strings.Contains(odd, "A3 espera aprobación") {
		t.Error("filtros inválidos se ignoran")
	}
	// «Marcar lo mostrado» cierra solo el filtro.
	if w := post(t, b.e, "/para-mirar/todo-hecho", "tipo=aprobacion&proyecto=equipo/acuario"); w.Code != 303 || w.Header().Get("Location") != "/para-mirar?proyecto=equipo%2Facuario&tipo=aprobacion" {
		t.Fatalf("todo-hecho: %d %q", w.Code, w.Header().Get("Location"))
	}
	open, _ := b.e.q.ListInbox(b.ctx, store.ListInboxParams{UserID: b.u.ID, MaxFilas: 50})
	if len(open) != 3 {
		t.Errorf("solo se cerró la aprobación de acuario; quedan 3: %d", len(open))
	}
	for _, r := range open {
		if strings.HasPrefix(r.Title, "A9") {
			t.Error("la aprobación de acuario debía cerrarse")
		}
	}
}

func TestInboxSnoozeHidesFromListAndCounterUntilItReturns(t *testing.T) {
	b := newBandeja(t)
	keep := b.add(t, b.p, "incidente", "Incidente que sigue aquí")
	n := b.add(t, b.p, "aprobacion", "A3 espera aprobación")
	if b.badge(t) != 2 {
		t.Fatal("dos avisos nuevos")
	}
	if w := post(t, b.e, "/para-mirar/"+key(n)+"/posponer", "hasta=manana&tipo=aprobacion"); w.Code != 303 || w.Header().Get("Location") != "/para-mirar?tipo=aprobacion" {
		t.Fatalf("posponer: %d %q", w.Code, w.Header().Get("Location"))
	}
	if b.badge(t) != 1 {
		t.Errorf("lo pospuesto no cuenta en el contador: %d", b.badge(t))
	}
	page := b.page(t, "?n=-")
	i := strings.Index(page, "Pospuestos")
	if i < 0 || !strings.Contains(page[i:], "A3 espera aprobación") || !strings.Contains(page[i:], "Vuelve mañana 09:00") {
		t.Error("lo pospuesto aparece en la sección «Pospuestos» con su hora")
	}
	if strings.Contains(page[:i], "A3 espera aprobación") {
		t.Error("lo pospuesto sale de la lista de pendientes")
	}
	if !strings.Contains(page, "Incidente que sigue aquí") {
		t.Error("lo demás sigue en la lista")
	}
	// Una opción inventada no pospone nada.
	if w := post(t, b.e, "/para-mirar/"+key(keep)+"/posponer", "hasta=nunca"); w.Code != 303 || b.badge(t) != 1 {
		t.Error("la opción desconocida se ignora")
	}
	// Cumplida la hora, vuelve solo a la lista y al contador.
	past := pgtype.Timestamptz{Time: time.Now().Add(-time.Minute), Valid: true}
	if err := b.e.q.SnoozeNotification(b.ctx, store.SnoozeNotificationParams{ID: n.ID, UserID: b.u.ID, Until: past}); err != nil {
		t.Fatal(err)
	}
	page = b.page(t, "?n=-")
	if strings.Contains(page, "Pospuestos") || !strings.Contains(page, "A3 espera aprobación") || b.badge(t) != 2 {
		t.Error("al cumplirse la hora el aviso vuelve solo")
	}
	// «Volver ahora» lo devuelve antes de tiempo.
	if err := b.e.q.SnoozeNotification(b.ctx, store.SnoozeNotificationParams{ID: n.ID, UserID: b.u.ID, Until: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.page(t, "?n="+key(n)), "Volver ahora") {
		t.Error("un aviso pospuesto ofrece «Volver ahora»")
	}
	post(t, b.e, "/para-mirar/"+key(n)+"/despertar", "")
	if b.badge(t) != 2 || strings.Contains(b.page(t, "?n=-"), "Pospuestos") {
		t.Error("«Volver ahora» lo devuelve")
	}
}

func TestInboxSaveSurvivesMarkAllDoneAndUnreadSticks(t *testing.T) {
	b := newBandeja(t)
	saved := b.add(t, b.p, "incidente", "Incidente guardado")
	plain := b.add(t, b.p, "aprobacion", "A3 espera aprobación")
	if w := post(t, b.e, "/para-mirar/"+key(saved)+"/guardar", "guardar=1"); w.Code != 303 || w.Header().Get("Location") != "/para-mirar?n="+key(saved) {
		t.Fatalf("guardar: %d %q", w.Code, w.Header().Get("Location"))
	}
	if page := b.page(t, "?n="+key(saved)); !strings.Contains(page, "Guardado") || !strings.Contains(page, `aria-pressed="true"`) {
		t.Error("lo guardado se marca con icono y texto")
	}
	if w := post(t, b.e, "/para-mirar/todo-hecho", ""); w.Code != 303 {
		t.Fatalf("todo-hecho: %d", w.Code)
	}
	page := b.page(t, "")
	if !strings.Contains(page, "Incidente guardado") || strings.Contains(page, "A3 espera aprobación") {
		t.Error("«Marcar todo como hecho» cierra lo suelto y deja lo guardado")
	}
	if g := b.page(t, "?tipo=guardados"); !strings.Contains(g, "Incidente guardado") || !strings.Contains(g, "Guardados") {
		t.Error("la pestaña Guardados lista lo guardado")
	}
	// Soltar lo guardado: ahora sí se cierra con «todo».
	post(t, b.e, "/para-mirar/"+key(saved)+"/guardar", "guardar=0")
	post(t, b.e, "/para-mirar/todo-hecho", "")
	if !strings.Contains(b.page(t, ""), "No hay nada que mirar") {
		t.Error("sin guardar, se cierra")
	}
	// No leído sobre un aviso hecho: vuelve, y la lista no lo ve de nuevo al instante.
	if w := post(t, b.e, "/para-mirar/"+key(plain)+"/no-leido", ""); w.Code != 303 || w.Header().Get("Location") != "/para-mirar?n=-" {
		t.Fatalf("no-leido: %d %q", w.Code, w.Header().Get("Location"))
	}
	if b.badge(t) != 1 {
		t.Errorf("«no leído» devuelve el aviso al contador: %d", b.badge(t))
	}
	page = b.page(t, "?n=-")
	if !strings.Contains(page, "A3 espera aprobación") || !strings.Contains(page, "Marcado como no leído") || b.badge(t) != 1 {
		t.Error("tras «no leído» la lista no abre el aviso (seguiría contando)")
	}
	if !strings.Contains(page, "n=-") {
		t.Error("el sondeo conserva «sin selección»")
	}
	// Abrir el aviso lo vuelve a ver, y entonces ofrece «No leído».
	if page := body(b.e.clickGet(t, "/para-mirar?n="+key(plain))); !strings.Contains(page, "No leído") || b.badge(t) != 0 {
		t.Error("abrirlo lo marca visto y ofrece «No leído»")
	}
}

func TestInboxMentionsFromTheConversationGetTheSameActions(t *testing.T) {
	b := newBandeja(t)
	for _, from := range []string{"bea", "carmen"} {
		if err := b.e.q.InsertNotice(b.ctx, store.InsertNoticeParams{RecipientUserID: &b.u.ID, ProjectID: b.p.ID, Kind: "mention", SubjectKind: "land", SubjectKey: "5", FromName: from, Excerpt: "mira esto"}); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := b.e.q.ListNoticesForUser(b.ctx, store.ListNoticesForUserParams{RecipientUserID: &b.u.ID, Limit: 10})
	if len(rows) != 2 {
		t.Fatal("dos menciones")
	}
	mk := func(i int) string { return "m" + rows[i].ID.String() }
	count := func() int64 { return dbtest.SinLeer(t, b.e.q, b.u.ID) }
	if page := b.page(t, "?tipo=mencion"); !strings.Contains(page, "Menciones") || !strings.Contains(page, "te mencionó en el cambio @5") {
		t.Error("las menciones de la conversación filtran como «Menciones»")
	}
	post(t, b.e, "/para-mirar/"+mk(0)+"/posponer", "hasta=1h")
	if count() != 1 {
		t.Errorf("la mención pospuesta no cuenta: %d", count())
	}
	post(t, b.e, "/para-mirar/"+mk(1)+"/guardar", "guardar=1")
	post(t, b.e, "/para-mirar/todo-hecho", "")
	if count() != 1 {
		t.Errorf("«todo hecho» deja la guardada: %d", count())
	}
	// «Hecho» cierra solo esa mención, no todas.
	post(t, b.e, "/para-mirar/"+mk(1)+"/guardar", "guardar=0")
	post(t, b.e, "/para-mirar/"+mk(1)+"/hecho", "")
	if count() != 0 {
		t.Errorf("la mención hecha se cierra (la otra está pospuesta): %d", count())
	}
	rows, _ = b.e.q.ListNoticesForUser(b.ctx, store.ListNoticesForUserParams{RecipientUserID: &b.u.ID, Limit: 10})
	unread := 0
	for _, r := range rows {
		if !r.ReadAt.Valid {
			unread++
		}
	}
	if unread != 1 {
		t.Errorf("solo se cerró una mención: %d sin leer", unread)
	}
}

// Una mención en una discusión o una propuesta lleva a esa página (no a la portada del proyecto), con el ancla del comentario.
func TestInboxMentionLinksToItsSubject(t *testing.T) {
	b := newBandeja(t)
	for _, c := range []struct{ kind, key, href string }{
		{"discussion", "3", `href="/equipo/jig/discusiones/3"`},
		{"proposal", "7", `href="/equipo/jig/propuestas/7"`},
		{"issue", "12", `href="/equipo/jig/issues/12"`},
		{"land", "5", `href="/equipo/jig/cambio/5"`},
	} {
		if err := b.e.q.InsertNotice(b.ctx, store.InsertNoticeParams{RecipientUserID: &b.u.ID, ProjectID: b.p.ID, Kind: "mention", SubjectKind: c.kind, SubjectKey: c.key, FromName: "bea", Excerpt: "mira " + c.kind}); err != nil {
			t.Fatal(err)
		}
		rows, _ := b.e.q.ListNoticesForUser(b.ctx, store.ListNoticesForUserParams{RecipientUserID: &b.u.ID, Limit: 1})
		if len(rows) != 1 {
			t.Fatal("falta la mención")
		}
		if page := b.page(t, "?n=m"+rows[0].ID.String()); !strings.Contains(page, c.href) {
			t.Errorf("la mención de %s debe llevar a su asunto (%s)", c.kind, c.href)
		}
	}
}

func TestAvisosSettingsSaveEmailKindSwitches(t *testing.T) {
	b := newBandeja(t)
	page := body(b.e.get(t, "/ajustes/avisos"))
	for _, want := range []string{"Lo que va dirigido a ti", "Operación de tus proyectos", "Agentes parados", "Aprobaciones pendientes", `name="correo_parado" checked`} {
		if !strings.Contains(page, want) {
			t.Errorf("ajustes de avisos: falta %q", want)
		}
	}
	form := url.Values{"email": {"ana@ejemplo.test"}, "inmediato": {"on"}, "resumen": {"dia"}, "correo_aprobacion": {"on"}, "correo_incidente": {"on"}}
	if w := b.e.postForm(t, "/ajustes/avisos", form); w.Code != 303 {
		t.Fatalf("guardar: %d", w.Code)
	}
	pr, err := b.e.q.GetPrefs(b.ctx, b.u.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(pr.EmailOffKinds, ",")
	if strings.Contains(got, "aprobacion") || strings.Contains(got, "incidente") || !strings.Contains(got, "parado") || !strings.Contains(got, "reversion") {
		t.Errorf("los tipos sin marcar quedan apagados: %q", got)
	}
	page = body(b.e.get(t, "/ajustes/avisos"))
	if !strings.Contains(page, `name="correo_aprobacion" checked`) || strings.Contains(page, `name="correo_parado" checked`) {
		t.Error("la pantalla muestra lo guardado")
	}
}

// Un enlace a la bandeja no da ningún aviso por visto; abrirlo con un clic dentro de jighub, sí.
func TestParaMirarUnEnlaceNoMarcaVisto(t *testing.T) {
	b := newBandeja(t)
	n := b.add(t, b.p, "incidente", "Incidente abierto en jig")
	state := func() string {
		rows, err := b.e.q.ListInbox(b.ctx, store.ListInboxParams{UserID: b.u.ID, MaxFilas: 10})
		if err != nil || len(rows) != 1 {
			t.Fatalf("bandeja: %d filas, %v", len(rows), err)
		}
		return rows[0].State
	}
	b.page(t, "")
	b.page(t, "?n="+key(n))
	b.e.clickGet(t, "/para-mirar") // entrar en la bandeja no es abrir un aviso
	if got := state(); got != "nueva" {
		t.Fatalf("sin clic en el aviso queda %q, quiero nueva", got)
	}
	b.e.clickGet(t, "/para-mirar?n="+key(n))
	if got := state(); got != "vista" {
		t.Errorf("tras abrirlo queda %q, quiero vista", got)
	}
}
