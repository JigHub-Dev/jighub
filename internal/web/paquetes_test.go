package web_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/packages"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tokens"
	"jighub/internal/tope"
	"jighub/internal/web"
)

type pkgEnv struct {
	h                  http.Handler
	read, publish, all string
	pool               *pgxpool.Pool
	ana                uuid.UUID
	mint               func(name string, perms ...authz.Action) string
}

func newPkgEnv(t *testing.T) pkgEnv {
	t.Helper()
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"README.md": "# demo\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = $1`, authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(pool, authz.New(q))
	mint := func(name string, perms ...authz.Action) string {
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}, tokens.CreateInput{Owner: ana, Name: name, Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	return pkgEnv{h: srv.Handler(), read: mint("leer", authz.PackageRead), publish: mint("publicar", authz.PackagePublish),
		all: mint("código", authz.ProjectRead, authz.ProjectLand), pool: pool, ana: ana.ID, mint: mint}
}

func (e pkgEnv) do(t *testing.T, method, path, token string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost:8080"+path, body)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func npmDocument(t *testing.T, version string) string {
	t.Helper()
	return npmDocumentWith(t, version, "latest", "")
}

// npmDocumentWith publica con la etiqueta tag y añade extra (`,"clave":valor`) al package.json.
func npmDocumentWith(t *testing.T, version, tag, extra string) string {
	t.Helper()
	manifest := `{"name":"@equipo/demo","version":"` + version + `"` + extra + `}`
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(manifest)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(tw, manifest)
	_ = tw.Close()
	_ = gz.Close()
	sum := sha512.Sum512(b.Bytes())
	doc, err := json.Marshal(map[string]any{
		"name": "@equipo/demo", "dist-tags": map[string]string{tag: version},
		"versions":     map[string]any{version: map[string]any{"dist": map[string]string{"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:])}}},
		"_attachments": map[string]any{"demo-" + version + ".tgz": map[string]any{"data": base64.StdEncoding.EncodeToString(b.Bytes())}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}

func TestPaquetesNPMDePuntaAPunta(t *testing.T) {
	e := newPkgEnv(t)
	const doc = "/registry/npm/@equipo%2fdemo"
	put := func(token, version string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPut, doc, token, strings.NewReader(npmDocument(t, version)))
	}
	// Ni un token de solo instalar ni uno con land publican.
	for _, token := range []string{e.read, e.all} {
		if w := put(token, "1.0.0"); w.Code == http.StatusCreated {
			t.Fatalf("publicó sin package.publish: %d %s", w.Code, w.Body)
		}
	}
	expect(t, put(e.publish, "1.0.0"), 201)
	expect(t, put(e.publish, "1.0.0"), 409, "no se sobrescribe")
	expect(t, put(e.publish, "1.1.0"), 201)

	expect(t, e.do(t, http.MethodGet, doc, e.read, nil), 200, `"latest":"1.1.0"`, `"tx":`, "sha512-")
	w := e.do(t, http.MethodGet, "/registry/npm/@equipo/demo/-/demo-1.1.0.tgz", e.read, nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("descarga: %d %v", w.Code, w.Header())
	}

	// Privado e inexistente contestan lo mismo.
	private, missing := e.do(t, http.MethodGet, doc, "", nil), e.do(t, http.MethodGet, "/registry/npm/@equipo%2fnada", "", nil)
	if private.Code != 404 || missing.Code != 404 || private.Body.String() != missing.Body.String() {
		t.Fatalf("se distingue: %d %s / %d %s", private.Code, private.Body, missing.Code, missing.Body)
	}

	// Retirar la última: latest vuelve atrás y el número queda gastado.
	expect(t, e.do(t, http.MethodDelete, "/registry/npm/@equipo/demo/-/demo-1.1.0.tgz/-rev/1", e.publish, nil), 200)
	expect(t, e.do(t, http.MethodGet, doc, e.read, nil), 200, `"latest":"1.0.0"`)
	expect(t, e.do(t, http.MethodGet, "/registry/npm/@equipo/demo/-/demo-1.1.0.tgz", e.read, nil), 404)
	expect(t, put(e.publish, "1.1.0"), 409)
}

func TestPaquetesGenericos(t *testing.T) {
	e := newPkgEnv(t)
	const url = "/registry/generic/equipo/demo/instalador/1.0/app.bin"
	if w := e.do(t, http.MethodPut, url, e.read, strings.NewReader("hola")); w.Code != 403 {
		t.Fatalf("un token de leer publicó: %d %s", w.Code, w.Body)
	}
	expect(t, e.do(t, http.MethodPut, url, e.publish, strings.NewReader("hola")), 201, `"tx":1`)
	expect(t, e.do(t, http.MethodPut, url, e.publish, strings.NewReader("otra cosa")), 409)
	expect(t, e.do(t, http.MethodPut, url+"?tx=99", e.publish, strings.NewReader("x")), 422)
	w := e.do(t, http.MethodGet, url, e.read, nil)
	if w.Code != 200 || w.Body.String() != "hola" {
		t.Fatalf("descarga: %d %q", w.Code, w.Body)
	}
	expect(t, e.do(t, http.MethodGet, url, "", nil), 404)
	expect(t, e.do(t, http.MethodGet, "/api/v1/projects/equipo/demo/packages/generic/instalador", e.read, nil), 200, `"@equipo/instalador"`)
}

// Un proyecto que la instalación cerró (oculto por moderación o por la suspensión de su cuenta) no sirve ni acepta paquetes,
// ni a quien tiene un token con todo el permiso.
func TestPaquetesProyectoSuspendido(t *testing.T) {
	e := newPkgEnv(t)
	ctx := context.Background()
	const url = "/registry/generic/equipo/demo/instalador/1.0/app.bin"
	const next = "/registry/generic/equipo/demo/instalador/2.0/app.bin"
	expect(t, e.do(t, http.MethodPut, url, e.publish, strings.NewReader("hola")), 201)
	expect(t, e.do(t, http.MethodPut, "/registry/npm/@equipo%2fdemo", e.publish, strings.NewReader(npmDocument(t, "1.0.0"))), 201)
	for name, close := range map[string]string{
		"oculto":     `INSERT INTO moderation_actions (project_id, reason) SELECT id, 'abuso' FROM projects`,
		"suspendido": `INSERT INTO account_suspensions (user_id, reason, hidden) SELECT u.id, 'abuso', jsonb_build_object('closed', (SELECT jsonb_agg(id) FROM organizations)) FROM users u WHERE handle = 'ana'`,
	} {
		if _, err := e.pool.Exec(ctx, close); err != nil {
			t.Fatal(name, err)
		}
		for i, w := range []*httptest.ResponseRecorder{
			e.do(t, http.MethodGet, url, e.read, nil),
			e.do(t, http.MethodGet, "/registry/npm/@equipo%2fdemo", e.read, nil),
			e.do(t, http.MethodGet, "/registry/npm/@equipo/demo/-/demo-1.0.0.tgz", e.publish, nil),
			e.do(t, http.MethodPut, next, e.publish, strings.NewReader("otra")),
			e.do(t, http.MethodPut, "/registry/npm/@equipo%2fdemo", e.publish, strings.NewReader(npmDocument(t, "2.0.0"))),
		} {
			if w.Code != http.StatusForbidden {
				t.Errorf("%s, petición %d: %d %.200s", name, i, w.Code, w.Body)
			}
		}
		if w := e.do(t, http.MethodGet, url, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: a quien no puede verlo se le dice otra cosa: %d", name, w.Code)
		}
		if _, err := e.pool.Exec(ctx, `DELETE FROM moderation_actions`); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `DELETE FROM account_suspensions`); err != nil {
			t.Fatal(err)
		}
		expect(t, e.do(t, http.MethodGet, url, e.read, nil), 200)
	}
}

const npmDoc = "/registry/npm/@equipo%2fdemo"

// El índice se arma sin descodificar los manifiestos: uno de objetos vacíos ocuparía veinte veces más como mapas.
func TestPaquetesIndiceSinInflarManifiestos(t *testing.T) {
	e := newPkgEnv(t)
	extra := `,"x":[` + strings.Repeat("{},", 60_000) + `{}]`
	const n = 16 // unos 3 MiB de manifiestos, más de un millón de objetos
	for i := range n {
		expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocumentWith(t, fmt.Sprintf("1.0.%d", i), "latest", extra))), 201)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	w := e.do(t, http.MethodGet, npmDoc, e.read, nil)
	runtime.ReadMemStats(&after)
	expect(t, w, 200)
	if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 80 {
		t.Errorf("el índice reservó %d MiB", got)
	}
	var doc struct {
		Versions map[string]struct {
			Name, Version string
			X             []struct{}
			Dist          struct{ Tarball, Integrity string }
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	v := doc.Versions["1.0.3"]
	if len(doc.Versions) != n || v.Name != "@equipo/demo" || v.Version != "1.0.3" || len(v.X) != 60_001 || v.Dist.Tarball == "" || v.Dist.Integrity == "" {
		t.Errorf("índice: %d versiones, %s %s %d", len(doc.Versions), v.Name, v.Version, len(v.X))
	}
}

// `npm unpublish` toma puesto de subida como cualquier otra, y un índice viejo no retira nada.
func TestPaquetesUnpublishTomaPuesto(t *testing.T) {
	e := newPkgEnv(t)
	expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocument(t, "1.0.0"))), 201)
	var rev struct {
		Rev string `json:"_rev"`
	}
	if err := json.Unmarshal(e.do(t, http.MethodGet, npmDoc, e.read, nil).Body.Bytes(), &rev); err != nil {
		t.Fatal(err)
	}
	put := func(rev string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPut, npmDoc+"/-rev/"+rev, e.publish, strings.NewReader(`{"versions":{}}`))
	}
	expect(t, put("0"), 409)
	var leaves []func()
	for range subidas.PorCuenta {
		leave, ok := subidas.Cuentas.Entrar(e.ana.String())
		if !ok {
			t.Fatal("sin puesto")
		}
		leaves = append(leaves, leave)
	}
	w := put(rev.Rev)
	for _, leave := range leaves {
		leave()
	}
	expect(t, w, 429)
	expect(t, put(rev.Rev), 201)
}

func TestPaquetesVersionesNombresYEtiquetas(t *testing.T) {
	e := newPkgEnv(t)
	put := func(version, tag string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocumentWith(t, version, tag, "")))
	}
	// La primera, con otra etiqueta, también es latest.
	expect(t, put("1.0.0", "beta"), 201)
	expect(t, e.do(t, http.MethodGet, npmDoc, e.read, nil), 200, `"latest":"1.0.0"`)
	// 1.0.0+x es la 1.0.0 para npm: ni retirada ni vigente se republica así.
	expect(t, put("1.0.0+x", "latest"), 422)
	expect(t, put("1.1.0", "latest"), 201)
	// Con el tope de etiquetas, mover una que ya está sigue valiendo.
	const tags = "/registry/npm/-/package/@equipo%2fdemo/dist-tags/"
	tag := func(name, version string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPut, tags+name, e.publish, strings.NewReader(`"`+version+`"`))
	}
	for i := range packages.MaxTags - 2 {
		expect(t, tag(fmt.Sprintf("t%d", i), "1.0.0"), 200)
	}
	expect(t, tag("una-mas", "1.0.0"), 422)
	expect(t, tag("latest", "1.0.0"), 200)
	// Borrado el proyecto (y con él sus paquetes), el nombre no pasa a otro.
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM packages`); err != nil {
		t.Fatal(err)
	}
	expect(t, put("2.0.0", "latest"), 409)
}

func TestPaquetesPermisosDeLectura(t *testing.T) {
	e := newPkgEnv(t)
	expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocument(t, "1.0.0"))), 201)
	// Un anónimo que sube no distingue un proyecto privado de uno que no existe.
	for _, project := range []string{"demo", "no-existe"} {
		expect(t, e.do(t, http.MethodPut, "/registry/generic/equipo/"+project+"/x/1/a.bin", "", strings.NewReader("a")), 401)
	}
	// Ni si la organización tiene paquetes privados.
	expect(t, e.do(t, http.MethodGet, "/api/v1/orgs/equipo/packages", "", nil), 404)
	expect(t, e.do(t, http.MethodGet, "/api/v1/orgs/no-existe/packages", "", nil), 404)
	expect(t, e.do(t, http.MethodGet, "/api/v1/orgs/equipo/packages", e.read, nil), 200, "@equipo/demo")
	// La dirección de descarga que da la API vale con un token de solo instalar.
	expect(t, e.do(t, http.MethodGet, "/equipo/demo/paquetes/npm/demo/descargar/1.0.0", e.read, nil), 200)
	// Cerrado por la instalación, tampoco se enseñan sus metadatos.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO moderation_actions (project_id, reason) SELECT id, 'abuso' FROM projects`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do(t, http.MethodGet, "/api/v1/projects/equipo/demo/packages", e.read, nil), 403)
	expect(t, e.do(t, http.MethodGet, "/api/v1/projects/equipo/demo/packages/npm/demo", e.read, nil), 403)
	expect(t, e.do(t, http.MethodGet, "/api/v1/orgs/equipo/packages", e.read, nil), 200, `"data":[]`)
}

// Conservar menos versiones borra para siempre: no basta con administrar los ajustes.
func TestPaquetesConservarExigeRetirar(t *testing.T) {
	e := newPkgEnv(t)
	expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocument(t, "1.0.0"))), 201)
	expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocument(t, "1.1.0"))), 201)
	const one = "/api/v1/projects/equipo/demo/packages/npm/demo"
	keep := func(token string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPatch, one, token, strings.NewReader(`{"keep_versions":1}`))
	}
	expect(t, keep(e.mint("ajustes", authz.PackageRead, authz.ProjectSettings)), 403)
	full := e.mint("todo", authz.PackagePublish, authz.ProjectSettings)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE projects SET archived_at = now()`); err != nil {
		t.Fatal(err)
	}
	expect(t, keep(full), 403)
	if _, err := e.pool.Exec(ctx, `UPDATE projects SET archived_at = NULL`); err != nil {
		t.Fatal(err)
	}
	expect(t, keep(full), 200)
}

// agentPkg es un paquete con un agente que mantiene, con los permisos de publicar y de ajustes, y tres versiones.
type agentPkg struct {
	pkgEnv
	t             *testing.T
	agent, person string
}

const agentPkgAPI = "/api/v1/projects/equipo/demo/packages/npm/demo"

func newAgentPkg(t *testing.T) agentPkg {
	t.Helper()
	e := newPkgEnv(t)
	ctx := context.Background()
	q := store.New(e.pool)
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &e.ana})
	if err != nil {
		t.Fatal(err)
	}
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bot.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	var project uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM projects WHERE slug = 'demo'`).Scan(&project); err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: project, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	ana, err := q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	mint := func(owner store.User) string {
		raw, _, err := tokens.New(e.pool, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
			tokens.CreateInput{Owner: owner, Name: "mantener", Permissions: []authz.Action{authz.ProjectRead, authz.PackageRead, authz.PackagePublish, authz.ProjectSettings}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	a := agentPkg{pkgEnv: e, t: t, agent: mint(bot), person: mint(ana)}
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		expect(t, a.put(a.agent, v, "latest"), 201)
	}
	return a
}

func (a agentPkg) put(token, version, tag string) *httptest.ResponseRecorder {
	return a.do(a.t, http.MethodPut, npmDoc, token, strings.NewReader(npmDocumentWith(a.t, version, tag, "")))
}

func (a agentPkg) keep(token string, n int) *httptest.ResponseRecorder {
	return a.do(a.t, http.MethodPatch, agentPkgAPI, token, strings.NewReader(fmt.Sprintf(`{"keep_versions":%d}`, n)))
}

// count son los archivos que quedan en disco y las versiones en la papelera.
func (a agentPkg) count(files, inTrash int) {
	a.t.Helper()
	var f, p int
	err := a.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM package_files),
		(SELECT count(*) FROM package_versions WHERE trashed_at IS NOT NULL AND retracted_at IS NULL)`).Scan(&f, &p)
	if err != nil || f != files || p != inTrash {
		a.t.Errorf("quedan %d archivos y %d en la papelera, no %d y %d (%v)", f, p, files, inTrash, err)
	}
}

func (a agentPkg) entry(name string) string {
	a.t.Helper()
	const removed = "/api/v1/projects/equipo/demo/removed"
	var out struct {
		Data []struct{ ID, Kind, Name string }
	}
	w := expect(a.t, a.do(a.t, http.MethodGet, removed, a.person, nil), 200, name)
	if err := json.Unmarshal([]byte(w), &out); err != nil {
		a.t.Fatal(err)
	}
	for _, e := range out.Data {
		if e.Name == name && e.Kind == "package_version" {
			return removed + "/" + e.ID
		}
	}
	a.t.Fatalf("no está %s", name)
	return ""
}

// Lo que quita un agente va a la papelera: se sigue bajando, el número sigue gastado y eliminarlo es de personas.
func TestPaquetesLoDeUnAgenteVaALaPapelera(t *testing.T) {
	a := newAgentPkg(t)
	expect(t, a.do(t, http.MethodDelete, agentPkgAPI+"/versions/1.2.0", a.agent, nil), 204)
	a.count(3, 1)
	expect(t, a.do(t, http.MethodGet, agentPkgAPI, a.person, nil), 200, `"latest_version":"1.1.0"`, `"trashed_at"`)
	expect(t, a.do(t, http.MethodGet, npmDoc+"/-/demo-1.2.0.tgz", a.read, nil), 200)
	expect(t, a.do(t, http.MethodGet, npmDoc, a.read, nil), 200, `"deprecated"`, `"1.2.0"`)
	expect(t, a.put(a.person, "1.2.0", "latest"), 409, "ya se usó")
	expect(t, a.do(t, http.MethodPost, a.entry("demo@1.2.0 (npm)")+"/restore", a.agent, nil), 200)
	expect(t, a.do(t, http.MethodGet, agentPkgAPI, a.person, nil), 200, `"latest_version":"1.2.0"`)
	a.count(3, 0)

	// `npm unpublish` de un agente tampoco borra; eliminar de la papelera es de una persona.
	expect(t, a.do(t, http.MethodDelete, npmDoc+"/-/demo-1.0.0.tgz/-rev/1", a.agent, nil), 200)
	gone := a.entry("demo@1.0.0 (npm)")
	expect(t, a.do(t, http.MethodDelete, gone, a.agent, nil), 403, "people_only")
	a.count(3, 1)
	expect(t, a.do(t, http.MethodDelete, gone, a.person, nil), 204)
	a.count(2, 0)
	expect(t, a.put(a.agent, "1.0.0", "latest"), 409, "ya se usó")

	// El número que baja un agente no borra nada, ni ahora ni al publicar.
	expect(t, a.keep(a.agent, 1), 200)
	expect(t, a.put(a.agent, "1.3.0", "latest"), 201)
	a.count(3, 1) // 1.1.0 sobra
	expect(t, a.put(a.person, "1.4.0", "latest"), 201)
	a.count(4, 2) // y 1.2.0 después
	expect(t, a.do(t, http.MethodDelete, npmDoc+"/-rev/1", a.agent, nil), 200)
	a.count(4, 4)
}

// Con el número que fijó una persona, guardarlo borra lo que sobre, así que un agente no deja sin etiqueta a una versión que
// entonces se borraría. Publicar no borra: lo que sobra va a la papelera.
func TestPaquetesAgenteNoQuitaElAmarre(t *testing.T) {
	a := newAgentPkg(t)
	tag := func(token, version string) *httptest.ResponseRecorder {
		return a.do(t, http.MethodPut, agentPkgAPI+"/tags/estable", token, strings.NewReader(`{"version":"`+version+`"}`))
	}
	expect(t, tag(a.person, "1.0.0"), 204)
	expect(t, a.keep(a.person, 1), 200)
	a.count(3, 0)
	expect(t, a.do(t, http.MethodDelete, agentPkgAPI+"/tags/estable", a.agent, nil), 403, "1.0.0")
	expect(t, tag(a.agent, "1.2.0"), 403, "1.0.0")
	expect(t, a.put(a.agent, "1.3.0", "estable"), 403, "1.0.0")
	// Tampoco dando el rodeo por la papelera.
	expect(t, a.do(t, http.MethodDelete, agentPkgAPI+"/versions/1.0.0", a.agent, nil), 204)
	expect(t, tag(a.agent, "1.2.0"), 403, "1.0.0")
	a.count(3, 1)
	// Publicar aplica la regla que eligió la persona.
	expect(t, a.put(a.agent, "1.3.0", "latest"), 201)
	a.count(4, 2) // entra 1.3.0 y 1.1.0 va a la papelera
}

// Al borrar una cuenta, su nombre no queda junto a lo que publicó o retiró.
func TestPaquetesBajaDeCuenta(t *testing.T) {
	e := newPkgEnv(t)
	ctx := context.Background()
	expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocument(t, "1.0.0"))), 201)
	expect(t, e.do(t, http.MethodDelete, "/registry/npm/@equipo/demo/-/demo-1.0.0.tgz/-rev/1", e.publish, nil), 200)
	if err := store.New(e.pool).BajaFirmas(ctx, store.BajaFirmasParams{Nuevo: "borrada", UserID: e.ana}); err != nil {
		t.Fatal(err)
	}
	var published, retracted string
	if err := e.pool.QueryRow(ctx, `SELECT published_by, retracted_by FROM package_versions`).Scan(&published, &retracted); err != nil {
		t.Fatal(err)
	}
	if published != "borrada" || retracted != "borrada" {
		t.Errorf("quedaron %q y %q", published, retracted)
	}
}

// lectorLento no lee nada hasta que se cierre soltar.
type lectorLento struct {
	*httptest.ResponseRecorder
	escribe chan int
	soltar  chan struct{}
}

func (l lectorLento) Write(p []byte) (int, error) {
	l.escribe <- len(p)
	<-l.soltar
	return len(p), nil
}

// Quien baja despacio el índice sigue contando lo que ocupa, y sin cuenta una dirección no tiene más de tres a la vez.
func TestPaquetesIndiceLectorLento(t *testing.T) {
	e := newPkgEnv(t)
	extra := `,"x":"` + strings.Repeat("a", 200<<10) + `"`
	for i := range 3 {
		expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocumentWith(t, fmt.Sprintf("1.0.%d", i), "latest", extra))), 201)
	}
	before := tope.Heavy.Used()
	soltar, fin := make(chan struct{}), make(chan struct{}, 8)
	defer func() {
		close(soltar)
		for range cap(fin) - 4 {
			<-fin
		}
	}()
	slow := func(token string) int {
		l := lectorLento{httptest.NewRecorder(), make(chan int, 1), soltar}
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+npmDoc, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		go func() { e.h.ServeHTTP(l, r); fin <- struct{}{} }()
		select {
		case n := <-l.escribe:
			return n
		case <-time.After(20 * time.Second):
			t.Fatal("no llegó a escribir")
			return 0
		}
	}
	n := slow(e.read)
	if held := tope.Heavy.Used() - before; held < int64(n) || held > 2*int64(n) {
		t.Errorf("con un índice de %d bytes quedaron apartados %d", n, held)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE projects SET visibility = $1`, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		slow("")
	}
	if held := tope.Heavy.Used() - before; held > 8*int64(n) {
		t.Errorf("cuatro lectores de %d bytes: %d apartados", n, held)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost:8080"+npmDoc, nil).WithContext(ctx))
	if w.Code == http.StatusOK {
		t.Error("una cuarta descarga sin cuenta desde la misma dirección no esperó")
	}
}

// El tope va sobre lo que se guarda: `1e308` llega en 6 caracteres y jsonb lo escribe con 309 cifras.
func TestPaquetesManifiestoQueCreceAlGuardarse(t *testing.T) {
	e := newPkgEnv(t)
	numbers := func(n int) string { return `,"x":[` + strings.Repeat("1e308,", n) + `1]` }
	put := func(version, extra string) *httptest.ResponseRecorder {
		return e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocumentWith(t, version, "latest", extra)))
	}
	expect(t, put("1.0.0", numbers(1000)), 413, "Los metadatos pasan")
	// Cada uno cabe; la suma del paquete se mide igual.
	for i := range 60 {
		w := put(fmt.Sprintf("2.0.%d", i), numbers(700))
		if w.Code == http.StatusRequestEntityTooLarge {
			expect(t, w, 413, "todas las versiones")
			if i < 30 || i > 40 {
				t.Errorf("se llenó con %d versiones", i)
			}
			return
		}
		expect(t, w, 201)
	}
	t.Error("el tope de la suma no saltó")
}
