package api_test

// Exportar e importar issues por la API: quién puede, con qué credencial, y cada negativa.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issueexport"
	"jighub/internal/issueload"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type mudanza struct {
	*fixture
	exp  *issueexport.Service
	load *issueload.Service
	eva  store.User    // mantiene cerrado y destino
	dest store.Project // sin issues
}

const (
	origen  = "/api/v1/projects/acme/cerrado"
	destino = "/api/v1/projects/acme/destino"
)

func conMudanza(t *testing.T) *mudanza {
	t.Helper()
	ctx := context.Background()
	f := &mudanza{fixture: setup(t)}
	q := store.New(db.Joined{Pool: f.pool})
	az := authz.New(q)
	c := conv.New(f.pool, q)
	iss := issues.New(f.pool, q, c, labels.New(q, c))
	dir := t.TempDir()
	f.exp = &issueexport.Service{Pool: f.pool, Q: q, Authz: az, Conv: c, Issues: iss, Audit: audit.New(q), Dir: dir, BaseURL: "https://hub.example.com",
		Enqueue: func(context.Context, uuid.UUID) error { return nil }}
	f.load = &issueload.Service{Pool: f.pool, Q: q, Authz: az, Conv: c, Audit: audit.New(q), Dir: dir,
		Enqueue: func(context.Context, uuid.UUID, string) error { return nil }}
	f.a.SetIssueFiles(api.IssueFileTools{
		Exports: func() *issueexport.Service { return f.exp },
		Loads:   func() *issueload.Service { return f.load },
		Slot:    func(uuid.UUID, uuid.UUID, string) (func(), bool) { return func() {}, true },
		Body:    func(_ http.ResponseWriter, r io.Reader) io.Reader { return r },
		MaxBody: 1 << 20,
	})
	var err error
	if f.dest, err = f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "destino", Name: "Destino", JigdProject: "destino", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if f.eva, err = f.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.eva.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	f.role(t, f.priv, f.eva, "maintainer")
	f.role(t, f.dest, f.eva, "maintainer")
	f.role(t, f.dest, f.ana, "maintainer")
	cp := conv.Project{ID: f.priv.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: "cerrado"}
	if _, err := iss.Create(ctx, cp, conv.User(f.ana.ID, "ana"), issues.CreateInput{Title: "Falla al entrar", Body: "Al pulsar Entrar."}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *mudanza) role(t *testing.T, p store.Project, u store.User, role string) {
	t.Helper()
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func (f *mudanza) own(t *testing.T, u store.User, perms ...authz.Action) string {
	t.Helper()
	return f.token(t, u, u, perms...)
}

// do es una petición con el cuerpo y el tipo que se digan; devuelve la respuesta entera.
func (f *mudanza) do(method, path, token, contentType string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.RemoteAddr = "198.51.100.3:5555"
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

func object(w *httptest.ResponseRecorder) map[string]any {
	var obj map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &obj)
	return obj
}

func (f *mudanza) want(t *testing.T, method, path, token string, status int, code string) {
	t.Helper()
	ct := ""
	if method == "POST" && strings.HasSuffix(path, "/issue-imports") {
		ct = "application/zip"
	}
	w := f.do(method, path, token, ct, nil)
	if w.Code != status || code != "" && errCode(object(w)) != code {
		t.Errorf("%s %s: %d %s; se esperaba %d %s", method, path, w.Code, w.Body.String(), status, code)
	}
}

// exported pide una exportación de cerrado con ese token, la prepara y devuelve su id.
func (f *mudanza) exported(t *testing.T, token string) string {
	t.Helper()
	w := f.do("POST", origen+"/issue-exports", token, "", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("pedir: %d %s", w.Code, w.Body.String())
	}
	id := object(w)["id"].(string)
	if err := f.exp.Run(context.Background(), uuid.MustParse(id)); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *mudanza) zip(t *testing.T, token string) []byte {
	t.Helper()
	id := f.exported(t, token)
	w := f.do("GET", origen+"/issue-exports/"+id+"/file", token, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("descargar: %d %s", w.Code, w.Body.String())
	}
	return w.Body.Bytes()
}

// uploaded sube el archivo a destino, lo comprueba y devuelve su id.
func (f *mudanza) uploaded(t *testing.T, token string, file []byte) string {
	t.Helper()
	w := f.do("POST", destino+"/issue-imports", token, "application/zip", file)
	if w.Code != http.StatusCreated {
		t.Fatalf("subir: %d %s", w.Code, w.Body.String())
	}
	id := object(w)["id"].(string)
	if err := f.load.Run(context.Background(), uuid.MustParse(id)); err != nil {
		t.Fatal(err)
	}
	return id
}

func exportRoutes(base, id string) [][2]string {
	return [][2]string{{"GET", base + "/issue-exports"}, {"POST", base + "/issue-exports"},
		{"GET", base + "/issue-exports/" + id}, {"GET", base + "/issue-exports/" + id + "/file"}}
}

func importRoutes(base, id string) [][2]string {
	return [][2]string{{"GET", base + "/issue-imports"}, {"POST", base + "/issue-imports"}, {"GET", base + "/issue-imports/" + id},
		{"POST", base + "/issue-imports/" + id + "/confirm"}, {"POST", base + "/issue-imports/" + id + "/assignees"}, {"DELETE", base + "/issue-imports/" + id}}
}

func (f *mudanza) refused(t *testing.T, token string, routes [][2]string, status int, code string) {
	t.Helper()
	for _, x := range routes {
		f.want(t, x[0], x[1], token, status, code)
	}
}

func (f *mudanza) rows(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestArchivoDeIssuesPorAPIIdaYVuelta(t *testing.T) {
	f := conMudanza(t)
	tok := f.own(t, f.ana, authz.IssuesExport, authz.IssuesImport)
	id := f.exported(t, tok)
	if w := f.do("GET", origen+"/issue-exports/"+id, tok, "", nil); w.Code != 200 || object(w)["state"] != "ready" {
		t.Fatalf("estado: %d %s", w.Code, w.Body.String())
	}
	w := f.do("GET", origen+"/issue-exports/"+id+"/file", tok, "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" || !strings.Contains(w.Header().Get("Content-Disposition"), "issues-acme-cerrado-") ||
		!strings.Contains(w.Header().Get("Cache-Control"), "no-store") || !bytes.HasPrefix(w.Body.Bytes(), []byte("PK")) {
		t.Fatalf("descarga: %d %v", w.Code, w.Header())
	}
	load := f.uploaded(t, tok, w.Body.Bytes())
	if w := f.do("GET", destino+"/issue-imports/"+load, tok, "", nil); object(w)["state"] != "checked" || object(w)["own"] != true {
		t.Fatalf("comprobado: %s", w.Body.String())
	}
	f.want(t, "POST", destino+"/issue-imports/"+load+"/confirm", tok, 200, "")
	if err := f.load.Run(context.Background(), uuid.MustParse(load)); err != nil {
		t.Fatal(err)
	}
	if n := f.rows(t, "SELECT count(*) FROM issues WHERE project_id = $1", f.dest.ID); n != 1 {
		t.Errorf("entraron %d issues", n)
	}
	// Cada paso de la persona queda en la auditoría con el token que lo hizo.
	for _, action := range []string{audit.IssueExportRequested, audit.IssueExportDownloaded, audit.IssueLoadUploaded, audit.IssueLoadConfirmed} {
		if n := f.rows(t, "SELECT count(*) FROM audit_events WHERE action = $1 AND token_id IS NOT NULL", action); n == 0 {
			t.Errorf("%s no quedó en la auditoría con su token", action)
		}
	}
}

func TestArchivoDeIssuesPideSuPermisoPropio(t *testing.T) {
	f := conMudanza(t)
	id := uuid.NewString()
	// Todo lo que un token podía llevar hasta ahora, en manos de quien mantiene: no basta.
	all := f.own(t, f.ana, authz.TokenGrantable...)
	f.refused(t, all, exportRoutes(origen, id), 403, "forbidden")
	f.refused(t, all, importRoutes(destino, id), 403, "forbidden")
	// Uno no vale por el otro.
	f.refused(t, f.own(t, f.ana, authz.IssuesExport), importRoutes(destino, id), 403, "forbidden")
	f.refused(t, f.own(t, f.ana, authz.IssuesImport), exportRoutes(origen, id), 403, "forbidden")
	f.refused(t, "", exportRoutes(origen, id), 401, "unauthorized")
	f.refused(t, "", importRoutes(destino, id), 401, "unauthorized")
	if n := f.rows(t, "SELECT count(*) FROM audit_events WHERE action = $1", audit.AccessDenied); n == 0 {
		t.Error("las negativas no quedaron en la auditoría")
	}
}

func TestArchivoDeIssuesNingunAlcanceLoTraeDeRegalo(t *testing.T) {
	for _, act := range append(slices.Clone(authz.PersonalOnly), authz.IssuesExport, authz.IssuesImport) {
		if slices.Contains(authz.TokenGrantable, act) {
			t.Errorf("%s está en TokenGrantable: lo podría pedir una aplicación OAuth", act)
		}
		if _, ok := oauthsrv.ParseScopes(string(authz.ProjectSettings) + " " + string(act)); ok {
			t.Errorf("OAuth admite el alcance %s", act)
		}
		if _, err := citrust.NormalizePermissions([]authz.Action{act}); err == nil {
			t.Errorf("una política de CI admite %s", act)
		}
	}
}

func TestArchivoDeIssuesSoloElTokenPersonalDeSuTitular(t *testing.T) {
	f := conMudanza(t)
	ctx := context.Background()
	id := uuid.NewString()
	// Al emitir: ni para un agente ni la administración en nombre de otro.
	for _, act := range authz.PersonalOnly {
		if _, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.bot, Name: "t", Permissions: []authz.Action{act}}); err == nil {
			t.Errorf("se emitió %s a un agente", act)
		}
		admin := f.caller(f.beto)
		admin.Actor.Admin = true
		if _, _, err := f.tok.Create(ctx, admin, tokens.CreateInput{Owner: f.ana, Name: "t", Permissions: []authz.Action{act}}); err == nil {
			t.Errorf("la administración emitió %s para otra persona", act)
		}
	}
	// Los marcados tampoco los pone la administración en nombre de otro.
	admin := f.caller(f.beto)
	admin.Actor.Admin = true
	if _, _, err := f.tok.Create(ctx, admin, tokens.CreateInput{Owner: f.ana, Name: "t", Permissions: []authz.Action{authz.IssuesExport}}); err == nil {
		t.Error("la administración emitió issues.export para otra persona")
	}
	// Un token de CI o de runner es un JWT para jigd, o cualquier cosa que no sea jh_…: la API no lo acepta.
	f.refused(t, "eyJhbGciOiJFZERTQSJ9.eyJzdWIiOiJjaSJ9.firma", exportRoutes(origen, id), 401, "invalid_token")
	f.refused(t, "eyJhbGciOiJFZERTQSJ9.eyJzdWIiOiJjaSJ9.firma", importRoutes(destino, id), 401, "invalid_token")
}

// Un agente exporta e importa solo con el permiso marcado y mientras quien responde por él pueda.
func TestArchivoDeIssuesConTokenDeAgente(t *testing.T) {
	f := conMudanza(t)
	f.role(t, f.priv, f.bot, "contributor")
	f.role(t, f.dest, f.bot, "contributor")
	sin := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	f.refused(t, sin, exportRoutes(origen, uuid.NewString()), 403, "forbidden")
	f.refused(t, sin, importRoutes(destino, uuid.NewString()), 403, "forbidden")

	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.IssuesExport, authz.IssuesImport)
	up := f.uploaded(t, bot, f.zip(t, bot))
	if w := f.do("POST", destino+"/issue-imports/"+up+"/confirm", bot, "", nil); w.Code != http.StatusOK {
		t.Fatalf("confirmar: %d %s", w.Code, w.Body.String())
	}
	if err := f.load.Run(context.Background(), uuid.MustParse(up)); err != nil {
		t.Fatal(err)
	}
	if n := f.rows(t, "SELECT count(*) FROM issues WHERE project_id = $1", f.dest.ID); n != 1 {
		t.Errorf("issues importados por el agente: %d", n)
	}

	// Quien responde por él deja de mantener el origen: ni pide ni baja, y lo ya encolado falla.
	w := f.do("POST", origen+"/issue-exports", bot, "", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("pedir: %d %s", w.Code, w.Body.String())
	}
	id := object(w)["id"].(string)
	f.role(t, f.priv, f.ana, "contributor")
	if err := f.exp.Run(context.Background(), uuid.MustParse(id)); err != nil {
		t.Fatal(err)
	}
	if n := f.rows(t, "SELECT count(*) FROM issue_exports WHERE id = $1 AND state = 'failed'", uuid.MustParse(id)); n != 1 {
		t.Error("se preparó sin que el responsable pudiera")
	}
	f.refused(t, bot, exportRoutes(origen, id), 403, "forbidden")
}

// appOAuth autentica como lo haría el servidor OAuth si una aplicación lograra el alcance.
type appOAuth struct{ who store.User }

func (o appOAuth) Authenticate(context.Context, string, string) (tokens.Principal, error) {
	scope := authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.IssuesExport: true, authz.IssuesImport: true, authz.ProjectRead: true}}
	return tokens.Principal{Actor: authz.ActorOf(o.who).WithToken(scope), Audience: tokens.AudienceAPI,
		Token: store.ApiToken{ID: scope.ID, UserID: o.who.ID, Prefix: tokens.PrefixOAuthAccess}}, nil
}

func TestArchivoDeIssuesNiOAuthNiMCP(t *testing.T) {
	f := conMudanza(t)
	id := uuid.NewString()
	f.tok.OAuth = appOAuth{f.ana}
	f.refused(t, tokens.PrefixOAuthAccess+"app", exportRoutes(origen, id), 403, "forbidden")
	f.refused(t, tokens.PrefixOAuthAccess+"app", importRoutes(destino, id), 403, "forbidden")

	// /mcp llama a la API por dentro, también con un token personal que sí los lleva.
	raw := f.own(t, f.ana, authz.IssuesExport, authz.IssuesImport)
	pr, err := f.tok.Authenticate(context.Background(), raw, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range append(exportRoutes(origen, id), importRoutes(destino, id)...) {
		req := httptest.NewRequest(x[0], x[1], nil)
		req = req.WithContext(api.Internal(req.Context(), pr, "198.51.100.3"))
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("por dentro %s %s: %d %s", x[0], x[1], w.Code, w.Body.String())
		}
	}
}

func TestArchivoDeIssuesQuienNoMantiene(t *testing.T) {
	f := conMudanza(t)
	id := uuid.NewString()
	// Sin acceso al proyecto: como si no existiera.
	beto := f.own(t, f.beto, authz.IssuesExport, authz.IssuesImport)
	f.refused(t, beto, exportRoutes(origen, id), 404, "not_found")
	f.refused(t, beto, importRoutes(destino, id), 404, "not_found")
	// Contribuye pero no mantiene.
	f.role(t, f.priv, f.beto, "contributor")
	f.role(t, f.dest, f.beto, "contributor")
	reads := f.own(t, f.beto, authz.IssuesExport, authz.IssuesImport, authz.ProjectRead)
	f.refused(t, reads, exportRoutes(origen, id), 403, "forbidden")
	f.refused(t, reads, importRoutes(destino, id), 403, "forbidden")
}

func TestArchivoDeIssuesOtroProyectoUOrganizacion(t *testing.T) {
	f := conMudanza(t)
	ctx := context.Background()
	id := uuid.NewString()
	// Un token limitado a destino no alcanza cerrado.
	_, row, err := f.tok.Create(ctx, f.caller(f.ana), tokensIn(f.ana, f.dest.ID, authz.IssuesExport))
	if err != nil {
		t.Fatal(err)
	}
	if len(row.ProjectIds) != 1 {
		t.Fatalf("el token no quedó limitado: %v", row.ProjectIds)
	}
	limited, _, err := f.tok.Create(ctx, f.caller(f.ana), tokensIn(f.ana, f.dest.ID, authz.IssuesExport, authz.IssuesImport))
	if err != nil {
		t.Fatal(err)
	}
	f.refused(t, limited, exportRoutes(origen, id), 404, "not_found")
	f.refused(t, limited, importRoutes(origen, id), 404, "not_found")

	org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "ajeno", Name: "Ajeno", JigdProject: "ajeno", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	mine := f.own(t, f.ana, authz.IssuesExport, authz.IssuesImport)
	f.refused(t, mine, exportRoutes("/api/v1/projects/otra/ajeno", id), 404, "not_found")
	f.refused(t, mine, importRoutes("/api/v1/projects/otra/ajeno", id), 404, "not_found")
	// La exportación de un proyecto no se pide por la ruta de otro.
	export := f.exported(t, mine)
	f.want(t, "GET", destino+"/issue-exports/"+export, mine, 404, "not_found")
	f.want(t, "GET", destino+"/issue-exports/"+export+"/file", mine, 404, "not_found")
}

func TestArchivoDeIssuesTokenRevocadoOCaducado(t *testing.T) {
	f := conMudanza(t)
	ctx := context.Background()
	id := uuid.NewString()
	create := func() (string, store.ApiToken) {
		raw, row, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "t",
			Permissions: []authz.Action{authz.IssuesExport, authz.IssuesImport}})
		if err != nil {
			t.Fatal(err)
		}
		return raw, row
	}
	revoked, row := create()
	if err := f.tok.Revoke(ctx, f.caller(f.ana), row.ID); err != nil {
		t.Fatal(err)
	}
	expired, old := create()
	if _, err := f.pool.Exec(ctx, "UPDATE api_tokens SET created_at = $2, expires_at = $3 WHERE id = $1", old.ID,
		time.Now().Add(-48*time.Hour), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{revoked, expired} {
		f.refused(t, tok, exportRoutes(origen, id), 401, "invalid_token")
		f.refused(t, tok, importRoutes(destino, id), 401, "invalid_token")
	}
}

func TestArchivoDeIssuesAjeno(t *testing.T) {
	f := conMudanza(t)
	ana := f.own(t, f.ana, authz.IssuesExport, authz.IssuesImport)
	eva := f.own(t, f.eva, authz.IssuesExport, authz.IssuesImport)
	export := f.exported(t, ana)
	f.want(t, "GET", origen+"/issue-exports/"+export, eva, 404, "not_found")
	f.want(t, "GET", origen+"/issue-exports/"+export+"/file", eva, 404, "not_found")
	if w := f.do("GET", origen+"/issue-exports", eva, "", nil); w.Code != 200 || strings.Contains(w.Body.String(), export) {
		t.Errorf("eva ve la exportación de ana: %d %s", w.Code, w.Body.String())
	}

	load := f.uploaded(t, ana, f.zip(t, eva))
	// Otra persona que mantiene la ve y la puede descartar, como en la web, pero no confirmarla.
	f.want(t, "POST", destino+"/issue-imports/"+load+"/confirm", eva, 404, "not_found")
	if w := f.do("GET", destino+"/issue-imports/"+load, eva, "", nil); w.Code != 200 || object(w)["own"] != false {
		t.Errorf("ver: %d %s", w.Code, w.Body.String())
	}
	f.want(t, "DELETE", destino+"/issue-imports/"+load, eva, 204, "")
}

func TestArchivoDeIssuesNoConSSOObligatorio(t *testing.T) {
	f := conMudanza(t)
	ctx := context.Background()
	ana := f.own(t, f.ana, authz.IssuesExport, authz.IssuesImport)
	load := f.uploaded(t, ana, f.zip(t, ana))
	export := f.exported(t, ana) // después de f.zip: una exportación nueva caduca las anteriores de quien la pide
	sso := func(on bool) {
		if err := f.q.SetOrgRequireSSO(ctx, store.SetOrgRequireSSOParams{ID: f.org.ID, RequireSso: on}); err != nil {
			t.Fatal(err)
		}
	}
	sso(true)
	// Todas, también descargar lo que ya estaba listo y confirmar lo que ya estaba comprobado.
	f.refused(t, ana, exportRoutes(origen, export), 403, "sso_required")
	f.refused(t, ana, importRoutes(destino, load), 403, "sso_required")
	if n := f.rows(t, "SELECT count(*) FROM issue_file_imports WHERE state = 'checked'"); n != 1 {
		t.Errorf("el archivo subido cambió de estado: %d", n)
	}
	sso(false)
	f.want(t, "GET", origen+"/issue-exports/"+export+"/file", ana, 200, "")
}

func TestArchivoDeIssuesProyectoArchivado(t *testing.T) {
	f := conMudanza(t)
	ctx := context.Background()
	ana := f.own(t, f.ana, authz.IssuesExport, authz.IssuesImport)
	load := f.uploaded(t, ana, f.zip(t, ana))
	if _, err := f.pool.Exec(ctx, "UPDATE projects SET archived_at = now() WHERE id IN ($1, $2)", f.priv.ID, f.dest.ID); err != nil {
		t.Fatal(err)
	}
	// Exportar sigue valiendo, lleve o no el token project.read.
	f.zip(t, ana)
	f.zip(t, f.own(t, f.ana, authz.IssuesExport, authz.ProjectRead))
	for _, tok := range []string{ana, f.own(t, f.ana, authz.IssuesImport, authz.ProjectRead)} {
		f.want(t, "POST", destino+"/issue-imports", tok, 403, "project_archived")
		f.want(t, "POST", destino+"/issue-imports/"+load+"/confirm", tok, 403, "project_archived")
		f.want(t, "DELETE", destino+"/issue-imports/"+load, tok, 403, "project_archived")
	}
}

func TestArchivoDeIssuesSoloElZipComoCuerpo(t *testing.T) {
	f := conMudanza(t)
	tok := f.own(t, f.ana, authz.IssuesImport)
	if w := f.do("POST", destino+"/issue-imports", tok, "multipart/form-data; boundary=x", []byte("x")); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("un formulario: %d", w.Code)
	}
	if w := f.do("POST", destino+"/issue-imports", tok, "application/zip", make([]byte, 2<<20)); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("más grande que el tope: %d %s", w.Code, w.Body.String())
	}
	if n := f.rows(t, "SELECT count(*) FROM issue_file_imports"); n != 0 {
		t.Errorf("quedaron %d archivos", n)
	}
}
