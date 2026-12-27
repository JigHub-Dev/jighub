package web_test

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/packages"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

type ociEnv struct {
	pkgEnv
	dir string
	// bob publica en el proyecto «otro» de la organización y no ve «demo», que es privado.
	bob string
}

func newOCIEnv(t *testing.T) ociEnv {
	t.Helper()
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"README.md": "# demo\n"})
	jd.Create("otro", map[string]string{"README.md": "# otro\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = $1`, authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(pool, authz.New(q))
	user := func(handle, role string) (uuid.UUID, func(string, ...authz.Action) string) {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		return u.ID, func(name string, perms ...authz.Action) string {
			raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"}, tokens.CreateInput{Owner: u, Name: name, Permissions: perms})
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}
	}
	ana, mint := user("ana", "owner")
	bobID, bobMint := user("bob", "")
	if _, err := pool.Exec(ctx, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT org_id, id, $1, 'maintainer' FROM projects WHERE slug = 'otro'`, bobID); err != nil {
		t.Fatal(err)
	}
	return ociEnv{dir: cfg.DataDir, bob: bobMint("publicar", authz.PackagePublish),
		pkgEnv: pkgEnv{h: srv.Handler(), read: mint("leer", authz.PackageRead), publish: mint("publicar", authz.PackagePublish), pool: pool, ana: ana, mint: mint}}
}

func (e ociEnv) send(t *testing.T, method, path, token string, body string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://localhost:8080"+path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

// push sube una capa como docker: POST, PATCH y PUT.
func (e ociEnv) push(t *testing.T, repo, token, content string) string {
	t.Helper()
	digest := packages.Digest([]byte(content))
	w := e.send(t, http.MethodPost, "/v2/equipo/"+repo+"/blobs/uploads/", token, "")
	expect(t, w, 202)
	at := w.Header().Get("Location")
	expect(t, e.send(t, http.MethodPatch, at, token, content), 202)
	expect(t, e.send(t, http.MethodPut, at+"?digest="+digest, token, ""), 201)
	return digest
}

const ociManifestType = "application/vnd.oci.image.manifest.v1+json"

func ociManifestOf(config string, layers ...string) string {
	d := func(c string) string {
		return `{"mediaType":"application/octet-stream","digest":"` + packages.Digest([]byte(c)) + `","size":` + strconv.Itoa(len(c)) + `}`
	}
	all := make([]string, len(layers))
	for i, l := range layers {
		all[i] = d(l)
	}
	return `{"schemaVersion":2,"mediaType":"` + ociManifestType + `","config":` + d(config) + `,"layers":[` + strings.Join(all, ",") + `]}`
}

// image sube configuración, capas y manifiesto.
func (e ociEnv) image(t *testing.T, repo, tag string, config string, layers ...string) (string, *httptest.ResponseRecorder) {
	t.Helper()
	e.push(t, repo, e.publish, config)
	for _, l := range layers {
		e.push(t, repo, e.publish, l)
	}
	m := ociManifestOf(config, layers...)
	return m, e.send(t, http.MethodPut, "/v2/equipo/"+repo+"/manifests/"+tag, e.publish, m, "Content-Type", ociManifestType)
}

func (e ociEnv) onDisk(t *testing.T, content string) bool {
	t.Helper()
	h := strings.TrimPrefix(packages.Digest([]byte(content)), "sha256:")
	_, err := os.Stat(filepath.Join(e.dir, "packages", "oci", h[:2], h))
	return err == nil
}

// Nadie obtiene una capa por saber su digest, y lo privado no se distingue de lo que no existe.
func TestContenedoresNoSeDelatan(t *testing.T) {
	e := newOCIEnv(t)
	_, w := e.image(t, "demo", "latest", `{"a":1}`, "secreto de demo")
	expect(t, w, 201)
	secret := packages.Digest([]byte("secreto de demo"))

	// Sin credencial (el desafío, que es lo que docker necesita para ir por el token) y con el token anónimo: igual exista o
	// no, en todo lo que se puede pedir.
	for token, code := range map[string]int{"": 401, "anonimo": 404} {
		for _, tail := range []string{"/manifests/latest", "/blobs/" + secret, "/tags/list"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				private := e.send(t, method, "/v2/equipo/demo"+tail, token, "")
				missing := e.send(t, method, "/v2/equipo/nada"+tail, token, "")
				if private.Code != code || missing.Code != code || private.Body.String() != missing.Body.String() {
					t.Errorf("%s %s %q se distingue: %d %s / %d %s", method, tail, token, private.Code, private.Body, missing.Code, missing.Body)
				}
			}
		}
	}

	// bob publica en otro proyecto y conoce el digest.
	expect(t, e.send(t, http.MethodGet, "/v2/equipo/demo/blobs/"+secret, e.bob, ""), 404)
	expect(t, e.send(t, http.MethodGet, "/v2/equipo/demo/manifests/latest", e.bob, ""), 404)
	// Ni montándola en otra imagen suya (202: súbela), ni nombrándola en un manifiesto.
	expect(t, e.send(t, http.MethodPost, "/v2/equipo/otro/blobs/uploads/?mount="+secret+"&from=equipo/demo", e.bob, ""), 202)
	e.push(t, "otro", e.bob, `{"b":1}`)
	expect(t, e.send(t, http.MethodPut, "/v2/equipo/otro/manifests/latest", e.bob, ociManifestOf(`{"b":1}`, "secreto de demo"), "Content-Type", ociManifestType), 400, "MANIFEST_BLOB_UNKNOWN")
	expect(t, e.send(t, http.MethodGet, "/v2/equipo/otro/blobs/"+secret, e.bob, ""), 404)
	// Subir a la imagen privada de otro contesta como a una que no existe, y no la deja publicar allí.
	e.push(t, "demo", e.bob, `{"b":2}`)
	expect(t, e.send(t, http.MethodPut, "/v2/equipo/demo/manifests/latest", e.bob, ociManifestOf(`{"b":2}`), "Content-Type", ociManifestType), 409)
	// Lo que bob dejó subido no lo ve el proyecto al que no pertenece esa subida.
	expect(t, e.send(t, http.MethodGet, "/v2/equipo/demo/blobs/"+packages.Digest([]byte(`{"b":2}`)), e.read, ""), 404)
	// Un token de solo leer no sube.
	expect(t, e.send(t, http.MethodPost, "/v2/equipo/demo/blobs/uploads/", e.read, ""), 404)
}

// Integridad, números de versión que no se mueven y capas que se guardan una vez y se borran cuando nadie las usa.
func TestContenedoresCapasYEtiquetas(t *testing.T) {
	e := newOCIEnv(t)
	// Lo recibido tiene que ser lo que dice su digest.
	at := e.send(t, http.MethodPost, "/v2/equipo/demo/blobs/uploads/", e.publish, "").Header().Get("Location")
	expect(t, e.send(t, http.MethodPatch, at, e.publish, "abc", "Content-Range", "5-7"), 416)
	expect(t, e.send(t, http.MethodPut, at+"?digest="+packages.Digest([]byte("otra cosa")), e.publish, "abc"), 400, "DIGEST_INVALID")
	expect(t, e.send(t, http.MethodHead, "/v2/equipo/demo/blobs/"+packages.Digest([]byte("otra cosa")), e.publish, ""), 404)

	first, w := e.image(t, "demo", "1.0.0", `{"v":1}`, "base común", "solo la primera")
	expect(t, w, 201)
	digest := w.Header().Get("Docker-Content-Digest")
	got := e.send(t, http.MethodGet, "/v2/equipo/demo/manifests/1.0.0", e.read, "")
	if got.Code != 200 || got.Body.String() != first || got.Header().Get("Content-Type") != ociManifestType || digest != packages.Digest([]byte(first)) {
		t.Fatalf("el manifiesto no vuelve byte a byte: %d %s", got.Code, got.Body)
	}
	part := e.send(t, http.MethodGet, "/v2/equipo/demo/blobs/"+packages.Digest([]byte("solo la primera")), e.read, "", "Range", "bytes=0-3")
	if part.Code != 206 || part.Body.String() != "solo" {
		t.Fatalf("rango: %d %q", part.Code, part.Body)
	}

	// 1.0.0 es un número: no pasa a otra imagen. latest sí.
	_, w = e.image(t, "demo", "1.0.0", `{"v":2}`, "base común")
	// Un «no» firme: con UNKNOWN el cliente lo reintenta, y con «detail» enseña el texto dos veces.
	if body := expect(t, w, 409, `"code":"DENIED"`); strings.Contains(body, "UNKNOWN") || strings.Contains(body, `"detail"`) {
		t.Error(body)
	}
	_, w = e.image(t, "demo", "latest", `{"v":2}`, "base común")
	expect(t, w, 201)
	expect(t, e.send(t, http.MethodPut, "/v2/equipo/demo/manifests/latest", e.publish, first, "Content-Type", ociManifestType), 201)
	expect(t, e.send(t, http.MethodGet, "/v2/equipo/demo/tags/list", e.read, ""), 200, `"tags":["1.0.0","latest"]`)

	// El espacio cuenta cada capa una vez por imagen.
	org, err := store.New(e.pool).GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := store.New(e.pool).SumStoredFileBytes(context.Background(), store.SumStoredFileBytesParams{OrgIds: []uuid.UUID{org.ID}})
	if err != nil {
		t.Fatal(err)
	}
	layers := len(`{"v":1}`) + len(`{"v":2}`) + len("base común") + len("solo la primera")
	if manifests := len(first) + len(ociManifestOf(`{"v":2}`, "base común")); sum.Releases != int64(layers+manifests) {
		t.Errorf("el espacio cuenta %d y son %d", sum.Releases, layers+manifests)
	}

	// Retirar libera lo que solo usaba esa imagen; lo compartido se queda.
	expect(t, e.send(t, http.MethodDelete, "/v2/equipo/demo/manifests/"+digest, e.publish, ""), 202)
	expect(t, e.send(t, http.MethodGet, "/v2/equipo/demo/manifests/1.0.0", e.read, ""), 404)
	if e.onDisk(t, "solo la primera") || !e.onDisk(t, "base común") {
		t.Errorf("tras retirar: propia en disco %v, común en disco %v", e.onDisk(t, "solo la primera"), e.onDisk(t, "base común"))
	}
	// Retirado y con la etiqueta libre, el número sigue sin servir para otra imagen; el mismo contenido sí vuelve.
	_, w = e.image(t, "demo", "1.0.0", `{"v":3}`, "base común")
	expect(t, w, 409)
	_, w = e.image(t, "demo", "1.0.0", `{"v":1}`, "base común", "solo la primera")
	expect(t, w, 201)

	// Lo que quita un agente va a la papelera: sus capas siguen en disco.
	expect(t, e.send(t, http.MethodDelete, "/v2/equipo/demo/manifests/"+digest, e.agent(t, "demo"), ""), 202)
	if !e.onDisk(t, "solo la primera") {
		t.Error("un agente borró la capa para siempre")
	}
}

// El barrido quita lo que se subió y ningún manifiesto usa, pasado un día, y nada de lo que sí se usa.
func TestContenedoresBarrido(t *testing.T) {
	e := newOCIEnv(t)
	_, w := e.image(t, "demo", "latest", `{"s":1}`, "capa en uso")
	expect(t, w, 201)
	e.push(t, "demo", e.publish, "capa que nadie usa")
	e.push(t, "nueva", e.publish, "capa de una imagen que no llegó")
	ctx := context.Background()
	old := time.Now().Add(-48 * time.Hour)
	for _, q := range []string{`UPDATE package_blobs SET touched_at = $1`, `UPDATE package_pending_blobs SET touched_at = $1`, `UPDATE package_manifest_uses SET created_at = $1`} {
		if _, err := e.pool.Exec(ctx, q, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := filepath.WalkDir(filepath.Join(e.dir, "packages", "oci"), func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}
	packages.New(e.pool, e.dir).SweepFiles(ctx)
	if !e.onDisk(t, "capa en uso") || !e.onDisk(t, `{"s":1}`) {
		t.Fatal("el barrido se llevó una capa en uso")
	}
	if e.onDisk(t, "capa que nadie usa") || e.onDisk(t, "capa de una imagen que no llegó") {
		t.Error("el barrido dejó capas que nadie usa")
	}
}

// agent es el token de un agente que mantiene el proyecto.
func (e ociEnv) agent(t *testing.T, project string) string {
	t.Helper()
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
	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: project})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	ana, err := q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := tokens.New(e.pool, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: bot, Name: "agente", Permissions: []authz.Action{authz.PackagePublish}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Un manifiesto de un índice de varias plataformas no se quita mientras el índice viva.
func TestContenedoresIndice(t *testing.T) {
	e := newOCIEnv(t)
	child, w := e.image(t, "demo", packages.Digest([]byte(ociManifestOf(`{"arm":1}`, "capa arm"))), `{"arm":1}`, "capa arm")
	expect(t, w, 201)
	const indexType = "application/vnd.oci.image.index.v1+json"
	index := `{"schemaVersion":2,"mediaType":"` + indexType + `","manifests":[{"mediaType":"` + ociManifestType + `","digest":"` +
		packages.Digest([]byte(child)) + `","size":` + strconv.Itoa(len(child)) + `}]}`
	expect(t, e.send(t, http.MethodPut, "/v2/equipo/demo/manifests/2.0.0", e.publish, index, "Content-Type", indexType), 201)
	expect(t, e.send(t, http.MethodDelete, "/v2/equipo/demo/manifests/"+packages.Digest([]byte(child)), e.publish, ""), 409)
	expect(t, e.send(t, http.MethodDelete, "/v2/equipo/demo/manifests/"+packages.Digest([]byte(index)), e.publish, ""), 202)
	expect(t, e.send(t, http.MethodDelete, "/v2/equipo/demo/manifests/"+packages.Digest([]byte(child)), e.publish, ""), 202)
	if e.onDisk(t, "capa arm") {
		t.Error("la capa sigue en disco")
	}
}

// La página de un chart de Helm manda usar helm: docker no sabe bajarlo.
func TestContenedoresChartSeBajaConHelm(t *testing.T) {
	e := newOCIEnv(t)
	const config = `{"name":"demo","version":"1.0.0"}`
	e.push(t, "demo", e.publish, config)
	e.push(t, "demo", e.publish, "chart")
	m := strings.Replace(ociManifestOf(config, "chart"), `"config":{"mediaType":"application/octet-stream"`, `"config":{"mediaType":"application/vnd.cncf.helm.config.v1+json"`, 1)
	expect(t, e.send(t, http.MethodPut, "/v2/equipo/demo/manifests/1.0.0", e.publish, m, "Content-Type", ociManifestType), 201)
	if _, err := e.pool.Exec(t.Context(), `UPDATE projects SET visibility = $1`, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	body := expect(t, e.send(t, http.MethodGet, "/equipo/demo/paquetes/oci/demo", "", ""), 200, "helm pull oci://localhost:8080/equipo/demo --version 1.0.0 --plain-http")
	if strings.Contains(body, "docker pull") {
		t.Fatal(body)
	}
}
