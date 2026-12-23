package web_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Por MCP pide lo mismo que por la API, y apagadas no hay herramienta.
func TestIssueImagenesPorMCP(t *testing.T) {
	ctx := context.Background()
	connect := func(w *wikiEnv, token string) *mcp.ClientSession {
		t.Helper()
		ts := httptest.NewServer(w.h)
		t.Cleanup(ts.Close)
		s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	listed := func(s *mcp.ClientSession, name string) bool {
		t.Helper()
		list, err := s.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range list.Tools {
			if tool.Name == name {
				return true
			}
		}
		return false
	}
	call := func(s *mcp.ClientSession, name string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}
	const project = "equipo/jig"
	upload := func(s *mcp.ClientSession, data []byte) (string, bool) {
		t.Helper()
		return call(s, "upload_issue_image", map[string]any{"project": project, "content_base64": base64.StdEncoding.EncodeToString(data)})
	}

	off := newWikiEnv(t)
	apagadas := connect(off, off.as(off.carla).newToken(t, "apagadas", "project.comment"))
	if listed(apagadas, "upload_issue_image") {
		t.Error("apagadas no hay upload_issue_image")
	}
	if !listed(apagadas, "get_issue_image") {
		t.Error("apagadas se sigue leyendo lo que ya hay: falta get_issue_image")
	}

	w := newWikiEnv(t, conImagenes)
	carla := connect(w, w.as(w.carla).newToken(t, "comentar", "project.comment", "project.read"))
	for _, name := range []string{"upload_issue_image", "get_issue_image"} {
		if !listed(carla, name) {
			t.Fatalf("falta %s", name)
		}
	}
	count := func() int { return w.count(t, `SELECT count(*) FROM issue_images`) }
	refused := func(s *mcp.ClientSession, data []byte, why string) {
		t.Helper()
		before := count()
		if out, bad := upload(s, data); !bad {
			t.Errorf("%s: entró: %s", why, out)
		}
		if got := count(); got != before {
			t.Errorf("%s: se guardó una fila", why)
		}
	}

	refused(connect(w, w.as(w.carla).newToken(t, "leer", "project.read")), photo(t), "token de solo lectura")
	refused(carla, []byte("<svg onload=alert(1)>"), "no es una imagen")
	refused(carla, make([]byte, 5<<20), "más de 4 MB")
	if out, bad := call(carla, "upload_issue_image", map[string]any{"project": project, "content_base64": "esto no es base64"}); !bad || count() != 0 {
		t.Errorf("base64 roto: %s", out)
	}

	out, bad := upload(carla, photo(t))
	if bad || !strings.Contains(out, "![imagen](-/imagen/") {
		t.Fatalf("subir: %s", out)
	}
	markdown := out[strings.Index(out, "![imagen]("):]
	if res, bad := call(carla, "open_issue", map[string]any{"project": project, "title": "Con captura", "body": markdown}); bad {
		t.Fatalf("abrir: %s", res)
	}
	if w.count(t, `SELECT count(*) FROM issue_images WHERE comment_id IS NOT NULL`) != 1 {
		t.Error("no quedó publicada")
	}

	// get_issue dice qué imágenes enseña el texto y get_issue_image la entrega.
	id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(markdown), "![imagen](-/imagen/"), ")")
	if res, bad := call(carla, "get_issue", map[string]any{"project": project, "number": 1}); bad || !strings.Contains(res, "get_issue_image): "+id) {
		t.Errorf("get_issue no nombra la imagen: %s", res)
	}
	ver := func(s *mcp.ClientSession, id string) (*mcp.ImageContent, string, bool) {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "get_issue_image", Arguments: map[string]any{"project": project, "id": id}})
		if err != nil {
			t.Fatal(err)
		}
		var img *mcp.ImageContent
		var said strings.Builder
		for _, c := range res.Content {
			switch c := c.(type) {
			case *mcp.ImageContent:
				img = c
			case *mcp.TextContent:
				said.WriteString(c.Text)
			}
		}
		return img, said.String(), res.IsError
	}
	unseen := func(s *mcp.ClientSession, id, why string) {
		t.Helper()
		if img, said, bad := ver(s, id); !bad || img != nil {
			t.Errorf("%s: se entregó: %s", why, said)
		}
	}
	if img, said, bad := ver(carla, id); bad || img == nil || len(img.Data) == 0 || !strings.HasPrefix(img.MIMEType, "image/") || !strings.Contains(said, "contenido ajeno") {
		t.Fatalf("ver: %s", said)
	}
	unseen(carla, "../../issues/1", "no es un identificador")

	// Más grande que el tope no se entrega.
	w.sql(t, `CREATE TABLE antes AS SELECT id, data FROM issue_images WHERE id = $1`, id)
	w.sql(t, `UPDATE issue_images SET data = convert_to(repeat('x', 3145729), 'UTF8') WHERE id = $1`, id)
	unseen(carla, id, "demasiado grande")
	w.sql(t, `UPDATE issue_images i SET data = a.data FROM antes a WHERE a.id = i.id`)

	// Sin publicar, solo quien la subió.
	mia, bad := upload(carla, photo(t))
	if bad {
		t.Fatalf("subir: %s", mia)
	}
	suelta := strings.TrimSuffix(mia[strings.Index(mia, "-/imagen/"):], ")")
	if _, said, bad := ver(carla, suelta); bad {
		t.Errorf("quien la subió no la ve: %s", said)
	}
	leo := connect(w, w.as(w.leo).newToken(t, "ajeno", "project.comment", "project.read"))
	unseen(leo, suelta, "sin publicar y ajena")

	// El tope por hora es el de la web.
	user := mustUser(t, w.env, "carla")
	w.sql(t, `INSERT INTO issue_images (project_id, uploader_id, mime, data) SELECT $1, $2, 'image/png', '\x00' FROM generate_series(1, 60)`, w.project.ID, user.ID)
	refused(carla, photo(t), "tope por hora")
	w.sql(t, `DELETE FROM issue_images WHERE comment_id IS NULL`)

	// Bloqueada en el proyecto no sube.
	w.sql(t, `INSERT INTO project_blocks (project_id, user_id, reason, created_by) VALUES ($1, $2, 'ruido', $2)`, w.project.ID, user.ID)
	refused(carla, photo(t), "bloqueada")

	// El texto oculto no entrega sus imágenes, ni a quien las subió.
	w.sql(t, `DELETE FROM project_blocks WHERE project_id = $1`, w.project.ID)
	w.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT c.project_id, c.subject_kind, c.subject_key, 'hidden', c.id, 'ana' FROM conv_comments c JOIN issue_images i ON i.comment_id = c.id WHERE i.id = $1`, id)
	unseen(carla, id, "texto oculto")
	w.sql(t, `DELETE FROM conv_moderation WHERE kind = 'hidden' AND comment_id = (SELECT comment_id FROM issue_images WHERE id = $1)`, id)

	// Sin ver el proyecto no sube ni ve.
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	refused(leo, photo(t), "proyecto privado ajeno")
	unseen(leo, id, "proyecto privado ajeno")
}
