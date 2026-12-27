// Package e2e prueba el recorrido completo de jighub de punta a punta con piezas reales: el servidor HTTP de jighub (el mismo cableado
// que cmd/jighub: web, vigilante de jigd, cola de trabajos), PostgreSQL de pruebas y un `jigd` real con hogar temporal propio,
// del lado del servidor y con un `jig runner`. Ver docs/PRUEBAS-E2E.md.
package e2e

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"jighub/internal/arranque"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

const (
	org     = "equipo"
	project = "e2e"
	// inicio marca la página de Inicio. Quien no tiene sesión también recibe un 200 en `/` (la galería), así que el código no basta.
	inicio = `class="pagina inicio"`
)

// stack es una instalación de jighub levantada en un puerto libre, apuntando al jigd de prueba.
type stack struct {
	base string // http://localhost:PUERTO
	addr string // 127.0.0.1:PUERTO
	// codigo es el que sale en el registro del servidor y pide la primera cuenta.
	codigo string
	auth   *auth.Service
}

// startJighub cablea lo mismo que cmd/jighub (web.New, Bootstrap, vigilante, cola River) sobre la base de pruebas y el jigd dado.
func startJighub(t *testing.T, jd *jigdEnv) *stack {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	pool := dbtest.Pool(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	base := "http://localhost:" + strconv.Itoa(port)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	cfg := config.Config{
		Mode: config.ModeSingle, Addr: ln.Addr().String(), BaseURL: base, JigdSocket: jd.Socket, DataDir: t.TempDir(),
		PollEvery: 300 * time.Millisecond, OrgSlug: org, OrgName: "Equipo", OrgPublic: true, SyncAll: true,
		SecretKey: base64.StdEncoding.EncodeToString(key), JigdAudiences: []string{"jigd"}, Signup: "invite",
	}
	jc := jigd.New(jd.Socket)
	q := store.New(pool)
	srv, err := web.New(ctx, cfg, pool, jc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	go srv.Maintain(ctx)
	hub := notify.New(q, notify.AuthzDirectory{Q: q, A: authz.New(q)}, nil)
	bus := live.NewBus()
	hub.SetSink(bus)
	mailCfg := notify.MailFromEnv(base)
	mailer := &notify.Mailer{Q: q, Cfg: mailCfg, Transport: mailCfg.SMTPSender()}
	watcher := &live.Watcher{Q: q, JD: jc, Hub: hub, Bus: bus, OrgSlug: cfg.OrgSlug, Fast: cfg.PollEvery}
	srv.SetVivo(hub, bus, watcher)
	srv.SetMail(mailCfg.Enabled())
	go watcher.Run(ctx)
	rc, err := jobs.New(pool, q, jc, jobs.WithMailer(mailer))
	if err != nil {
		t.Fatal(err)
	}
	srv.SetJobs(rc)
	if err := rc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() {
		cancel()
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = hs.Shutdown(sctx)
		_ = rc.Stop(sctx)
	})
	a, err := auth.New(pool, q, base, false)
	if err != nil {
		t.Fatal(err)
	}
	return &stack{base: base, addr: ln.Addr().String(), auth: a, codigo: arranque.CodigoRegistro(key)}
}

func has(t *testing.T, r resp, code int, subs ...string) {
	t.Helper()
	if r.Code != code {
		t.Fatalf("esperaba HTTP %d y llegó %d: %s", code, r.Code, clip(r.Body))
	}
	for _, s := range subs {
		if !strings.Contains(r.Body, s) {
			t.Fatalf("la respuesta no contiene %q: %s", s, clip(r.Body))
		}
	}
}

func clip(s string) string {
	if len(s) > 1500 {
		return s[:1500] + "…"
	}
	return s
}

// issueState dice si el issue n del proyecto está abierto o cerrado según las listas (`is:open` / `is:closed`) de la web.
func issueState(c *client, title string) string {
	for _, st := range []string{"open", "closed"} {
		r := c.get("/" + org + "/" + project + "/issues?q=" + url.QueryEscape("is:"+st))
		if r.Code == 200 && strings.Contains(r.Body, title) {
			return st
		}
	}
	return "ausente"
}

func TestJourney(t *testing.T) {
	t.Setenv("JIGHUB_METRICS_TOKEN", "token-de-prueba-e2e")

	jd := startJigd(t)
	// El proyecto existe en jigd antes de que arranque jighub, que lo registra al arrancar.
	// Su jig.toml enciende el verificador: pasa salvo que exista `flag` y el árbol contenga BAD (así se fabrica una reversión).
	jd.Create(project, map[string]string{
		"README.md": "# Proyecto e2e\n\nTexto de portada que viene del README del tronco.\n",
		"jig.toml": "[commands]\ncheck = \"true\"\ntest = \"true\"\n\n[verify]\nenabled = true\nmode = \"manual\"\n" +
			"command = \"sh -c 'test ! -e " + jd.flag + " || test ! -e BAD'\"\ntimeout_s = 60\nmin_pause_s = 1\n",
	})
	jd.StartRunner()
	st := startJighub(t, jd)
	browser := newClient(t, st.base, st.addr)
	t.Run("operacion", func(t *testing.T) { operacionPrevia(t, browser) })

	var entrar func(*testing.T) // vuelve a entrar en browser con la passkey del primer paso
	t.Run("registro y entrada", func(t *testing.T) { entrar = registroYEntrada(t, st, browser) })
	t.Run("recuperacion", func(t *testing.T) { recuperacion(t, st, browser, entrar) })
	t.Run("proyecto", func(t *testing.T) { proyecto(t, browser, jd) })
	t.Run("issue cierra al entrar", func(t *testing.T) { issueConLand(t, browser, jd) })
	t.Run("reversion reabre", func(t *testing.T) { reversion(t, browser, jd) })
	t.Run("metricas", func(t *testing.T) { metricas(t, browser) })
}

// operacionPrevia: con la instalación vacía las sondas ya contestan y el panel pide registrarse.
func operacionPrevia(t *testing.T, c *client) {
	has(t, c.get("/salud"), 200, `"db":"ok"`, `"jigd":"ok"`)
	has(t, c.get("/listo"), 200, `"listo":true`)
	r := c.get("/proyectos")
	if r.Code != 303 || r.location() != "/registro" {
		t.Fatalf("sin cuenta, /proyectos debe llevar a /registro: %d %q", r.Code, r.location())
	}
	has(t, c.get("/registro"), 200)
}

// registroYEntrada recorre la ceremonia de passkey de verdad (autenticador virtual): crea al dueño, cierra el registro, sale y vuelve a entrar.
func registroYEntrada(t *testing.T, st *stack, c *client) (entrar func(*testing.T)) {
	dev := newAuthenticator(t, st.base, "localhost")
	if r := c.postJSON("/registro/inicio", map[string]string{"handle": "paula"}); r.Code != 403 {
		t.Fatalf("la primera cuenta pide el código: %d %s", r.Code, r.Body)
	}
	r := c.postJSON("/registro/inicio", map[string]string{"handle": "paula", "display_name": "Dueña de Prueba", "codigo": st.codigo})
	has(t, r, 200)
	challenge, userID := ceremony(t, r.Body)
	r = c.postRaw("/registro/fin", dev.create(t, challenge))
	has(t, r, 200, `"redirect":"/bienvenida"`)
	has(t, c.get("/bienvenida"), 200)
	has(t, c.get("/proyectos"), 200)

	// El registro queda cerrado: nadie más crea un «dueño».
	if r := c.postJSON("/registro/inicio", map[string]string{"handle": "otro", "display_name": "Otro"}); r.Code != 409 {
		t.Fatalf("el registro debe cerrarse tras crear al dueño: %d %s", r.Code, r.Body)
	}
	if r := c.get("/registro"); r.Code != 303 || r.location() != "/" {
		t.Fatalf("con sesión, /registro lleva a Inicio: %d %q", r.Code, r.location())
	}
	has(t, c.get("/"), 200, inicio)

	// Salir invalida la sesión.
	if r := c.form("/salir", url.Values{}); r.Code != 303 {
		t.Fatalf("salir: %d", r.Code)
	}
	if r := c.get("/proyectos"); r.Code != 303 || r.location() != "/entrar" {
		t.Fatalf("sin sesión, /proyectos lleva a /entrar: %d %q", r.Code, r.location())
	}

	// Una firma alterada no entra; la buena sí.
	r = c.postJSON("/entrar/inicio", struct{}{})
	has(t, r, 200)
	challenge, _ = ceremony(t, r.Body)
	if r := c.postRaw("/entrar/fin", dev.get(t, challenge, userID, true)); r.Code != 401 {
		t.Fatalf("una firma alterada debe dar 401: %d %s", r.Code, r.Body)
	}
	entrar = func(t *testing.T) {
		t.Helper()
		r := c.postJSON("/entrar/inicio", struct{}{})
		challenge, _ := ceremony(t, r.Body)
		has(t, c.postRaw("/entrar/fin", dev.get(t, challenge, userID, false)), 200, `"redirect":"/"`)
		has(t, c.get("/"), 200, inicio)
	}
	entrar(t)
	return entrar
}

// recuperacion: el enlace de `jighub admin enlace` abre sesión una sola vez y cierra las demás de la cuenta.
func recuperacion(t *testing.T, st *stack, browser *client, entrar func(*testing.T)) {
	link, err := st.auth.RecoveryLink(context.Background(), st.base)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(link)
	path, button := u.RequestURI(), url.Values{"t": {u.Query().Get("t")}}
	fresh := newClient(t, st.base, st.addr)
	has(t, fresh.get(path), 200, "Recuperar mi cuenta") // abrir el enlace no lo gasta
	if r := fresh.form(u.Path, button); r.Code != 303 || r.location() != "/" {
		t.Fatalf("el enlace de recuperación debe abrir sesión: %d %q", r.Code, r.location())
	}
	has(t, fresh.get("/"), 200, inicio)
	other := newClient(t, st.base, st.addr)
	if r := other.form(u.Path, button); r.Code != 401 {
		t.Fatalf("el enlace vale una sola vez: %d", r.Code)
	}
	if r := browser.get("/proyectos"); r.Code != 303 || r.location() != "/entrar" {
		t.Fatalf("recuperar la cuenta cierra las demás sesiones: %d %q", r.Code, r.location())
	}
	entrar(t)
}

// proyecto: el que se creó en jigd aparece en /proyectos, su portada sirve el README y el tronco muestra @1.
func proyecto(t *testing.T, c *client, jd *jigdEnv) {
	has(t, c.get("/proyectos"), 200, "/"+org+"/"+project)
	has(t, c.get("/"+org+"/"+project+"/"), 200, "Texto de portada que viene del README del tronco.")
	has(t, c.get("/"+org+"/"+project+"/tronco"), 200, "@1")

	// Registrar a mano otro proyecto de jigd desde la página de la organización (SyncAll lo haría solo al arrancar).
	jd.Create("e2e-dos", map[string]string{"README.md": "# Dos\n\nSegundo proyecto registrado por el formulario.\n"})
	r := c.form("/orgs/"+org+"/proyectos", url.Values{"jigd": {"e2e-dos"}, "slug": {"dos"}, "nombre": {"Dos"}, "visibilidad": {"private"}})
	if r.Code != 303 {
		t.Fatalf("registrar proyecto: %d %s", r.Code, clip(r.Body))
	}
	has(t, c.get("/"+org+"/dos/"), 200, "Segundo proyecto registrado por el formulario.")
}

var reIssueLoc = regexp.MustCompile(`/issues/(\d+)$`)

func newIssue(t *testing.T, c *client, title, body string) int {
	t.Helper()
	has(t, c.get("/"+org+"/"+project+"/issues/nuevo"), 200)
	r := c.form("/"+org+"/"+project+"/issues", url.Values{"titulo": {title}, "body": {body}, "plantilla": {"-"}})
	m := reIssueLoc.FindStringSubmatch(r.location())
	if r.Code != 303 || m == nil {
		t.Fatalf("crear issue: %d %q %s", r.Code, r.location(), clip(r.Body))
	}
	n, _ := strconv.Atoi(m[1])
	has(t, c.get(r.location()), 200, title)
	return n
}

// issueConLand: el proyecto solo prueba a mano (`mode = "manual"`), así que un land real con «fixes #N» cierra el issue al
// entrar en el tronco, y el @verde que se pida después no cambia nada.
func issueConLand(t *testing.T, c *client, jd *jigdEnv) {
	title := "El botón de guardar no guarda"
	n := newIssue(t, c, title, "Pasos para reproducirlo.")
	if got := issueState(c, title); got != "open" {
		t.Fatalf("recién creado debe estar abierto: %s", got)
	}

	// `fixes` solo cierra con el permiso de la cuenta que entra el cambio: un land sin token es de quien tenga vinculado el nombre.
	vincularAgente(t, c, "e2e-agente")

	if tx := jd.entra("arregla el guardado; fixes #"+strconv.Itoa(n), "Se guardaba antes de validar.\n", map[string]string{"guardar.txt": "arreglado\n"}); tx != 2 {
		t.Fatalf("el land debía entrar como @2: @%d", tx)
	}

	// El land llega a la web (tronco y página del cambio) sin estar en verde.
	eventually(t, 30*time.Second, "el land @2 en el tronco y en su página", func() string {
		r := c.get("/" + org + "/" + project + "/cambio/2")
		if r.Code != 200 || !strings.Contains(r.Body, "arregla el guardado") {
			return "cambio/2: " + strconv.Itoa(r.Code)
		}
		tr := c.get("/" + org + "/" + project + "/tronco")
		if !strings.Contains(tr.Body, "@2") {
			return "tronco sin @2"
		}
		return ""
	})
	eventually(t, 15*time.Second, "la página del issue enlaza el land", func() string {
		r := c.get("/" + org + "/" + project + "/issues/" + strconv.Itoa(n))
		if !strings.Contains(r.Body, "@2") {
			return "la ficha del issue no menciona @2 todavía"
		}
		return ""
	})
	eventually(t, 30*time.Second, "el issue se cierra al entrar el cambio", func() string {
		if got := issueState(c, title); got != "closed" {
			return got
		}
		return ""
	})
	has(t, c.get("/"+org+"/"+project+"/issues/"+strconv.Itoa(n)), 200, "@2", "lo arregló (cerró el issue)")

	// El @verde sobre @2 es de donde parte la reversión de abajo.
	jd.Verify(project, "")
	if got := issueState(c, title); got != "closed" {
		t.Fatalf("probar después no toca el issue, pero está %s", got)
	}
}

// vincularAgente dice, como quien administra la organización, que ese nombre de jig es suyo.
func vincularAgente(t *testing.T, c *client, nombre string) {
	t.Helper()
	page := c.get("/ajustes/autoria")
	has(t, page, 200, "au-nombre-"+org)
	orgID := regexp.MustCompile(`name="organizacion" value="([0-9a-f-]{36})"`).FindStringSubmatch(page.Body)
	cuenta := regexp.MustCompile(`<option value="([0-9a-f-]{36})"`).FindStringSubmatch(page.Body)
	if orgID == nil || cuenta == nil {
		t.Fatalf("la página de autoría no ofrece vincular nombres: %s", clip(page.Body))
	}
	r := c.form("/ajustes/autoria/nombres", url.Values{"organizacion": {orgID[1]}, "cuenta": {cuenta[1]}, "nombre": {nombre}})
	if r.Code != http.StatusSeeOther {
		t.Fatalf("vincular %s: %d %s", nombre, r.Code, clip(r.Body))
	}
}

// reversion: un land con «fixes #N» cierra al entrar; cuando el verificador lo revierte, el issue se reabre, y la entrada de
// reversión no cuenta como «fixes».
func reversion(t *testing.T, c *client, jd *jigdEnv) {
	title := "Otro fallo que arregla algo roto"
	n := newIssue(t, c, title, "Este arreglo va a romper el tronco.")
	if err := os.WriteFile(jd.flag, []byte("x"), 0o644); err != nil { // arma la falla
		t.Fatal(err)
	}
	if tx := jd.entra("fixes #"+strconv.Itoa(n)+": rompe el tronco", "", map[string]string{"BAD": "rompe\n"}); tx != 3 {
		t.Fatalf("el land debía entrar como @3: @%d", tx)
	}
	eventually(t, 30*time.Second, "el issue se cierra al entrar @3", func() string {
		if got := issueState(c, title); got != "closed" {
			return got
		}
		return ""
	})
	jd.Verify(project, "") // falla, culpable @3, jigd lo revierte con @4
	eventually(t, 30*time.Second, "el tronco muestra la reversión @4", func() string {
		r := c.get("/" + org + "/" + project + "/tronco")
		if !strings.Contains(r.Body, "@4") {
			return "tronco sin @4"
		}
		return ""
	})
	_ = os.Remove(jd.flag)
	jd.Verify(project, "") // ahora la punta @4 está sana: @verde en @4
	// El vigilante procesa la reversión: la ficha la anota y el issue queda reabierto.
	eventually(t, 30*time.Second, "la ficha del issue anota la reversión de @3", func() string {
		if r := c.get("/" + org + "/" + project + "/issues/" + strconv.Itoa(n)); !strings.Contains(r.Body, "se revirtió en @4") {
			return "la ficha aún no dice «se revirtió en @4»"
		}
		return ""
	})
	if got := issueState(c, title); got != "open" {
		t.Fatalf("un land revertido deja su issue abierto, pero está %s", got)
	}
}

// metricas: /metrics exige el token y cuenta las peticiones del recorrido.
func metricas(t *testing.T, c *client) {
	if r := c.get("/metrics"); r.Code != 404 {
		t.Fatalf("sin token /metrics no existe: %d", r.Code)
	}
	bearer := map[string]string{"Authorization": "Bearer token-de-prueba-e2e"}
	total := func() (n int, body string) {
		r := c.getWith("/metrics", bearer)
		has(t, r, 200, "jighub_http_requests_total", "jighub_jigd_up 1", "jighub_db_pool_connections")
		re := regexp.MustCompile(`(?m)^jighub_http_requests_total\{[^}]*\} (\d+)$`)
		for _, m := range re.FindAllStringSubmatch(r.Body, -1) {
			v, _ := strconv.Atoi(m[1])
			n += v
		}
		return n, r.Body
	}
	before, _ := total()
	if before < 30 {
		t.Fatalf("tras todo el recorrido se esperaban muchas peticiones contadas, hay %d", before)
	}
	for i := 0; i < 5; i++ {
		has(t, c.get("/salud"), 200)
	}
	after, body := total()
	if after-before < 6 { // las 5 de /salud más la primera lectura de /metrics
		t.Fatalf("las métricas no cuentan las peticiones nuevas: %d -> %d\n%s", before, after, body)
	}
	if !strings.Contains(body, `method="POST"`) {
		t.Fatalf("las métricas deben contar también los POST del recorrido:\n%s", body)
	}
}
