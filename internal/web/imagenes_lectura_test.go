package web_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/conv"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Con JIGHUB_ISSUE_IMAGES apagado (lo de fábrica) las imágenes y adjuntos que ya hay, como los de una migración, se leen por
// la web, la API y MCP con los mismos permisos y la misma cuarentena; subir sigue sin poderse.
func TestCopiasSeLeenConLaSubidaApagada(t *testing.T) {
	w := newWikiEnv(t)
	ctx := rls.Maintenance(context.Background(), "prueba: copias de una migración")
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	cid := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE subject_kind = 'issue' AND role = 'description'`))
	ana := mustUser(t, w.env, "ana")
	picture, attached := photo(t), []byte("registro privado")
	img, err := conv.AddIssueImage(ctx, w.q, w.project.ID, ana.ID, "image/jpeg", picture)
	if err != nil {
		t.Fatal(err)
	}
	file := uuid.New()
	if err := w.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: file, ProjectID: w.project.ID, CommentID: cid,
		UploaderID: ana.ID, Data: attached, FileName: "registro.log"}); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `UPDATE issue_images SET comment_id = $2 WHERE id = $1`, img, cid)
	w.sql(t, `UPDATE conv_comments SET body = $2 WHERE id = $1`, cid,
		"![captura](-/imagen/"+img.String()+") [registro.log](-/archivo/"+file.String()+")")

	org, err := w.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "ajena", Name: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := w.q.CreateUser(ctx, store.CreateUserParams{Handle: "zoe", DisplayName: "zoe"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: other.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "suyo", Name: "suyo", JigdProject: "zoe-suyo", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	zoe := w.loginAs(t, "zoe")
	anaToken := w.as(w.ana).newToken(t, "de-ana", "project.read")
	anaWrites := w.as(w.ana).newToken(t, "de-ana-comenta", "project.read", "project.comment")
	leoToken := w.as(w.leo).newToken(t, "de-leo", "project.read")
	zoeToken := w.as(zoe).newToken(t, "de-zoe", "project.read")

	api := func(method, path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+"/api/v1/projects/"+path, strings.NewReader(`{"content_base64":"aGk="}`))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		w.h.ServeHTTP(res, r)
		return res
	}
	read := func(project string, id uuid.UUID, token string) *httptest.ResponseRecorder {
		return api(http.MethodGet, project+"/issue-images/"+id.String(), token)
	}
	ts := httptest.NewServer(w.h)
	t.Cleanup(ts.Close)
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(context.Background(),
			&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	anaMCP, leoMCP, zoeMCP := connect(anaToken), connect(leoToken), connect(zoeToken)
	// get devuelve lo que entrega la herramienta: los bytes, lo dicho y si se negó.
	get := func(s *mcp.ClientSession, name string, args map[string]any) (got []byte, said string, refused bool) {
		t.Helper()
		res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for _, c := range res.Content {
			switch c := c.(type) {
			case *mcp.TextContent:
				text.WriteString(c.Text)
			case *mcp.ImageContent:
				got = c.Data
			case *mcp.EmbeddedResource:
				got = c.Resource.Blob
			}
		}
		return got, text.String(), res.IsError
	}
	asset := func(id uuid.UUID) map[string]any { return map[string]any{"project": "equipo/jig", "id": id.String()} }

	// Público: se lee. Así las negativas de abajo no salen de una ruta mal puesta.
	for _, token := range []string{"", anaToken} {
		if res := read("equipo/jig", img, token); res.Code != http.StatusOK || !bytes.Equal(res.Body.Bytes(), picture) || res.Header().Get("Content-Type") != "image/jpeg" {
			t.Errorf("imagen: %d %v", res.Code, res.Header())
		}
		res := read("equipo/jig", file, token)
		h := res.Header()
		if res.Code != http.StatusOK || !bytes.Equal(res.Body.Bytes(), attached) || h.Get("Content-Type") != "application/octet-stream" ||
			!strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("adjunto: %d %v", res.Code, h)
		}
	}

	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	for _, c := range []struct {
		id   uuid.UUID
		data []byte
	}{{img, picture}, {file, attached}} {
		if res := read("equipo/jig", c.id, anaToken); res.Code != http.StatusOK {
			t.Errorf("privado, ana: %d", res.Code)
		}
		for who, token := range map[string]string{"sin token": "", "leo": leoToken, "zoe": zoeToken} {
			if res := read("equipo/jig", c.id, token); res.Code != http.StatusNotFound {
				t.Errorf("privado, %s por la API: %d", who, res.Code)
			}
		}
		if res := read("ajena/suyo", c.id, zoeToken); res.Code != http.StatusNotFound {
			t.Errorf("zoe en su proyecto: %d", res.Code)
		}
		if got, said, refused := get(anaMCP, "get_issue_image", asset(c.id)); refused || !bytes.Equal(got, c.data) {
			t.Errorf("privado, ana por MCP: %s", said)
		}
		for who, s := range map[string]*mcp.ClientSession{"leo": leoMCP, "zoe": zoeMCP} {
			if got, said, refused := get(s, "get_issue_image", asset(c.id)); !refused || got != nil {
				t.Errorf("privado, %s por MCP: %s", who, said)
			}
		}
		if got, said, refused := get(zoeMCP, "get_issue_image", map[string]any{"project": "ajena/suyo", "id": c.id.String()}); !refused || got != nil {
			t.Errorf("zoe en su proyecto por MCP: %s", said)
		}
	}
	_, said, _ := get(anaMCP, "get_issue", map[string]any{"project": "equipo/jig", "number": 1})
	for _, want := range []string{"get_issue_image): " + img.String(), "Adjuntos de ese texto (bájalos con get_issue_image): " + file.String()} {
		if !strings.Contains(said, want) {
			t.Errorf("get_issue no dice %q: %s", want, said)
		}
	}

	// Subir sigue sin poderse: ni por la API, ni por la web, ni hay herramienta.
	before := w.count(t, `SELECT count(*) FROM issue_images`)
	if res := api(http.MethodPost, "equipo/jig/issue-images", anaWrites); res.Code != http.StatusNotFound && res.Code != http.StatusMethodNotAllowed {
		t.Errorf("subir por la API: %d", res.Code)
	}
	if res := w.as(w.ana).sube(t, picture); res.Code != http.StatusNotFound && res.Code != http.StatusMethodNotAllowed {
		t.Errorf("subir por la web: %d", res.Code)
	}
	list, err := anaMCP.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "upload_issue_image" {
			t.Error("apagadas no hay upload_issue_image")
		}
	}
	if after := w.count(t, `SELECT count(*) FROM issue_images`); after != before {
		t.Errorf("entró algo: %d, había %d", after, before)
	}

	// En cuarentena no lo lee nadie: el proyecto entero o la pieza sola.
	for _, c := range []struct{ on, off string }{
		{`UPDATE projects SET visibility = 'public', quarantined_at = now() WHERE id = $1`, `UPDATE projects SET quarantined_at = NULL WHERE id = $1`},
		{`UPDATE issue_images SET quarantined_at = now() WHERE project_id = $1`, `UPDATE issue_images SET quarantined_at = NULL WHERE project_id = $1`},
	} {
		w.sql(t, c.on, w.project.ID)
		for _, id := range []uuid.UUID{img, file} {
			for _, token := range []string{"", anaToken, zoeToken} {
				if res := read("equipo/jig", id, token); res.Code != http.StatusNotFound {
					t.Errorf("cuarentena, API: %d", res.Code)
				}
			}
			if got, said, refused := get(anaMCP, "get_issue_image", asset(id)); !refused || got != nil {
				t.Errorf("cuarentena, MCP: %s", said)
			}
		}
		w.sql(t, c.off, w.project.ID)
	}
}
