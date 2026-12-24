package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

const origin = "http://localhost:8080"

func (e *env) cpost(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) api(t *testing.T, path, token string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

var tokenRe = regexp.MustCompile(`jh_(?:pat|agt)_[0-9A-Za-z]{40}`)

// setOrgPrivate cambia el ajuste de una organización ya creada.
func setOrgPrivate(t *testing.T, e *env, slug string, private bool) {
	t.Helper()
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetOrgPrivate(ctx, store.SetOrgPrivateParams{ID: org.ID, Private: private}); err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, w *httptest.ResponseRecorder, code int, contains ...string) string {
	t.Helper()
	b := body(w)
	if w.Code != code {
		t.Fatalf("código %d (se esperaba %d): %.300s", w.Code, code, b)
	}
	for _, c := range contains {
		if !strings.Contains(b, c) {
			t.Errorf("la respuesta debería contener %q: %.400s", c, b)
		}
	}
	return b
}

func TestPantallasDeCuentas(t *testing.T) {
	e := newEnv(t)
	// Sin sesión, los ajustes mandan a entrar.
	for _, p := range []string{"/ajustes/perfil", "/ajustes/seguridad", "/ajustes/tokens", "/ajustes/agentes", "/orgs"} {
		if w := e.get(t, p); w.Code != http.StatusSeeOther {
			t.Errorf("%s sin sesión: %d", p, w.Code)
		}
	}
	// Los miembros de una organización no son un ajuste propio: sin sesión, los de una privada responden como una que no existe.
	setOrgPrivate(t, e, "equipo", true)
	hidden, missing := e.get(t, "/orgs/equipo/miembros"), e.get(t, "/orgs/qx-nada/miembros")
	names := strings.NewReplacer("equipo", "qx-nada")
	if hidden.Code != http.StatusNotFound || missing.Code != http.StatusNotFound ||
		names.Replace(pageNonce.ReplaceAllString(body(hidden), "")) != names.Replace(pageNonce.ReplaceAllString(body(missing), "")) {
		t.Errorf("miembros sin sesión: %d; lo inexistente: %d", hidden.Code, missing.Code)
	}
	setOrgPrivate(t, e, "equipo", false)
	e.login(t)
	pages := map[string][]string{
		"/ajustes/perfil":            {"Ajustes de la cuenta", "Guardar"},
		"/ajustes/seguridad":         {"Passkeys", "GitHub y Google", "data-passkey=\"agregar\""},
		"/ajustes/tokens":            {"Tokens de acceso", "Crear token", "Leer código e historia"},
		"/ajustes/agentes":           {"Crear un agente", "Responsable"},
		"/orgs":                      {"Equipo", "Dueño"},
		"/orgs/equipo":               {"Proyectos"},
		"/orgs/equipo/proyectos":     {"jig", "Privado"},
		"/orgs/equipo/miembros":      {"Ana", "Invitar por enlace"},
		"/orgs/equipo/equipos":       {"Crear un equipo"},
		"/orgs/equipo/agentes":       {"Agentes de Equipo"},
		"/orgs/equipo/auditoria":     {"solo escritura"},
		"/equipo/jig/ajustes":        {"Ajustes de jig", "Visibilidad"},
		"/equipo/jig/ajustes/acceso": {"Con acceso directo", "Dar acceso a una cuenta"},
	}
	for path, want := range pages {
		w := e.get(t, path)
		if w.Code == http.StatusSeeOther && path == "/orgs/equipo" {
			w = e.get(t, "/orgs/equipo/proyectos")
		}
		expect(t, w, 200, want...)
	}
	if w := e.get(t, "/orgs/no-existe/miembros"); w.Code != 404 {
		t.Errorf("organización inexistente: %d", w.Code)
	}
}

func TestTokenPorLaWebYUsoEnLaAPI(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read", "org.read", "user.read"}, "alcance": {"todos"}})
	b := expect(t, w, 200, "Token «CLI»", "no se vuelve a mostrar")
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("la página con el secreto no se guarda: Cache-Control=%q", cc)
	}
	tok := tokenRe.FindString(b)
	if tok == "" {
		t.Fatalf("no apareció el token en la página: %.500s", b)
	}
	code, obj := e.api(t, "/api/v1/user", tok)
	if code != 200 || obj["handle"] != "ana" {
		t.Fatalf("/api/v1/user con el token nuevo: %d %v", code, obj)
	}
	code, obj = e.api(t, "/api/v1/projects/equipo/jig", tok)
	if code != 200 || obj["visibility"] != "private" {
		t.Fatalf("proyecto por la API: %d %v", code, obj)
	}
	// Una segunda visita a la lista no muestra el secreto, solo su prefijo.
	list := body(e.get(t, "/ajustes/tokens"))
	if strings.Contains(list, tok) || !strings.Contains(list, tok[:11]) {
		t.Fatalf("la lista no debe repetir el secreto: %.400s", list)
	}
	// Revocar desde la web lo deja sin efecto en la API.
	rows, _ := e.q.ListTokensOfUser(context.Background(), mustUser(t, e, "ana").ID)
	if len(rows) != 1 {
		t.Fatalf("un token vigente: %d", len(rows))
	}
	expect(t, e.cpost(t, "/ajustes/tokens/"+rows[0].ID.String()+"/revocar", nil), http.StatusSeeOther)
	if code, _ := e.api(t, "/api/v1/user", tok); code != 401 {
		t.Fatalf("token revocado: %d", code)
	}
	// Sin permiso marcado, no se crea (vuelve con un aviso).
	w = e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"vacío"}, "dias": {"30"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("token sin permisos: %d", w.Code)
	}
}

func mustUser(t *testing.T, e *env, handle string) store.User {
	t.Helper()
	u, err := e.q.GetUserByHandle(context.Background(), handle)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAgenteDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"claude-ana"}, "nombre": {"Claude de Ana"}, "bio": {"revisa"}, "responsable": {"yo"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/ajustes/agentes/claude-ana" {
		t.Fatalf("crear agente: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.get(t, "/ajustes/agentes/claude-ana"), 200, "Claude de Ana", "Responsable:", ">Tú</a>", "Crear un token para el agente")
	b := expect(t, e.cpost(t, "/ajustes/agentes/claude-ana/tokens", url.Values{"nombre": {"bot"}, "dias": {"7"}, "permiso": {"project.read"}, "alcance": {"todos"}}), 200, "Token «bot»")
	tok := tokenRe.FindString(b)
	if !strings.HasPrefix(tok, "jh_agt_") {
		t.Fatalf("token de agente: %q", tok)
	}
	code, obj := e.api(t, "/api/v1/user", tok)
	if code == 200 {
		t.Fatalf("sin user.read no se lee /user: %v", obj)
	}
	// Un agente de otra persona no se ve.
	ctx := context.Background()
	other, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	bid := other.ID
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ajeno", DisplayName: "Ajeno", ResponsibleUserID: &bid}); err != nil {
		t.Fatal(err)
	}
	if w := e.get(t, "/ajustes/agentes/ajeno"); w.Code != 404 {
		t.Fatalf("agente ajeno: %d", w.Code)
	}
	// Desactivar y reactivar.
	expect(t, e.cpost(t, "/ajustes/agentes/claude-ana/estado", url.Values{"estado": {"desactivar"}}), http.StatusSeeOther)
	if code, _ := e.api(t, "/api/v1/projects", tok); code != 401 {
		t.Fatalf("agente desactivado: %d", code)
	}
}

func TestOrganizacionDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, nil, bus), bus, nil) // el aviso de «te añadieron» pasa por el hub
	ctx := context.Background()
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	expect(t, e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"@beto"}, "rol": {"contributor"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/orgs/equipo/miembros"), 200, "Beto", "Contribuidor")
	admin := e.cookie
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, "/para-mirar"), 200, "Te añadieron a la organización @equipo", "te dio el rol de Contribuidor")
	if b := expect(t, e.get(t, "/orgs/equipo/equipos"), 200, "Los crea quien mantiene la organización"); strings.Contains(b, "Crea uno para dar acceso") {
		t.Error("quien no puede crear equipos no lee «Crea uno»")
	}
	e.cookie = admin
	// Equipo.
	w := e.cpost(t, "/orgs/equipo/equipos", url.Values{"slug": {"core"}, "nombre": {"Core"}})
	if w.Code != 303 || w.Header().Get("Location") != "/orgs/equipo/equipos/core" {
		t.Fatalf("crear equipo: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.cpost(t, "/orgs/equipo/equipos/core/miembros", url.Values{"usuario": {"beto"}}), 303)
	expect(t, e.get(t, "/orgs/equipo/equipos/core"), 200, "Beto", "Borrar equipo")
	// Acceso del equipo a un proyecto.
	team, _ := e.q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: mustOrg(t, e).ID, Slug: "core"})
	expect(t, e.cpost(t, "/equipo/jig/ajustes/acceso/equipo", url.Values{"equipo": {team.ID.String()}, "rol": {"maintainer"}}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/acceso"), 200, "Core", "Mantenedor")
	// Visibilidad pública: un anónimo ya lee el proyecto.
	if w := e.anon(t, "/equipo/jig/"); w.Code == 200 {
		t.Fatal("privado: un anónimo no lo lee")
	}
	expect(t, e.cpost(t, "/equipo/jig/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 303)
	if w := e.anon(t, "/equipo/jig/"); w.Code != 200 {
		t.Fatalf("público: un anónimo lo lee: %d", w.Code)
	}
	// Invitación: el enlace sale una sola vez y la página pública la describe.
	w = e.cpost(t, "/orgs/equipo/invitaciones", url.Values{"rol": {"reader"}, "nota": {"para Carla"}})
	b := expect(t, w, 200, "invitación")
	link := regexp.MustCompile(`http://localhost:8080/invitacion/jh_inv_[0-9A-Za-z]{32}`).FindString(b)
	if link == "" {
		t.Fatalf("falta el enlace de invitación: %.400s", b)
	}
	// Esta instalación no tiene el registro abierto y Ana es dueña, no administradora: la invitación solo sirve a una cuenta que ya exista.
	closed := expect(t, e.anon(t, strings.TrimPrefix(link, origin)), 200, "Te invitaron a Equipo", "Lector", "para Carla",
		"esta invitación solo sirve para una cuenta que ya exista")
	if strings.Contains(closed, "Crear cuenta con passkey") {
		t.Error("la invitación de quien no administra no da de alta con el registro cerrado")
	}
	// La invitación de la administración de la instalación sí da de alta.
	if err := e.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: mustUser(t, e, "ana").ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	// Lo que cada enlace puede hacer queda fijado al crearlo: el de antes sigue sin dar de alta.
	if old := expect(t, e.anon(t, strings.TrimPrefix(link, origin)), 200, "Te invitaron a Equipo"); strings.Contains(old, "Crear cuenta con passkey") {
		t.Error("un enlace creado sin administrar la instalación no pasa a dar de alta")
	}
	b = expect(t, e.cpost(t, "/orgs/equipo/invitaciones", url.Values{"rol": {"reader"}, "nota": {"para Dora"}}), 200, "invitación")
	link = regexp.MustCompile(`http://localhost:8080/invitacion/jh_inv_[0-9A-Za-z]{32}`).FindString(b)
	if link == "" {
		t.Fatalf("falta el segundo enlace de invitación: %.400s", b)
	}
	expect(t, e.anon(t, strings.TrimPrefix(link, origin)), 200, "Te invitaron a Equipo", "Lector", "para Dora", "Crear cuenta con passkey")
	// Un dueño no puede dejar la organización sin dueño; un lector no gestiona.
	_ = beto
	e2 := *e
	e2.cookie = e.loginAs(t, "beto")
	if w := e2.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"ana"}, "rol": {"reader"}}); w.Code != 303 {
		t.Fatalf("un contribuidor recibe un aviso, no una página rota: %d", w.Code)
	}
	if w := e2.get(t, "/orgs/equipo/auditoria"); w.Code != 403 {
		t.Fatalf("la auditoría es de dueños: %d", w.Code)
	}
	if w := e2.get(t, "/equipo/jig/ajustes"); w.Code != 200 {
		t.Fatalf("el equipo de Beto lo hizo mantenedor del proyecto: %d", w.Code)
	}
	// La auditoría de Ana recoge todo lo anterior.
	b = expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "Añadió un miembro", "Creó un equipo", "Cambió la visibilidad", "Creó una invitación")
	if strings.Contains(b, "jh_inv_") {
		t.Error("la auditoría no debe llevar secretos")
	}
}

func (e *env) anon(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) loginAs(t *testing.T, handle string) *http.Cookie {
	t.Helper()
	u := mustUser(t, e, handle)
	// Como quien acaba de confirmar quién es: las pruebas de la confirmación usan sesionSinConfirmar (confirmar_test.go).
	tok, err := e.service.NewSession(context.Background(), u.ID, auth.Client{UserAgent: "prueba", Proof: auth.ProofRecovery})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "jighub_sesion", Value: tok}
}

func mustOrg(t *testing.T, e *env) store.Organization {
	t.Helper()
	o, err := e.q.GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestOrigenYEndpointsConSecreto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	// Un POST sin origen (CSRF) se rechaza en las pantallas.
	r := httptest.NewRequest(http.MethodPost, origin+"/ajustes/perfil", strings.NewReader("display_name=X"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST sin origen: %d", w.Code)
	}
	// El endpoint de tokens no depende de cookies ni de origen: responde con su propio error.
	r = httptest.NewRequest(http.MethodPost, origin+"/oauth/token", strings.NewReader("grant_type=x"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "unsupported_grant_type") {
		t.Fatalf("/oauth/token: %d %s", w.Code, w.Body.String())
	}
	for _, p := range []string{"/.well-known/jwks.json", "/.well-known/oauth-authorization-server"} {
		if w := e.anon(t, p); w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "json") {
			t.Fatalf("%s: %d", p, w.Code)
		}
	}
	// Perfil guardado con origen correcto.
	expect(t, e.cpost(t, "/ajustes/perfil", url.Values{"display_name": {"Ana Pérez"}, "bio": {"hola"}}), 303)
	expect(t, e.get(t, "/ajustes/perfil"), 200, "Ana Pérez")
}

func TestEntradaSocialEnElServidor(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(),
		GitHub: config.OAuthApp{ClientID: "cid", ClientSecret: "sec"}, Signup: "invite", JigdAudiences: []string{"jigd"}}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	serve := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// Con una instalación vacía /entrar manda al registro; creamos un usuario para ver la pantalla de entrada.
	q := store.New(pool)
	if _, err := q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ana", DisplayName: "Ana"}); err != nil {
		t.Fatal(err)
	}
	expect(t, serve("/entrar"), 200, "Entrar con GitHub")
	if w := serve("/entrar/google"); w.Code != 404 {
		t.Fatalf("Google no está configurado: %d", w.Code)
	}
	// Un enlace solo enseña el botón: no empieza la ceremonia.
	ask := serve("/entrar/github")
	expect(t, ask, 200, `action="/entrar/github"`, "Seguir con GitHub")
	for _, c := range ask.Result().Cookies() {
		if c.Name == "jighub_ceremonia" {
			t.Fatal("un GET no puede empezar la ceremonia")
		}
	}
	start := httptest.NewRequest(http.MethodPost, origin+"/invitacion/jh_inv_x/con/github", nil)
	start.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	start.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, start)
	loc := strings.TrimPrefix(w.Header().Get("Refresh"), "0;url=")
	if w.Code != 200 || !strings.HasPrefix(loc, "https://github.com/login/oauth/authorize?") {
		t.Fatalf("empezar con GitHub: %d %s", w.Code, loc)
	}
	u, _ := url.Parse(loc)
	qs := u.Query()
	if qs.Get("state") == "" || qs.Get("code_challenge_method") != "S256" || qs.Get("redirect_uri") != origin+"/entrar/github/retorno" || qs.Get("client_id") != "cid" {
		t.Fatalf("parámetros de autorización: %v", qs)
	}
	var cer *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_ceremonia" {
			cer = c
		}
	}
	if cer == nil || !cer.HttpOnly {
		t.Fatal("la ceremonia viaja en una cookie HttpOnly")
	}
	// Retorno con un state ajeno: se rechaza y no se abre sesión.
	back := serve("/entrar/github/retorno?code=abc&state=otro", cer)
	if back.Code != 303 || back.Header().Get("Location") != "/entrar" {
		t.Fatalf("retorno con state ajeno: %d %s", back.Code, back.Header().Get("Location"))
	}
	for _, c := range back.Result().Cookies() {
		if c.Name == "jighub_sesion" && c.Value != "" {
			t.Fatal("no debe abrirse sesión")
		}
	}
	// Sin la cookie de la ceremonia (alguien pega el enlace de retorno en otro navegador) tampoco.
	if back := serve("/entrar/github/retorno?code=abc&state=" + qs.Get("state")); back.Code != 303 || back.Header().Get("Location") != "/entrar" {
		t.Fatalf("retorno sin cookie: %d", back.Code)
	}
}

// La visibilidad es una sola: cambiarla en los ajustes del proyecto la aplica también en jig (project_access).
func TestVisibilidadSeSincronizaConJig(t *testing.T) {
	accessMu.Lock()
	publicIn = map[string]bool{}
	accessMu.Unlock()
	pub := func() bool { accessMu.Lock(); defer accessMu.Unlock(); return publicIn["jig"] }
	e := newEnv(t)
	e.login(t)
	if pub() {
		t.Fatal("jig empieza privado")
	}
	expect(t, e.cpost(t, "/equipo/jig/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 303)
	if !pub() {
		t.Fatal("público en jighub es público en jig")
	}
	expect(t, e.cpost(t, "/equipo/jig/ajustes/visibilidad", url.Values{"visibilidad": {"internal"}}), 303)
	if pub() {
		t.Fatal("interno en jighub es privado en jig")
	}
	expect(t, e.cpost(t, "/equipo/jig/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/visibilidad", url.Values{"visibilidad": {"private"}}), 303)
	if pub() {
		t.Fatal("privado en jighub es privado en jig")
	}
}

// Si jig difiere de jighub (un proyecto que ya era público en jig, o un fallo entre los dos pasos), el mantenimiento lo corrige.
func TestMantenimientoCorrigeLaVisibilidadEnJig(t *testing.T) {
	accessMu.Lock()
	publicIn = map[string]bool{"jig": true, "acuario": true}
	accessMu.Unlock()
	e := newEnv(t)
	e.login(t)
	if _, err := e.q.GetOrgBySlug(context.Background(), "equipo"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.srv.Maintain(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		accessMu.Lock()
		pub := publicIn["jig"]
		accessMu.Unlock()
		if !pub {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done
	accessMu.Lock()
	defer accessMu.Unlock()
	if publicIn["jig"] {
		t.Fatal("jighub dice privado: jig debe quedar privado")
	}
}
