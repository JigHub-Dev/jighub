package web_test

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// motorEnv es la web entera (y su API) contra un `jighubd` de verdad por la red, como se instala, con el buscador encendido
// en los dos lados (por el socket no hay `code_search`). Pide JIGHUB_E2E_JIGD con un `jighubd`.
func motorEnv(t *testing.T) (*env, *jigdtest.Server, *jigd.Client) {
	t.Helper()
	jigdtest.Binary(t) // sin binario, se salta antes de preparar nada
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	jwks := filepath.Join(dir, "jwks.json")
	jb, _ := json.Marshal(keys.JWKS(ctx))
	if err := os.WriteFile(jwks, jb, 0o644); err != nil {
		t.Fatal(err)
	}
	cert, key := redCert(t, dir)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	public := "https://" + addr
	jd := jigdtest.Start(t, jigdtest.Env("JIGHUBD_CODE_SEARCH=true"), jigdtest.Delegates(), jigdtest.Config(fmt.Sprintf(`[net]
listen = %q
tls_cert = %q
tls_key = %q
public_url = %q

[auth.issuers.jighub]
iss = %q
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "optional"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
`, addr, cert, key, public, origin, public, "file://"+jwks)))
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jigd no escucha por la red: %v\n%s", err, jd.Log())
		}
	}
	issuer := &jigdauth.Issuer{Iss: origin, Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	nc, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	jd.Create("sonda", map[string]string{"a.txt": "a\n"})
	if r, err := nc.CodeSearch(ctx, "sonda", jigd.CodeSearchArgs{At: 1, Query: "a", MaxFiles: 1, MaxLines: 1, PerFile: 1, Deadline: 5 * time.Second}); err != nil || r.State != jigd.CodeSearchReady {
		t.Skip("el binario de JIGHUB_E2E_JIGD no busca código, hace falta un jighubd: ", r.State, " ", err)
	}
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true,
		DataDir: t.TempDir(), JigdPublicURL: public}
	srv, err := web.New(ctx, cfg, pool, nc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	codesearch.SetSecond("engine")
	t.Cleanup(func() { codesearch.SetSecond("postgres") })
	return &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}, jd, nc
}

// publica apunta en jighub el proyecto de jig, hasta el cambio `tx` (lo que mira la búsqueda entre proyectos).
func (e *env) publica(t *testing.T, name, visibility string, tx uint64) store.Project {
	t.Helper()
	ctx := context.Background()
	p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: mustOrg(t, e).ID, Slug: name, Name: name, JigdProject: name, Visibility: visibility})
	if err != nil {
		t.Fatal(err)
	}
	if err := codesearch.SetState(ctx, e.pl, p.ID, codesearch.State{Tx: tx, Files: 1}); err != nil {
		t.Fatal(err)
	}
	return p
}

// trae hace un GET con la sesión de e, o con el token si lo hay.
func (e *env) trae(path, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	} else if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// marcas son las palabras que delatan de dónde sale una respuesta: van en el nombre y en el texto de sus archivos.
var marcas = []string{"zzcomun", "zzposterior", "zzmio", "zzpub"}

func vistas(body string) []string {
	out := []string{}
	for _, m := range marcas {
		if strings.Contains(body, m) {
			out = append(out, m)
		}
	}
	return out
}

func conMarca(m string) (string, string) { return m + ".txt", "// TODO: aguja " + m + "\n" }

func archivos(ms ...string) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		path, text := conMarca(m)
		out[path] = text
	}
	return out
}

// Nadie recibe por ninguna búsqueda nada de un proyecto que no lee, tampoco cuando sus contenidos los comparte con un
// derivado, y quitar el permiso o hacerlo privado vale desde la siguiente petición.
func TestBuscadorDeVerdadPermisos(t *testing.T) {
	e, jd, _ := motorEnv(t)

	// «pub» con una ruta que su jig.toml no exporta.
	pubFiles := archivos("zzpub")
	pubFiles["jig.toml"] = "[export]\nprivate = [\"oculto/**\"]\n"
	pubFiles["oculto/reservado.txt"] = "aguja reservada\n"
	jd.Create("pub", pubFiles)
	e.publica(t, "pub", "public", 1)

	_, nadie := e.conRol(t, "nadie", "pub", "reader")
	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, nadie.ID)
	quien := map[string]*env{"nadie": {srv: e.srv, h: e.h, service: e.service, q: e.q, pl: e.pl}, "anonimo": {srv: e.srv, h: e.h, service: e.service, q: e.q, pl: e.pl}}
	quien["nadie"].sessionFor(t, nadie.ID)
	token := map[string]string{"nadie": quien["nadie"].newToken(t, "nadie", "project.read"), "anonimo": ""}

	globales := []string{"/buscar/codigo?q=aguja", "/api/v1/search/code?q=aguja", "/api/v1/search/code?q=aguja&regex=true"}
	antes := map[string]string{}
	for _, path := range globales[1:] {
		antes[path] = body(quien["nadie"].trae(path, token["nadie"]))
	}

	// «orig» privado; «deriv» sale de él compartiendo los contenidos, y después cada uno cambia por su lado.
	jd.Create("orig", archivos("zzcomun"))
	jd.Call("project_copy", map[string]any{"project": "orig", "as": "deriv", "share_store": "link", "agent": "jigdtest"})
	posterior, texto := conMarca("zzposterior")
	txOrig := jd.Land("orig", "", "solo del original", map[string]string{posterior: texto, "zzz_largo.txt": strings.Repeat("aguja larga\n", 700)})
	mio, texto := conMarca("zzmio")
	txDeriv := jd.Land("deriv", "", "solo del derivado", map[string]string{mio: texto})
	for _, p := range []string{"orig", "deriv"} {
		jd.Call("gc", map[string]any{"project": p, "grace_s": 0, "repack": true})
	}
	e.publica(t, "orig", "private", txOrig)
	e.publica(t, "deriv", "private", txDeriv)

	// Para quien no llega a ellos, que existan no cambia ni un byte.
	for _, path := range globales[1:] {
		if now := body(quien["nadie"].trae(path, token["nadie"])); now != antes[path] {
			t.Errorf("nadie %s cambia al existir proyectos que no lee:\n%s\n%s", path, antes[path], now)
		}
	}

	ids := map[string]store.User{"nadie": nadie}
	for handle, p := range map[string]string{"ana": "orig", "bea": "deriv"} {
		who, u := e.conRol(t, handle, p, "maintainer")
		who.sessionFor(t, u.ID)
		quien[handle], ids[handle], token[handle] = who, u, who.newToken(t, handle, "project.read")
	}

	lee := map[string][]string{
		"orig":  {"zzcomun", "zzposterior"},
		"deriv": {"zzcomun", "zzmio"},
		"pub":   {"zzpub"},
	}
	comprueba := func(paso string, alcanza map[string][]string) {
		t.Helper()
		// Sin lo que guarda PostgreSQL, que se está retirando, lo que salga lo ha dado el motor.
		sinPostgres := func() {
			e.sql(t, `DELETE FROM code_file`)
			e.sql(t, `UPDATE code_index_state SET text_bytes = 0`)
		}
		for handle, ps := range alcanza {
			who, tok := quien[handle], token[handle]
			todo := []string{}
			for _, p := range ps {
				for _, m := range lee[p] {
					if !slices.Contains(todo, m) {
						todo = append(todo, m)
					}
				}
			}
			slices.Sort(todo)
			exacto := func(path string, w *httptest.ResponseRecorder, want []string) {
				t.Helper()
				got, exp := vistas(body(w)), slices.Clone(want)
				slices.Sort(got)
				slices.Sort(exp)
				if !slices.Equal(got, exp) {
					t.Errorf("%s: %s %s (%d): ve %v y le toca %v", paso, handle, path, w.Code, got, exp)
				}
			}
			// Entre proyectos. Sin cuenta la web manda a entrar y la API pide token.
			for _, path := range globales {
				want, cred := todo, tok
				if strings.HasPrefix(path, "/buscar") {
					cred = ""
				}
				if handle == "anonimo" {
					want = nil
				}
				sinPostgres()
				exacto(path, who.trae(path, cred), want)
			}
			// En cada proyecto, también el que no lee.
			for p, ms := range lee {
				puede := slices.Contains(ps, p)
				for _, path := range []string{"/equipo/" + p + "/buscar?modo=texto&q=aguja", "/equipo/" + p + "/buscar?modo=texto&q=aguja&pagina=2", "/equipo/" + p + "/por-hacer"} {
					sinPostgres()
					w := who.trae(path, "")
					if puede {
						exacto(path, w, ms)
						continue
					}
					exacto(path, w, nil)
					other := who.trae(strings.Replace(path, "/"+p+"/", "/nada/", 1), "")
					if w.Code != other.Code {
						t.Errorf("%s: %s %s: %d, y uno que no existe %d", paso, handle, path, w.Code, other.Code)
					}
				}
				for _, format := range []string{"/api/v1/projects/equipo/%s/todos", "/api/v1/search/code?q=aguja+proyecto:equipo/%s"} {
					path := strings.Replace(format, "%s", p, 1)
					sinPostgres()
					w := who.trae(path, tok)
					want := ms
					if !puede || handle == "anonimo" { // la API pide token
						want = nil
					}
					exacto(path, w, want)
					if !puede {
						other := who.trae(strings.Replace(format, "%s", "nada", 1), tok)
						if w.Code != other.Code || sinPeticion(w) != strings.ReplaceAll(sinPeticion(other), "nada", p) {
							t.Errorf("%s: %s %s no contesta como uno que no existe: %d %s / %d %s", paso, handle, path, w.Code, body(w), other.Code, body(other))
						}
					}
				}
			}
		}
	}
	comprueba("al empezar", map[string][]string{"ana": {"orig", "pub"}, "bea": {"deriv", "pub"}, "nadie": {"pub"}, "anonimo": {"pub"}})

	// Las rutas que no se exportan salen en la búsqueda a quien puede abrirlas, y solo a él.
	for handle, who := range quien {
		abre := who.trae("/equipo/pub/archivo/oculto/reservado.txt", "").Code == http.StatusOK
		halla := strings.Contains(body(who.trae("/equipo/pub/buscar?modo=texto&q=aguja", "")), "reservado")
		if abre != halla {
			t.Errorf("%s: abre la ruta %t, la encuentra %t", handle, abre, halla)
		}
	}

	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, ids["bea"].ID)
	comprueba("sin el rol en el derivado", map[string][]string{"ana": {"orig", "pub"}, "bea": {"pub"}})
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'pub'`)
	comprueba("con el público ya privado", map[string][]string{"ana": {"orig"}, "bea": {}, "nadie": {}, "anonimo": {}})
}

// hasta repite fn hasta que diga "" o pase un minuto.
func hasta(t *testing.T, que string, fn func() string) {
	t.Helper()
	for fin := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		last := fn()
		if last == "" {
			return
		}
		if time.Now().After(fin) {
			t.Fatalf("%s: %s", que, last)
		}
	}
}

// El camino entero en un mismo proyecto: sin índice y con él, tras un cambio, al reiniciar el motor (también a mitad de
// indexar) y al borrarlo y crear otro con el mismo nombre.
func TestBuscadorDeVerdadVidaDeUnProyecto(t *testing.T) {
	e, jd, nc := motorEnv(t)
	ctx := context.Background()
	e.login(t)
	indices := filepath.Join(jd.Home, "code-index")
	indexado := func() bool {
		r, err := nc.CodeSearch(ctx, "vida", jigd.CodeSearchArgs{At: 1, Query: "aguja", MaxFiles: 1, MaxLines: 10, PerFile: 1, Deadline: 5 * time.Second})
		return err == nil && r.State == jigd.CodeSearchReady && r.Indexed
	}
	responde := func() {
		t.Helper()
		hasta(t, "el motor no vuelve", func() string {
			if _, err := nc.CodeSearch(ctx, "vida", jigd.CodeSearchArgs{At: 1, Query: "aguja", MaxFiles: 1, MaxLines: 10, PerFile: 1, Deadline: 5 * time.Second}); err != nil {
				return err.Error()
			}
			return ""
		})
	}

	// Sin sitio donde escribir el índice: se contesta leyendo los archivos.
	if err := os.RemoveAll(indices); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indices, []byte("no es una carpeta"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"cambia.txt": "aguja vieja\n", "se_borra.txt": "aguja borrada\n", "queda.txt": "aguja quieta\n"}
	// Con bastantes archivos, hacer el índice tarda lo suficiente para parar el motor a mitad.
	for i := range 3000 {
		files[fmt.Sprintf("relleno/%02d/%04d.go", i%40, i)] = fmt.Sprintf("package p\n\nfunc F%d() {}\n%s", i, strings.Repeat(fmt.Sprintf("// relleno %d\n", i), 40))
	}
	jd.Create("vida", files)
	p := e.publica(t, "vida", "private", 1)
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT $1, $2, id, 'maintainer' FROM users WHERE handle = 'ana'`, p.OrgID, p.ID)
	token := e.newToken(t, "vida", "project.read")

	// Sin lo que guarda PostgreSQL, que se está retirando, un fallo del motor no queda tapado.
	sinPostgres := func() {
		e.sql(t, `DELETE FROM code_file`)
		e.sql(t, `UPDATE code_index_state SET text_bytes = 0`) // o creería saber que nada coincide
	}
	// halla son las líneas que da la API, «ruta:línea texto».
	halla := func(ref string) []string {
		t.Helper()
		sinPostgres()
		w := e.trae("/api/v1/search/code?q=aguja+proyecto:equipo/vida"+ref, token)
		var out struct {
			Projects []struct {
				Partial bool
				Files   []struct {
					Path  string
					Lines []struct {
						Line  int
						Text  string
						Match bool
					}
				}
			}
			Unsearched []any
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Unsearched) != 0 {
			t.Fatalf("API %s: %d %s", ref, w.Code, body(w))
		}
		lines := []string{}
		for _, pr := range out.Projects {
			if pr.Partial {
				t.Fatalf("API %s: a medias: %s", ref, body(w))
			}
			for _, f := range pr.Files {
				for _, l := range f.Lines {
					if l.Match {
						lines = append(lines, fmt.Sprintf("%s:%d %s", f.Path, l.Line, l.Text))
					}
				}
			}
		}
		return lines
	}
	web := func(extra string, con, sin []string) {
		t.Helper()
		hasta(t, "la web "+extra, func() string {
			sinPostgres()
			b := body(e.get(t, "/equipo/vida/buscar?modo=texto&q=aguja"+extra))
			for _, x := range con {
				if !strings.Contains(b, x) {
					return "falta " + x + ": " + b
				}
			}
			for _, x := range sin {
				if strings.Contains(b, x) {
					return "sobra " + x
				}
			}
			return ""
		})
	}
	antes := []string{"cambia.txt:1 aguja vieja", "queda.txt:1 aguja quieta", "se_borra.txt:1 aguja borrada"}
	igual := func(paso, ref string, want []string) {
		t.Helper()
		if got := halla(ref); !slices.Equal(got, want) {
			t.Fatalf("%s: %q, y son %q", paso, got, want)
		}
	}
	if indexado() {
		t.Fatal("no debía poder tener índice")
	}
	igual("sin índice", "", antes)
	web("", []string{"cambia.txt", "queda.txt", "se_borra.txt"}, nil)

	// La lista entera de archivos, por `tree_files` y carpeta a carpeta con `tree`.
	paginas, err := codesearch.Walk(ctx, nc, "vida", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	carpetas, err := codesearch.Walk(ctx, struct{ codesearch.TreeReader }{nc}, "vida", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(paginas.Files) != len(files) || !slices.Equal(paginas.Files, carpetas.Files) {
		t.Fatalf("tree_files da %d archivos y tree %d, de %d", len(paginas.Files), len(carpetas.Files), len(files))
	}
	if _, known, err := nc.TreeFiles(ctx, "vida", 1, ""); err != nil || !known {
		t.Fatalf("tree_files no se usó: %t %v", known, err)
	}

	// Se para el motor a mitad de hacer el índice.
	jd.Stop(os.Kill)
	if err := os.Remove(indices); err != nil {
		t.Fatal(err)
	}
	jd.Restart()
	responde()
	if indexado() {
		t.Log("el índice ya estaba hecho antes de parar: no se probó la parada a mitad")
	}
	jd.Stop(os.Kill)
	jd.Restart()
	responde()
	igual("tras pararlo a medias", "", antes)
	hasta(t, "el índice", func() string {
		if indexado() {
			return ""
		}
		return "sin hacer"
	})
	igual("con índice", "", antes)

	tx := jd.Land("vida", "", "cambia y añade", map[string]string{"cambia.txt": "aguja cambiada\n", "nuevo.txt": "aguja nueva\n"})
	tx = jd.Delete("vida", "borra", "se_borra.txt")
	if err := codesearch.SetState(ctx, e.pl, p.ID, codesearch.State{Tx: tx, Files: len(files)}); err != nil {
		t.Fatal(err)
	}
	despues := []string{"cambia.txt:1 aguja cambiada", "nuevo.txt:1 aguja nueva", "queda.txt:1 aguja quieta"}
	igual("tras el cambio", "", despues)
	igual("en @1", "&ref=1", antes)
	web("", []string{"cambiada", "nuevo.txt"}, []string{"se_borra.txt", "vieja"})
	web("&en=@1", []string{"vieja", "se_borra.txt"}, []string{"cambiada", "nuevo.txt"})

	jd.Stop(syscall.SIGTERM)
	jd.Restart()
	responde()
	igual("tras reiniciar", "", despues)
	igual("tras reiniciar, en @1", "&ref=1", antes)

	// Borrado: no queda nada suyo, ni en disco, y uno nuevo con el mismo nombre empieza de cero.
	if _, err := os.Stat(filepath.Join(indices, "vida")); err != nil {
		t.Fatalf("el índice no está donde se mira: %v", err)
	}
	e.sql(t, `DELETE FROM projects WHERE slug = 'vida'`)
	jd.Call("project_delete", map[string]any{"project": "vida", "confirm": "vida"})
	hasta(t, "el índice sigue en disco", func() string {
		if _, err := os.Stat(filepath.Join(indices, "vida")); !os.IsNotExist(err) {
			return "está"
		}
		return ""
	})
	if _, err := nc.CodeSearch(ctx, "vida", jigd.CodeSearchArgs{At: 1, Query: "aguja", MaxFiles: 10, MaxLines: 10, PerFile: 1, Deadline: 5 * time.Second}); err == nil {
		t.Fatal("el motor aún contesta por un proyecto borrado")
	}
	if b := body(e.trae("/api/v1/search/code?q=aguja", token)); strings.Contains(b, "quieta") {
		t.Fatalf("se halla lo borrado: %s", b)
	}
	jd.Create("vida", map[string]string{"otro.txt": "aguja otra\n"})
	p = e.publica(t, "vida", "private", 1)
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT $1, $2, id, 'maintainer' FROM users WHERE handle = 'ana'`, p.OrgID, p.ID)
	igual("el nuevo", "", []string{"otro.txt:1 aguja otra"})
	web("", []string{"otro.txt"}, []string{"quieta", "cambiada", "nuevo.txt"})
}

// sinPeticion es una respuesta de la API sin lo que cambia en cada petición.
func sinPeticion(w *httptest.ResponseRecorder) string {
	var out map[string]any
	if json.Unmarshal(w.Body.Bytes(), &out) != nil {
		return w.Body.String()
	}
	delete(out, "request_id")
	if m, ok := out["error"].(map[string]any); ok {
		delete(m, "request_id")
	}
	b, _ := json.Marshal(out)
	return string(b)
}
