package web_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/migrate"
	"jighub/internal/obs"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/web"
)

// «Traer un repositorio que tienes en tu computadora» solo sale con jig abierto por red, en un proyecto sin ningún archivo y a
// quien puede entrar cambios en él.
func TestTraerRepositorioSoloEnProyectoVacioYConJigPorRed(t *testing.T) {
	const remote = "https://jigd.ejemplo.dev"
	const title = "Traer un repositorio que tienes en tu computadora"
	for _, c := range []struct {
		name, public string
		offered      bool
	}{
		{"abierto", remote, true},
		{"cerrado", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			jd := jigdtest.Start(t)
			jd.Create("demo", map[string]string{"README.md": "# Demo\n"})
			jd.Create("vacio", map[string]string{})
			pool := dbtest.Pool(t)
			ctx := context.Background()
			cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", JigdPublicURL: c.public, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
			srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
			if err != nil {
				t.Fatal(err)
			}
			srv.Bootstrap(ctx)
			q := store.New(pool)
			svc, _ := auth.New(pool, q, cfg.BaseURL, false)
			e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
			e.login(t)
			if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public'`); err != nil {
				t.Fatal(err)
			}

			b := expect(t, e.get(t, "/equipo/vacio/"), 200, "Primeros pasos en vacio")
			command := "jig --server " + remote + " git upload . --project vacio"
			push := "jig push " + remote + " vacio --dry-run"
			if got := strings.Contains(b, title) && strings.Contains(b, command) && strings.Contains(b, push); got != c.offered {
				t.Errorf("proyecto vacío: ofrecido=%v", got)
			}
			// Quien llega sin jig lo instala antes de entrar, y una carpeta sin historia tiene su orden.
			if _, upload, ok := strings.Cut(b, `id="traer-repo"`); ok {
				install, login := strings.Index(upload, "/install.sh"), strings.Index(upload, "jig login ")
				if install < 0 || login < install || !strings.Contains(upload, "jig init --project vacio") {
					t.Error("la subida no dice cómo instalar jig antes de entrar o qué hacer sin control de versiones")
				}
			}
			if b := expect(t, e.get(t, "/equipo/demo/primeros-pasos"), 200, "Primeros pasos en demo"); strings.Contains(b, title) {
				t.Error("con un README no se ofrece")
			}
			e.cookie = nil
			if b := expect(t, e.get(t, "/equipo/vacio/"), 200, "Primeros pasos en vacio"); strings.Contains(b, title) {
				t.Error("sin cuenta no se ofrece")
			}
		})
	}
}

// jigdFiles guarda los archivos con los que se pidió nacer cada proyecto.
type jigdFiles struct {
	memJigd
	files map[string]int
}

func (j *jigdFiles) ProjectCreate(ctx context.Context, project string, files map[string]string, key, by string) (jigd.Created, error) {
	j.files[project] = len(files)
	return j.memJigd.ProjectCreate(ctx, project, files, key, by)
}

// «Voy a subir un repositorio que ya tengo» crea el proyecto sin archivos aunque el formulario traiga algunos marcados, y lleva a la
// orden. Con jig cerrado por red la opción no existe.
func TestCrearProyectoParaSubirUnRepositorio(t *testing.T) {
	for _, c := range []struct {
		name, public, location string
		files                  bool
	}{
		{"abierto", "https://jigd.ejemplo.dev", "/equipo/traido/primeros-pasos?nuevo=1&subir=1#traer-repo", false},
		{"cerrado", "", "/equipo/traido/primeros-pasos?nuevo=1", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, func(cfg *config.Config) { cfg.JigdPublicURL = c.public })
			e.login(t)
			jd := &jigdFiles{files: map[string]int{}}
			svc, err := onboarding.New(e.pl, jd, authz.New(e.q.(*store.Queries)), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			e.srv.SetOnboarding(svc)
			if b := body(e.get(t, "/nuevo")); strings.Contains(b, `name="subir_repo"`) != (c.public != "") {
				t.Errorf("la opción en el formulario no sigue a jig por red")
			}
			w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"traido"}, "visibilidad": {"private"}, "subir_repo": {"1"},
				"readme": {"1"}, "gitignore": {"1"}, "jigtoml": {"1"}, "plantilla": {"go"}, "licencia": {"mit"}})
			if w.Code != 303 || w.Header().Get("Location") != c.location {
				t.Fatalf("crear: %d %q", w.Code, w.Header().Get("Location"))
			}
			if got := jd.files["traido"] > 0; got != c.files {
				t.Errorf("archivos iniciales: %d", jd.files["traido"])
			}
		})
	}
}

// jigdSeen apunta en el jigd de pruebas lo que se crea, para que el servidor lo pueda leer, y cuenta con cuántos archivos nace.
type jigdSeen struct {
	jigdFiles
	srv *jigdtest.Server
}

func (j *jigdSeen) ProjectCreate(ctx context.Context, project string, files map[string]string, key, by string) (jigd.Created, error) {
	j.srv.Create(project, files)
	return j.jigdFiles.ProjectCreate(ctx, project, files, key, by)
}

// newUploadEnv es una instalación con jig abierto (o no) por red.
func newUploadEnv(t *testing.T, public string) (*env, *jigdSeen) {
	t.Helper()
	jd := jigdtest.Start(t)
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, JigdPublicURL: public, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)

	seen := &jigdSeen{jigdFiles: jigdFiles{files: map[string]int{}}, srv: jd}
	az := authz.New(q)
	svc2, err := onboarding.New(pool, seen, az, make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetOnboarding(svc2)
	return e, seen
}

// getWith es un GET con la sesión y las cookies que dejó otra respuesta.
func (e *env) getWith(t *testing.T, path string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	r.AddCookie(e.cookie)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

const jigdOpen = "https://jigd.ejemplo.dev"

func uploadForm(address, name string) url.Values {
	return url.Values{"org": {"equipo"}, "subir_repo": {"1"}, "url": {address}, "nombre": {name}, "visibilidad": {"private"}}
}

// Con jig abierto por red, «Nuevo proyecto» crea el proyecto vacío y los primeros pasos enseñan `jig push` y, plegados,
// el clone y la subida de Git. El servidor no se conecta a la dirección ni la guarda.
func TestSubirRepoCreaVacioYEnsenaLosPasos(t *testing.T) {
	var hits atomic.Int32
	remote := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer remote.Close()
	e, jd := newUploadEnv(t, jigdOpen)

	form := expect(t, e.get(t, "/nuevo"), 200, "Voy a subir un repositorio que ya tengo", `name="url"`, `name="nombre"`, `name="org"`, `name="visibilidad"`)
	if strings.Contains(form, `name="token"`) || strings.Contains(form, "se abrirá pronto") {
		t.Error("el formulario pide lo de importar")
	}

	address := remote.URL + "/acme/tienda.git"
	w := e.cpost(t, "/nuevo", uploadForm(address, "tienda"))
	const to = "/equipo/tienda/primeros-pasos?nuevo=1&subir=1#traer-repo"
	if w.Code != 303 || w.Header().Get("Location") != to {
		t.Fatalf("crear: %d %q %s", w.Code, w.Header().Get("Location"), body(w))
	}
	if n, made := jd.files["tienda"]; !made || n != 0 {
		t.Fatalf("el proyecto debía nacer sin archivos: creado=%v con %d", made, n)
	}
	if e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = 'tienda' AND visibility = 'private'`) != 1 || e.cuenta(t, `SELECT count(*) FROM project_imports`) != 0 {
		t.Fatal("debía quedar un proyecto privado y ninguna importación")
	}
	cookies := w.Result().Cookies()
	page := expect(t, e.getWith(t, "/equipo/tienda/primeros-pasos?nuevo=1&subir=1", cookies), 200,
		"git clone "+address, "jig login "+jigdOpen, "git upload . --project tienda", "se traen desde /migrar/github")
	push, folded := strings.Index(page, "jig push "+jigdOpen+" tienda --dry-run"), strings.Index(page, "<summary>¿Vienes de Git?</summary>")
	if push < 0 || folded < push {
		t.Error("jig push va primero y lo de Git, plegado debajo")
	}
	if clone := strings.Index(page, "git clone "+address); clone < folded || clone > strings.Index(page, "git upload . --project tienda") {
		t.Error("el clone va dentro de «¿Vienes de Git?», delante de la subida")
	}
	if strings.Contains(page, "jh subir .") {
		t.Error("sin JIGHUB_JH no se ofrece jh")
	}
	t.Setenv("JIGHUB_JH", "true")
	expect(t, e.getWith(t, "/equipo/tienda/primeros-pasos?nuevo=1&subir=1", cookies), 200, "jh subir . --dueno equipo --nombre tienda")
	t.Setenv("JIGHUB_JH", "")
	// Sin dirección no hay paso de clonar.
	w = e.cpost(t, "/nuevo", uploadForm("", "blog"))
	if w.Code != 303 {
		t.Fatalf("sin dirección: %d %s", w.Code, body(w))
	}
	if b := expect(t, e.get(t, "/equipo/blog/primeros-pasos"), 200, "git upload . --project blog"); strings.Contains(b, "git clone https://") {
		t.Error("sin dirección no se enseña un clone")
	}
	// Lo que una consola interpretaría va entre comillas.
	w = e.cpost(t, "/nuevo", uploadForm("https://git.example.com/~ana/web", "web"))
	expect(t, e.getWith(t, "/equipo/web/primeros-pasos", w.Result().Cookies()), 200, "git clone &#39;https://git.example.com/~ana/web&#39;")
	// Las mismas comprobaciones que al crear: nombre repetido, sin nombre y organización ajena.
	for _, f := range []url.Values{uploadForm("", "tienda"), uploadForm("", ""), {"org": {"no-existe"}, "subir_repo": {"1"}, "nombre": {"otro"}}} {
		if w := e.cpost(t, "/nuevo", f); w.Code != 422 {
			t.Errorf("%v: %d", f, w.Code)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("el servidor llamó %d veces a la dirección pegada", n)
	}
	// Enviado desde otro sitio no crea nada.
	r := httptest.NewRequest(http.MethodPost, origin+"/nuevo", strings.NewReader(uploadForm("", "ajeno").Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://otro.example")
	r.AddCookie(e.cookie)
	out := httptest.NewRecorder()
	e.h.ServeHTTP(out, r)
	if out.Code != http.StatusForbidden {
		t.Errorf("sin CSRF: %d", out.Code)
	}
	// Quien no puede crear en la organización, tampoco por aquí.
	other, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "otra", DisplayName: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, other.ID)
	if w := e.cpost(t, "/nuevo", uploadForm("", "colado")); w.Code != http.StatusForbidden {
		t.Errorf("sin permiso: %d", w.Code)
	}
	_, foreign := jd.files["ajeno"]
	if _, sneaked := jd.files["colado"]; foreign || sneaked || e.cuenta(t, `SELECT count(*) FROM projects WHERE slug IN ('ajeno', 'colado')`) != 0 {
		t.Error("se creó algo que no debía")
	}
}

// Una dirección con usuario o clave no se guarda ni se repite: ni en la página, ni en la confirmación, ni en la redirección, ni
// en una cookie, ni en el registro.
func TestSubirRepoNoRepiteDireccionesConClave(t *testing.T) {
	e, jd := newUploadEnv(t, jigdOpen)
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(obs.NewLogger("json", &logs))
	t.Cleanup(func() { slog.SetDefault(prev) })
	projects := e.cuenta(t, `SELECT count(*) FROM projects`)
	e.activarTOTP(t) // sin un segundo factor no hay nada que confirmar
	unconfirmed := e.sesionSinConfirmar(t, "ana")

	const secret = "s3cretoqueNoSale"
	for _, address := range []string{
		"https://ana:" + secret + "@github.com/acme/app.git",
		"https://" + secret + "@github.com/acme/app.git",
		"http://ana:" + secret + "@git.example.com/acme/app.git",
		"https://github.com/acme/app.git?token=" + secret,
		"https://github.com/acme/app.git#access_token=" + secret,
		"git@github.com:" + secret + "/app.git",
		"ana:" + secret + "@github.com:acme/app.git",
		"ssh://git:" + secret + "@github.com/acme/app.git",
		"https://ana%40x:" + secret + "@github.com/acme/app",
	} {
		for _, vis := range []string{"private", "public"} {
			for _, cookie := range []*http.Cookie{e.cookie, unconfirmed} {
				session := e.cookie
				e.cookie = cookie
				f := uploadForm(address, "app")
				f.Set("visibilidad", vis)
				w := e.cpost(t, "/nuevo", f)
				// Una página de importar abierta de antes manda además el token: se la lleva a /nuevo sin leer nada.
				f.Set("token", secret)
				old := e.cpost(t, "/importar", f)
				e.cookie = session
				if old.Code != 303 || old.Header().Get("Location") != "/nuevo" || strings.Contains(body(old)+strings.Join(old.Header().Values("Set-Cookie"), ";"), secret) {
					t.Fatalf("página vieja (%s): %d %q", vis, old.Code, old.Header().Get("Location"))
				}
				b := body(w)
				if w.Code != 422 || strings.Contains(b, secret) || w.Header().Get("Location") != "" || strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), ";"), secret) {
					t.Fatalf("%s (%s): %d, lo repite %v", strings.ReplaceAll(address, secret, "…"), vis, w.Code, strings.Contains(b, secret))
				}
			}
		}
	}
	if strings.Contains(logs.String(), secret) {
		t.Error("la clave quedó en el registro")
	}
	if len(jd.files) != 0 || e.cuenta(t, `SELECT count(*) FROM projects`) != projects || e.cuenta(t, `SELECT count(*) FROM project_imports`) != 0 {
		t.Error("no debía crearse nada")
	}
}

// La dirección se copia en una terminal: nada que una consola interprete llega a la orden, tampoco por una cookie escrita a mano.
func TestSubirRepoNoDejaColarOrdenes(t *testing.T) {
	e, jd := newUploadEnv(t, jigdOpen)
	bad := []string{
		"https://github.com/a/b;rm -rf ~", "https://github.com/a/b;id", "https://github.com/a/$(id)", "https://github.com/a/`id`",
		"https://github.com/a/b\nid", "https://github.com/a/b id", "https://github.com/a/b|sh", "https://github.com/a/b&id", "https://github.com/a/b>x",
		"https://github.com/a/'b", `https://github.com/a/"b`, `https://github.com/a/b\`, "https://git$(id).com/a/b", "https://-oProxyCommand=id/a/b",
		"-oProxyCommand=id", "--upload-pack=id", "ext::sh -c id", "file:///etc/passwd", "https://github.com", "github.com/a/b",
		"https://github.com/a/" + strings.Repeat("x", 500),
	}
	for _, address := range bad {
		w := e.cpost(t, "/nuevo", uploadForm(address, "app"))
		if b := body(w); w.Code != 422 || !strings.Contains(b, "tiene que ser https") || w.Header().Get("Location") != "" {
			t.Errorf("%q: %d", address, w.Code)
		}
	}
	if len(jd.files) != 0 {
		t.Fatalf("no debía crearse nada: %v", jd.files)
	}
	if w := e.cpost(t, "/nuevo", uploadForm("", "app")); w.Code != 303 {
		t.Fatalf("crear: %d %s", w.Code, body(w))
	}
	for _, address := range []string{"https://github.com/a/b;id", "-oProxyCommand=id", "https://ana:clave@github.com/a/b"} {
		forged := []*http.Cookie{{Name: "jighub_clonar", Value: base64.RawURLEncoding.EncodeToString([]byte(address))}}
		if b := expect(t, e.getWith(t, "/equipo/app/primeros-pasos", forged), 200, "git upload . --project app"); strings.Contains(b, "git clone https://") || strings.Contains(b, "ProxyCommand") || strings.Contains(b, "clave@") {
			t.Errorf("cookie con %q: se enseña", address)
		}
	}
}

// /importar lleva siempre a /nuevo sin crear nada, y migrar manda allí a traer el código solo con jig abierto por red.
func TestImportarLlevaANuevo(t *testing.T) {
	for _, c := range []struct {
		name, public string
		open         bool
	}{{"abierto", jigdOpen, true}, {"cerrado", "", false}} {
		t.Run(c.name, func(t *testing.T) {
			e, jd := newUploadEnv(t, c.public)
			e.srv.SetMigrations(&migrate.Service{})
			if b := expect(t, e.get(t, "/migrar/github"), 200); strings.Contains(b, `<a href="/nuevo">súbelo desde tu computadora</a>`) != c.open || strings.Contains(b, "El código no se trae aquí") == c.open {
				t.Error("lo que dice migrar no sigue a jig por red")
			}
			for from, to := range map[string]string{"/importar": "/nuevo", "/importar?org=equipo": "/nuevo?org=equipo"} {
				if w := e.get(t, from); w.Code != 303 || w.Header().Get("Location") != to {
					t.Errorf("%s: %d %q", from, w.Code, w.Header().Get("Location"))
				}
			}
			if w := e.cpost(t, "/importar", uploadForm("https://github.com/a/b", "b")); w.Code != 303 || w.Header().Get("Location") != "/nuevo" || len(jd.files) != 0 {
				t.Errorf("POST /importar no crea nada: %d %v", w.Code, jd.files)
			}
		})
	}
}

// «Voy a subir un repositorio que ya tengo» es lo primero de /nuevo y sale marcada. Con jig cerrado por red no existe.
func TestNuevoOfreceSubirPrimero(t *testing.T) {
	for _, c := range []struct {
		name, public string
		open         bool
	}{{"abierto", jigdOpen, true}, {"cerrado", "", false}} {
		t.Run(c.name, func(t *testing.T) {
			e, _ := newUploadEnv(t, c.public)
			b := expect(t, e.get(t, "/nuevo"), 200, "Nuevo proyecto")
			box := strings.Index(b, `name="subir_repo" value="1" checked`)
			if (box >= 0) != c.open || strings.Contains(b, `name="url"`) != c.open {
				t.Fatalf("casilla marcada en %d, abierto=%v", box, c.open)
			}
			if c.open && (box > strings.Index(b, `id="n-org"`) || box > strings.Index(b, `id="n-nombre"`) || box > strings.Index(b, `name="plantilla"`)) {
				t.Error("no es la primera opción")
			}
		})
	}
}
