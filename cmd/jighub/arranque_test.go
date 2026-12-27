package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"jighub/internal/db"
	"jighub/internal/pintor"
	"jighub/internal/rls"
	"jighub/migrations"
)

// procesoJighub convierte este binario de pruebas en jighub: corre el mismo main que el binario que se despliega.
const procesoJighub = "JIGHUB_PRUEBA_DE_ARRANQUE"

// versionAnterior es la última migración de la versión de la que se actualiza (la que había en producción, @664). Los datos
// se siembran con ese esquema, así que las migraciones posteriores se prueban sobre filas y no sobre una base vacía.
const versionAnterior = 20261231260000

func TestMain(m *testing.M) {
	// El servidor lanza su propio binario para pintar: aquí ese binario es este de pruebas.
	if os.Getenv(pintor.EnvChild) != "" {
		os.Args = []string{os.Args[0], "pintar"}
		main()
		os.Exit(0)
	}
	if os.Getenv(procesoOrden) == "1" { // una orden: con sus argumentos
		main()
		os.Exit(0)
	}
	if os.Getenv(procesoJighub) == "1" {
		os.Args = os.Args[:1]
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// El servidor de verdad arranca en modo cloud, con un rol como el de producción (dueño de su base, sin superusuario ni
// BYPASSRLS), sobre los datos de la versión anterior: migra él, contesta salud y enseña lo que ya había. No se salta: sin
// base o sin ese rol, falla.
func TestArranqueNubeSobreDatosPrevios(t *testing.T) {
	appURL := baseDeProduccion(t)
	sesion := sembrarVersionAnterior(t, appURL)

	jigd := httptest.NewServer(http.HandlerFunc(jigdDePega))
	t.Cleanup(jigd.Close)
	addr := puertoLibre(t)
	dir := t.TempDir()
	// Como deploy/linux/jighub-servidor.sh (crear_conf).
	env := []string{
		procesoJighub + "=1", "PATH=" + os.Getenv("PATH"), "HOME=" + dir,
		"JIGHUB_MODE=cloud", "JIGHUB_ADDR=" + addr, "JIGHUB_BASE_URL=https://jighub.test",
		"JIGHUB_DATABASE_URL=" + appURL, "JIGHUB_DB_MAX_CONNS=5",
		"JIGHUB_SECRET_KEY=" + base64.StdEncoding.EncodeToString(aleatorio(t, 32)),
		"JIGHUB_SIGNUP=closed", "JIGHUB_OAUTH_DYNAMIC_REGISTRATION=false",
		"JIGHUB_DATA_DIR=" + dir, "JIGHUB_IMPORT_DIR=" + filepath.Join(dir, "importaciones"),
		"JIGHUB_JIGD_URL=" + jigd.URL, "JIGHUB_JIGD_PUBLIC_URL=" + jigd.URL, "JIGHUB_JIGD_AUDIENCE=" + jigd.URL,
		"JIGHUB_REQUIRE_DPOP=true", "JIGHUB_ORG_SLUG=arranque", "JIGHUB_ORG_NAME=Arranque", "JIGHUB_ORG_VISIBILITY=private",
		"JIGHUB_DRAIN_TIMEOUT=2s",
	}

	registro, err := os.Create(filepath.Join(dir, "jighub.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env, cmd.Stdout, cmd.Stderr = env, registro, registro
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	fin := make(chan struct{})
	var salio error
	go func() { salio = cmd.Wait(); close(fin) }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-fin:
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-fin
		}
		if t.Failed() {
			b, _ := os.ReadFile(registro.Name())
			t.Logf("registro de jighub:\n%s", b)
		}
		registro.Close()
	})

	cliente := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	pedir := func(ruta, cookie string) (int, string, error) {
		req, err := http.NewRequest(http.MethodGet, "http://"+addr+ruta, nil)
		if err != nil {
			return 0, "", err
		}
		req.Host = "jighub.test" // lo que reenvía el proxy
		req.Header.Set("Accept-Language", "es")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "jighub_sesion", Value: cookie})
		}
		res, err := cliente.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return res.StatusCode, string(b), err
	}

	for limite := time.Now().Add(90 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		select {
		case <-fin:
			t.Fatalf("jighub no arrancó: %v", salio)
		default:
		}
		// /listo y no /salud: la cola arranca aparte y /salud da 200 antes de que esté en marcha.
		codigo, cuerpo, err := pedir("/listo", "")
		if err == nil && codigo == http.StatusOK {
			break
		}
		if time.Now().After(limite) {
			t.Fatalf("/listo no respondió 200: %d %s %v", codigo, cuerpo, err)
		}
	}

	for _, c := range []struct{ ruta, cookie, dice string }{
		{"/salud", "", `"cola":"ok"`},
		// La tarjeta nombra por organización/proyecto (ui.FullName); el nombre visible de antes sigue en los ajustes.
		{"/acme", "", `<a href="/acme/web">acme/web</a>`},
		{"/acme/web/ajustes", sesion, "Proyecto de antes"},
		{"/orgs", sesion, "Acme de antes"},
		{"/bienvenida", sesion, "Tu primer proyecto"},
	} {
		codigo, cuerpo, err := pedir(c.ruta, c.cookie)
		if err != nil {
			t.Fatalf("%s: %v", c.ruta, err)
		}
		if codigo != http.StatusOK || !strings.Contains(cuerpo, c.dice) {
			t.Errorf("%s: código %d, falta %q en:\n%.2000s", c.ruta, codigo, c.dice, cuerpo)
		}
	}
}

// baseDeProduccion crea una base vacía cuyo dueño obedece a la RLS, como en docs/DESPLIEGUE.md, y devuelve su dirección con
// ese rol. Si el usuario de pruebas ya es un rol así y puede crear bases, es el dueño; si es superusuario, crea uno aparte.
func baseDeProduccion(t *testing.T) string {
	t.Helper()
	raiz := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	if raiz == "" {
		t.Fatal("falta JIGHUB_TEST_DATABASE_URL: el arranque no se puede dar por probado sin base (bash scripts/jig/bateria.sh ./cmd/jighub)")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, raiz)
	if err != nil {
		t.Fatalf("conectando a la base de pruebas: %v", err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	var usuario string
	var super, bypass, creadb bool
	if err := admin.QueryRow(ctx, "SELECT current_user::text, rolsuper, rolbypassrls, rolcreatedb FROM pg_roles WHERE rolname = current_user").
		Scan(&usuario, &super, &bypass, &creadb); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raiz)
	if err != nil {
		t.Fatal(err)
	}
	nombre := "jighub_arranque_" + hex.EncodeToString(aleatorio(t, 6))
	ejecutar := func(q string) {
		t.Helper()
		if _, err := admin.Exec(ctx, q); err != nil {
			t.Fatalf("preparando la base como la de producción (rol %s): %v", usuario, err)
		}
	}
	dueno := usuario
	switch {
	case super:
		dueno = nombre
		clave := hex.EncodeToString(aleatorio(t, 16))
		ejecutar("CREATE ROLE " + dueno + " LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE PASSWORD '" + clave + "'")
		t.Cleanup(func() { ejecutar("DROP ROLE " + dueno) })
		u.User = url.UserPassword(dueno, clave)
	case bypass || !creadb:
		t.Fatalf("falta un rol como el de producción: %s tiene BYPASSRLS o no puede crear bases. Usa un rol sin superusuario ni BYPASSRLS con CREATEDB, o un superusuario", usuario)
	}
	ejecutar("CREATE DATABASE " + nombre + " OWNER " + pgx.Identifier{dueno}.Sanitize())
	// Sin FORCE: intentaría matar también al autovacuum, y eso un rol sin superusuario no puede. PostgreSQL lo cancela solo y
	// espera a las conexiones que se están cerrando. Va antes que borrar el rol: las limpiezas corren al revés.
	t.Cleanup(func() { ejecutar("DROP DATABASE " + nombre) })
	u.Path = "/" + nombre
	return u.String()
}

// sembrarVersionAnterior deja la base como la dejó la versión anterior (esquema y filas) y devuelve el secreto de una
// sesión abierta entonces.
func sembrarVersionAnterior(t *testing.T, appURL string) string {
	t.Helper()
	ctx := rls.Maintenance(context.Background(), "siembra de la versión anterior")
	pool, err := db.ConnectCloud(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	goosep, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := goosep.UpTo(ctx, versionAnterior); err != nil {
		t.Fatalf("migrando hasta la versión anterior: %v", err)
	}
	if v, err := goosep.GetDBVersion(ctx); err != nil || v != versionAnterior {
		t.Fatalf("versión anterior: la base quedó en %d (%v), no en %d", v, err, int64(versionAnterior))
	}
	cola, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cola.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		t.Fatal(err)
	}

	sesion := hex.EncodeToString(aleatorio(t, 32))
	huella := sha256.Sum256([]byte(sesion))
	const (
		dueno   = "'11111111-1111-1111-1111-111111111111'"
		amiga   = "'22222222-2222-2222-2222-222222222222'"
		propia  = "'33333333-3333-3333-3333-333333333333'"
		acme    = "'44444444-4444-4444-4444-444444444444'"
		publico = "'55555555-5555-5555-5555-555555555555'"
		equipo  = "'66666666-6666-6666-6666-666666666666'"
	)
	for _, q := range []string{
		"INSERT INTO users (id, handle, display_name, is_instance_admin) VALUES (" + dueno + ", 'dueno', 'Dueño', true), (" + amiga + ", 'amiga', 'Amiga', false)",
		"INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('robot', 'Robot', 'agent', " + amiga + ")",
		"INSERT INTO organizations (id, slug, name, private) VALUES (" + propia + ", 'arranque', 'Arranque', true), (" + acme + ", 'acme', 'Acme de antes', false)",
		"INSERT INTO org_members (org_id, user_id, role) VALUES (" + propia + ", " + dueno + ", 'owner'), (" + acme + ", " + amiga + ", 'owner')",
		"INSERT INTO org_subscriptions (org_id, plan_key) VALUES (" + acme + ", 'gratis')",
		"INSERT INTO projects (id, org_id, slug, name, jigd_project, visibility) VALUES (" + publico + ", " + acme + ", 'web', 'Proyecto de antes', 'acme-web', 'public')",
		"INSERT INTO projects (org_id, slug, name, jigd_project) VALUES (" + acme + ", 'interno', 'Interno', 'acme-interno')",
		"INSERT INTO teams (id, org_id, slug, name) VALUES (" + equipo + ", " + acme + ", 'nucleo', 'Núcleo')",
		"INSERT INTO team_members (team_id, org_id, user_id) VALUES (" + equipo + ", " + acme + ", " + amiga + ")",
		"INSERT INTO project_roles (org_id, project_id, team_id, role) VALUES (" + acme + ", " + publico + ", " + equipo + ", 'maintainer')",
		"INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('\\x" + hex.EncodeToString(huella[:]) + "', " + amiga + ", now() + interval '1 day')",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("sembrando: %v\n%s", err, q)
		}
	}
	return sesion
}

// jigdDePega contesta el `ping` que miran /salud y /listo; lo demás no existe.
func jigdDePega(w http.ResponseWriter, r *http.Request) {
	var p struct {
		ID string `json:"id"`
		Op string `json:"op"`
	}
	_ = json.NewDecoder(r.Body).Decode(&p)
	res := map[string]any{"id": p.ID, "ok": p.Op == "ping", "result": map[string]any{}}
	if p.Op != "ping" {
		res["error"] = map[string]string{"code": "not_found", "message": "jigd de pega"}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

func puertoLibre(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func aleatorio(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}
