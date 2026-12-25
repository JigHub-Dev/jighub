package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Pruebas de «Subir desde el navegador» (internal/web/code_subir.go, docs/CODIGO.md) con el jigd de juguete con estado del editor
// (code_edicion_test.go), que anuncia `land_files_base` sin `blob_put`: el tope es de 1000 archivos y 3 MiB.

type subEnv struct {
	*env
	toy  *edToy
	data string // DataDir: los temporales van en data/subidas
}

func newSubEnv(t *testing.T, opts ...func(*config.Config)) *subEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	data := t.TempDir()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: data}
	for _, o := range opts {
		o(&cfg)
	}
	toy := newEdToy(t)
	srv, err := web.New(context.Background(), cfg, pool, toy.client(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	return &subEnv{env: e, toy: toy, data: data}
}

// noLeftovers falla si una subida dejó algo en el disco.
func (e *subEnv) noLeftovers(t *testing.T) {
	t.Helper()
	root := filepath.Join(e.data, "subidas")
	left, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("quedaron restos en %s: %v", root, left)
	}
}

type subFile struct{ path, content string }

// subBody arma el formulario como lo manda la isla: los campos y, antes de cada archivo, su `ruta`.
func subBody(t *testing.T, fields [][2]string, files []subFile) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		if err := w.WriteField("ruta", f.path); err != nil {
			t.Fatal(err)
		}
		part, err := w.CreateFormFile("archivo", path.Base(f.path))
		if err != nil {
			t.Fatal(err)
		}
		part.Write([]byte(f.content))
	}
	w.Close()
	return &b, w.FormDataContentType()
}

func (e *subEnv) send(t *testing.T, target string, body []byte, ctype string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+target, bytes.NewReader(body))
	r.Header.Set("Content-Type", ctype)
	r.Header.Set("Origin", "http://localhost:8080")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

var subJSON = map[string]string{"Accept": "application/json"}

func (e *subEnv) upload(t *testing.T, fields [][2]string, hdr map[string]string, files ...subFile) *httptest.ResponseRecorder {
	t.Helper()
	b, ctype := subBody(t, fields, files)
	return e.send(t, "/equipo/jig/subir", b.Bytes(), ctype, hdr)
}

func subForm(motive string, extra ...[2]string) [][2]string {
	return append([][2]string{{"carpeta", ""}, {"motivo", motive}, {"base", "2"}}, extra...)
}

func TestSubirEntraEnUnSoloLand(t *testing.T) {
	e := newSubEnv(t)
	expect(t, e.get(t, "/equipo/jig/subir/"), 200, "Subir archivos", "Hasta 1000 archivos", `name="motivo"`, "jig.toml", `data-island="subir"`)
	expect(t, e.get(t, "/equipo/jig/arbol/"), 200, `href="/equipo/jig/subir/"`) // con README, la portada es Inicio y los botones están en Código

	w := e.upload(t, subForm("trae los documentos"), nil, subFile{"docs/nuevo.md", "# Nuevo\n"}, subFile{"src/x.go", "package x\n"})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("subir: %d %.600s", w.Code, body(w))
	}
	if e.toy.lands() != 1 || e.toy.tipN() != 3 || e.toy.landArg(0, "if_unchanged_since") != "@2" || e.toy.landArg(0, "motive") != "trae los documentos" {
		t.Fatalf("lands %d, punta @%d, %q", e.toy.lands(), e.toy.tipN(), e.toy.landArg(0, "if_unchanged_since"))
	}
	for p, want := range map[string]string{"docs/nuevo.md": "# Nuevo\n", "src/x.go": "package x\n", "a.go": edA2} {
		if got, ok := e.toy.file(3, p); !ok || got != want {
			t.Errorf("%s en @3: %q", p, got)
		}
	}
	e.noLeftovers(t)

	// Sin JavaScript no hay `ruta`: el archivo va a la carpeta de la página con su nombre.
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	mw.WriteField("carpeta", "docs")
	mw.WriteField("motivo", "otro más")
	part, _ := mw.CreateFormFile("archivo", "suelto.txt")
	part.Write([]byte("hola\n"))
	mw.Close()
	if w := e.send(t, "/equipo/jig/subir", b.Bytes(), mw.FormDataContentType(), nil); w.Code != http.StatusSeeOther {
		t.Fatalf("sin JavaScript: %d %.600s", w.Code, body(w))
	}
	if got, ok := e.toy.file(4, "docs/suelto.txt"); !ok || got != "hola\n" {
		t.Errorf("docs/suelto.txt: %q %v", got, ok)
	}
	e.noLeftovers(t)
}

func TestSubirPudiendoEntrarSePuedeProponer(t *testing.T) {
	e := newSubEnv(t)
	expect(t, e.get(t, "/equipo/jig/subir/"), 200, `formaction="/equipo/jig/subir?accion=proponer"`, "Proponer para revisión")
	b, ctype := subBody(t, subForm("trae los documentos"), []subFile{{"docs/nuevo.md", "# Nuevo\n"}})
	edRedirect(t, e.send(t, "/equipo/jig/subir?accion=proponer", b.Bytes(), ctype, nil), "/equipo/jig/propuestas/1")
	if e.toy.lands() != 0 || e.toy.tipN() != 2 {
		t.Errorf("proponer no entra nada: lands %d, punta @%d", e.toy.lands(), e.toy.tipN())
	}
	e.noLeftovers(t)
}

func TestSubirReemplazosYSecretosSeConfirman(t *testing.T) {
	e := newSubEnv(t)
	e.toy.conReglas()
	files := []subFile{{"a.go", "package a\n"}, {"secrets.yaml", "clave: no-es-de-verdad\n"}}
	w := e.upload(t, subForm("cambia a y añade el entorno"), subJSON, files...)
	var reply struct {
		Error   string   `json:"error"`
		Replace []string `json:"replace"`
		Secret  []string `json:"secret"`
	}
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &reply) != nil || strings.Join(reply.Replace, ",") != "a.go" || strings.Join(reply.Secret, ",") != "secrets.yaml" {
		t.Fatalf("sin confirmar: %d %s", w.Code, w.Body.String())
	}
	expect(t, e.upload(t, subForm("cambia a y añade el entorno"), nil, files...), http.StatusConflict,
		`name="secreto" value="secrets.yaml"`, `name="reemplaza" value="a.go"`, `value="cambia a y añade el entorno"`, `name="base" value="2"`)
	// Confirmar sin decir de qué @N no basta: no dice qué se vio.
	sinBase := [][2]string{{"carpeta", ""}, {"motivo", "cambia a"}, {"reemplaza", "a.go"}, {"secreto", "secrets.yaml"}}
	if w := e.upload(t, sinBase, subJSON, files...); w.Code != http.StatusConflict || e.toy.lands() != 0 {
		t.Fatalf("reemplazo sin base: %d, lands %d", w.Code, e.toy.lands())
	}
	// Confirmar solo el reemplazo no basta.
	if w := e.upload(t, subForm("cambia a", [2]string{"reemplaza", "a.go"}), subJSON, files...); w.Code != http.StatusConflict || e.toy.lands() != 0 {
		t.Fatalf("secreto sin confirmar: %d, lands %d", w.Code, e.toy.lands())
	}
	w = e.upload(t, subForm("cambia a", [2]string{"reemplaza", "a.go"}, [2]string{"secreto", "secrets.yaml"}), subJSON, files...)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"href"`) || e.toy.tipN() != 3 {
		t.Fatalf("confirmado: %d %s", w.Code, w.Body.String())
	}
	e.noLeftovers(t)
}

// jig no deja entrar archivos de claves: no se pide confirmar, se dice cuál y qué hacer, también con la confirmación puesta.
func TestSubirClavesQueJigNoAdmite(t *testing.T) {
	e := newSubEnv(t)
	e.toy.conReglas()
	files := []subFile{{"a.go", "package a\n"}, {"api/.env", "CLAVE=no-es-de-verdad\n"}, {"k/servidor.pem", "no-es-de-verdad\n"}}
	form := subForm("x", [2]string{"reemplaza", "a.go"}, [2]string{"secreto", "api/.env"}, [2]string{"secreto", "k/servidor.pem"})
	w := e.upload(t, form, subJSON, files...)
	if w.Code != http.StatusUnprocessableEntity || e.toy.lands() != 0 {
		t.Fatalf("claves: %d, lands %d, %s", w.Code, e.toy.lands(), w.Body.String())
	}
	for _, want := range []string{"api/.env", "k/servidor.pem", ".env.example", "fuera del proyecto"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("falta %q: %s", want, w.Body.String())
		}
	}
	if strings.Contains(w.Body.String(), "no-es-de-verdad") {
		t.Error("la respuesta lleva el contenido")
	}
	e.noLeftovers(t)
}

// Un secreto visto en el contenido se nombra por archivo y línea, nunca por su valor, y se puede confirmar.
func TestSubirSecretoEnElContenidoDiceArchivoYLinea(t *testing.T) {
	e := newSubEnv(t)
	e.toy.conReglas()
	valor := "AKIA" + "Q7RXM2PL9KD4WZTN"
	files := []subFile{{"conf.go", "package conf\n\nconst k = \"" + valor + "\"\n"}}
	w := e.upload(t, subForm("x"), subJSON, files...)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"secret":["conf.go"]`) ||
		!strings.Contains(w.Body.String(), "una clave de acceso de AWS en la línea 3") || strings.Contains(w.Body.String(), valor) {
		t.Fatalf("sin confirmar: %d %s", w.Code, w.Body.String())
	}
	page := expect(t, e.upload(t, subForm("x"), nil, files...), http.StatusConflict, "conf.go", "en la línea 3", `name="secreto" value="conf.go"`)
	if strings.Contains(page, valor) {
		t.Error("la página lleva el valor")
	}
	if w := e.upload(t, subForm("x", [2]string{"secreto", "conf.go"}), subJSON, files...); w.Code != http.StatusOK {
		t.Fatalf("confirmado: %d %s", w.Code, w.Body.String())
	}
}

func TestSubirChoqueDiceLasRutasYConservaElMotivo(t *testing.T) {
	e := newSubEnv(t)
	e.toy.externo("luis", "toca a", "a.go", "package a // de luis\n", false) // @3, después de la base de la revisión
	form := subForm("mi motivo largo", [2]string{"reemplaza", "a.go"})
	expect(t, e.upload(t, form, nil, subFile{"a.go", "package a\n"}), http.StatusConflict, "a.go", "@3", `value="mi motivo largo"`)
	if e.toy.lands() != 0 || e.toy.tipN() != 3 {
		t.Fatalf("no debía entrar nada: lands %d, @%d", e.toy.lands(), e.toy.tipN())
	}
	e.noLeftovers(t)
}

func TestSubirRechazaRutas(t *testing.T) {
	e := newSubEnv(t)
	for _, p := range []string{"../fuera.txt", "/etc/passwd", `a\b.txt`, ".git/config", "sub/.JIG/x", "git~1/config", "jig.toml", "node_modules/a.js",
		"a\u202eb.txt", "con espacio /x", "A.go", "a.go/dentro", "logo.PNG"} {
		w := e.upload(t, subForm("intento"), subJSON, subFile{p, "x\n"})
		if w.Code < 400 || w.Code >= 500 {
			t.Errorf("%q: %d %s", p, w.Code, w.Body.String())
		}
	}
	// Dos rutas que chocan entre sí.
	for _, pair := range [][2]string{{"n.txt", "n.txt"}, {"n.txt", "N.txt"}, {"m", "m/dentro"}} {
		w := e.upload(t, subForm("intento"), subJSON, subFile{pair[0], "1\n"}, subFile{pair[1], "2\n"})
		if w.Code < 400 || w.Code >= 500 {
			t.Errorf("%q: %d %s", pair, w.Code, w.Body.String())
		}
	}
	if w := e.upload(t, subForm(""), subJSON, subFile{"n.txt", "1\n"}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("sin motivo: %d", w.Code)
	}
	if w := e.upload(t, subForm("vacía"), subJSON); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("sin archivos: %d", w.Code)
	}
	if e.toy.lands() != 0 || e.toy.tipN() != 2 {
		t.Fatalf("no debía entrar nada: lands %d, @%d", e.toy.lands(), e.toy.tipN())
	}
	e.noLeftovers(t)
}

func TestSubirExigeOrigenYSesion(t *testing.T) {
	e := newSubEnv(t)
	b, ctype := subBody(t, subForm("x"), []subFile{{"n.txt", "1\n"}})
	if w := e.send(t, "/equipo/jig/subir", b.Bytes(), ctype, map[string]string{"Origin": "https://otro.example", "Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Errorf("otro origen: %d", w.Code)
	}
	e.cookie = nil
	if w := e.send(t, "/equipo/jig/subir", b.Bytes(), ctype, subJSON); w.Code == http.StatusOK {
		t.Errorf("sin sesión: %d %s", w.Code, w.Body.String())
	}
	if e.toy.lands() != 0 {
		t.Fatalf("lands %d", e.toy.lands())
	}
	e.noLeftovers(t)
}

// Lo rechazado o cortado a medias no deja archivos en disco.
func TestSubirSinRestos(t *testing.T) {
	e := newSubEnv(t)
	big := subFile{"grande.txt", strings.Repeat("x", 3<<20+1)}
	if w := e.upload(t, subForm("grande"), subJSON, subFile{"antes.txt", "1\n"}, big); w.Code < 400 || w.Code >= 500 {
		t.Errorf("demasiado grande: %d %s", w.Code, w.Body.String())
	}
	e.noLeftovers(t)
	b, ctype := subBody(t, subForm("cortado"), []subFile{{"uno.txt", strings.Repeat("1", 1000)}, {"dos.txt", strings.Repeat("2", 1000)}})
	if w := e.send(t, "/equipo/jig/subir", b.Bytes()[:b.Len()-500], ctype, subJSON); w.Code != http.StatusBadRequest {
		t.Errorf("cortado: %d %s", w.Code, w.Body.String())
	}
	e.noLeftovers(t)
	if e.toy.lands() != 0 {
		t.Fatalf("lands %d", e.toy.lands())
	}
}

func TestSubirConElDiscoLlenoNoEscribe(t *testing.T) {
	t.Cleanup(func() { authz.WatchDiskFile("") })
	flag := filepath.Join(t.TempDir(), "disco-lleno")
	e := newSubEnv(t, func(c *config.Config) { c.DiskFullFile = flag })
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag)
	expect(t, e.get(t, "/equipo/jig/subir/"), 200, "disco casi lleno")
	w := e.upload(t, subForm("x"), subJSON, subFile{"n.txt", "1\n"})
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "disco casi lleno") {
		t.Fatalf("subir: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(e.data, "subidas")); !os.IsNotExist(err) {
		t.Errorf("no debía crear la carpeta de subidas: %v", err)
	}
	if e.toy.lands() != 0 {
		t.Fatalf("lands %d", e.toy.lands())
	}
}

func TestSubirSinEspacioNoEscribe(t *testing.T) {
	e := newSubEnv(t, func(c *config.Config) { c.OwnerStorageMB = 1 })
	e.toy.mu.Lock()
	e.toy.used = 4 << 20
	e.toy.mu.Unlock()
	w := e.upload(t, subForm("x"), subJSON, subFile{"n.txt", "1\n"})
	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("subir sin espacio: %d %s", w.Code, w.Body.String())
	}
	e.noLeftovers(t)
	if e.toy.lands() != 0 {
		t.Fatalf("lands %d", e.toy.lands())
	}
}

func TestSubirRevisarDiceQueReemplazaYQueNo(t *testing.T) {
	e := newSubEnv(t)
	e.toy.conReglas()
	req := `{"carpeta":"","files":[{"p":"a.go","s":3},{"p":".env","s":3},{"p":"secrets.yaml","s":3},{"p":"sub/jig.toml","s":3},{"p":"nuevo.txt","s":3},{"p":"enorme.bin","s":4000000}]}`
	w := e.send(t, "/equipo/jig/subir/revisar", []byte(req), "application/json", subJSON)
	var reply struct {
		Base  uint64 `json:"base"`
		Items []struct {
			P       string `json:"p"`
			Replace bool   `json:"replace"`
			Secret  bool   `json:"secret"`
			Why     string `json:"why"`
		} `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Base != 2 {
		t.Fatalf("revisar: %d %s", w.Code, w.Body.String())
	}
	got := map[string]string{}
	for _, it := range reply.Items {
		switch {
		case it.Why != "":
			got[it.P] = "no"
		case it.Replace:
			got[it.P] = "reemplaza"
		case it.Secret:
			got[it.P] = "secreto"
		}
	}
	for p, want := range map[string]string{"a.go": "reemplaza", ".env": "no", "secrets.yaml": "secreto", "sub/jig.toml": "no", "enorme.bin": "no", "nuevo.txt": ""} {
		if got[p] != want {
			t.Errorf("%s: %q, se esperaba %q (%s)", p, got[p], want, w.Body.String())
		}
	}
	if e.toy.lands() != 0 {
		t.Fatal("revisar no escribe")
	}
}

// Ataque: una ruta o una confirmación descomunales en un campo.
func TestSubirRutasEnormesNoSeGuardan(t *testing.T) {
	e := newSubEnv(t)
	long := strings.Repeat("a/", 3000) + "x"
	if w := e.upload(t, subForm("x"), subJSON, subFile{long, "1\n"}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("ruta enorme: %d %s", w.Code, w.Body.String())
	}
	huge := strings.Repeat("z", 100<<10)
	if w := e.upload(t, subForm("x", [2]string{"reemplaza", huge}, [2]string{"secreto", huge}), subJSON, subFile{"a.go", "package a\n"}); w.Code != http.StatusConflict || strings.Contains(w.Body.String(), "zzzz") {
		t.Errorf("confirmación enorme: %d", w.Code)
	}
	if e.toy.lands() != 0 {
		t.Fatalf("lands %d", e.toy.lands())
	}
	e.noLeftovers(t)
}

// Ataque: el proyecto se archiva mientras llega el cuerpo. Se vuelve a mirar antes de escribir.
func TestSubirRevisaElProyectoDespuesDeLeer(t *testing.T) {
	e := newSubEnv(t)
	b, ctype := subBody(t, subForm("x"), []subFile{{"n.txt", "1\n"}})
	body := &hookReader{r: bytes.NewReader(b.Bytes()), hook: func() {
		if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET archived_at = now() WHERE slug = 'jig'`); err != nil {
			t.Error(err)
		}
	}}
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/subir", body)
	r.ContentLength = int64(b.Len())
	r.Header.Set("Content-Type", ctype)
	r.Header.Set("Origin", "http://localhost:8080")
	r.Header.Set("Accept", "application/json")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || e.toy.lands() != 0 {
		t.Fatalf("archivado a mitad: %d %s, lands %d", w.Code, w.Body.String(), e.toy.lands())
	}
	e.noLeftovers(t)
}

// hookReader corre hook justo antes de entregar el primer byte.
type hookReader struct {
	r    io.Reader
	hook func()
}

func (h *hookReader) Read(p []byte) (int, error) {
	if h.hook != nil {
		h.hook()
		h.hook = nil
	}
	return h.r.Read(p)
}

// La subida no se cuenta dos veces (lo apartado y lo que pesa): con 1 MiB ocupado de 4, caben 2,5 MiB más.
func TestSubirNoCuentaDosVeces(t *testing.T) {
	e := newSubEnv(t, func(c *config.Config) { c.OwnerStorageMB = 4 })
	e.toy.mu.Lock()
	e.toy.used = 1 << 20
	e.toy.mu.Unlock()
	w := e.upload(t, subForm("casi lleno"), subJSON, subFile{"datos.txt", strings.Repeat("x", 5<<19)})
	if w.Code != http.StatusOK || e.toy.lands() != 1 {
		t.Fatalf("subir: %d %s", w.Code, w.Body.String())
	}
}

// Con el espacio de la dueña lleno, alguien de fuera sigue pudiendo proponer: su propuesta cuenta en su espacio, no en el ajeno,
// y la respuesta no le enseña cuánto ocupa la dueña.
func TestSubirPropuestaNoGastaElEspacioDelProyecto(t *testing.T) {
	e := newSubEnv(t, func(c *config.Config) { c.OwnerStorageMB = 1 })
	e.toy.mu.Lock()
	e.toy.used = 4 << 20
	e.toy.mu.Unlock()
	eva, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, eva.ID)
	e.cookie = &http.Cookie{Name: auth.CookieName, Value: "prueba-" + eva.ID.String() + "-sesion"}
	req := `{"files":[{"p":"idea.md","s":10}]}`
	// El proyecto nace privado: a quien es de fuera le responde como si no existiera.
	if w := e.send(t, "/equipo/jig/subir/revisar", []byte(req), "application/json", subJSON); w.Code != http.StatusNotFound {
		t.Fatalf("privado, revisar: %d", w.Code)
	}
	if w := e.upload(t, subForm("una idea"), subJSON, subFile{"idea.md", "# Idea\n"}); w.Code != http.StatusNotFound {
		t.Fatalf("privado, proponer: %d", w.Code)
	}
	org, _ := e.q.GetOrgBySlug(context.Background(), "equipo")
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if w := e.send(t, "/equipo/jig/subir/revisar", []byte(req), "application/json", subJSON); w.Code != 200 || strings.Contains(w.Body.String(), `"full"`) {
		t.Errorf("revisar: %d %s", w.Code, w.Body.String())
	}
	w := e.upload(t, subForm("una idea"), subJSON, subFile{"idea.md", "# Idea\n"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/equipo/jig/propuestas/") {
		t.Fatalf("proponer: %d %s", w.Code, w.Body.String())
	}
	if e.toy.lands() != 0 {
		t.Fatalf("no tiene escritura directa: lands %d", e.toy.lands())
	}
	e.noLeftovers(t)
}

// Lo que una regla [scan] en warn marcó se dice, con ruta, línea y clase, en la página del cambio a la que se llega al subir y al guardar.
func TestAvisosDelLandSeVenEnElCambio(t *testing.T) {
	e := newSubEnv(t)
	e.toy.warnings = []any{map[string]any{"code": "scan_warn", "path": "docs/nuevo.md", "type": "email", "line": 1, "message": "no se copia"}}
	seen := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusSeeOther {
			t.Fatalf("no entró: %d %.600s", w.Code, body(w))
		}
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+w.Header().Get("Location"), nil)
		r.AddCookie(e.cookie)
		for _, c := range w.Result().Cookies() {
			r.AddCookie(c)
		}
		page := httptest.NewRecorder()
		e.h.ServeHTTP(page, r)
		expect(t, page, 200, "docs/nuevo.md:1: correo, regla [scan] en warn")
	}
	seen(e.upload(t, subForm("trae los documentos"), nil, subFile{"docs/nuevo.md", "# Nuevo\n"}))
	seen(e.postForm(t, "/equipo/jig/editar", edForm("guardar", 3, "", "", "docs/guia.md", "# Guía\n", "Añade la guía")))
}
