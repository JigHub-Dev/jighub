package migrate_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/migrate"
	"jighub/internal/releases"
)

// Los adjuntos de GitHub se piden por su id a la API y se guardan como los de Gitea; repetir la migración no duplica.
func TestGitHubBringsReleaseFiles(t *testing.T) {
	e := newEnv(t)
	e.mirror.shas[3] = shaRelOne
	e.gh.releases[0]["assets"] = []any{
		map[string]any{"id": 1, "name": "app.bin", "size": 4, "state": "uploaded", "browser_download_url": "https://otro.invalid/robar"},
		map[string]any{"id": 2, "name": "a-medias.bin", "size": 9, "state": "open"},
		map[string]any{"id": 3, "name": "corto.bin", "size": 10, "state": "uploaded"},
	}
	inner := e.gh.srv.Config.Handler
	e.gh.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/releases/assets/") {
			if r.Header.Get("Authorization") != "Bearer ghp_SECRETO-DE-PRUEBA" || r.Header.Get("Accept") != "application/octet-stream" {
				t.Errorf("cabeceras: %v", r.Header)
			}
			_, _ = io.WriteString(w, "hola")
			return
		}
		inner.ServeHTTP(w, r)
	})
	req := e.existing(migrate.PieceReleases)
	req.Token = "ghp_SECRETO-DE-PRUEBA"
	for range 2 {
		m := e.start(req)
		e.run(m.ID)
		if got := e.get(m.ID); got.State != migrate.StDone {
			t.Fatalf("migración: %s %s", got.State, got.Error)
		}
		rel, err := e.svc.Releases.Get(e.ctx, e.proj.ID, "v1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		files, err := e.svc.Releases.Attachments(e.ctx, rel.ID)
		if err != nil {
			t.Fatal(err)
		}
		assets, err := e.svc.Releases.Assets(e.ctx, rel.ID)
		if err != nil || len(assets) != len(releases.Formats) {
			t.Fatalf("los archivos del código quedan pedidos: %+v %v", assets, err)
		}
		e.svc.Releases.Wait()
		if len(files) != 1 || files[0].Name != "app.bin" || files[0].Size != 4 {
			t.Fatalf("adjuntos: %+v %v", files, e.notes(m.ID))
		}
		if s := e.step(m.ID, migrate.PieceReleases); !strings.Contains(s.Detail, "2 adjuntos sin traer") {
			t.Errorf("resumen: %q %v", s.Detail, e.notes(m.ID))
		}
	}
}
