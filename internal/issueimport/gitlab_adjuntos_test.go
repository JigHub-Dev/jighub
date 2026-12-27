package issueimport_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/issueimport"
)

// Lo que la API de GitLab niega se baja por la web sin credencial, y solo si el proyecto es público.
func TestGitLabPublicUploadWithoutAccess(t *testing.T) {
	for _, visibility := range []string{"public", "private"} {
		got := &seen{}
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/grupo/proyecto/uploads/"+assetSecret+"/app.bin":
				got.note(r)
				_, _ = io.WriteString(w, "datos")
			case strings.HasSuffix(r.URL.Path, "/app.bin"):
				w.WriteHeader(http.StatusForbidden)
			default:
				_, _ = io.WriteString(w, `{"visibility":"`+visibility+`"}`)
			}
		}))
		defer origin.Close()
		p, err := issueimport.ParseGitLab(origin.URL, "grupo/proyecto")
		if err != nil {
			t.Fatal(err)
		}
		g := issueimport.NewGitLab(assetToken, p)
		g.Hop = http.DefaultTransport
		var body string
		err = g.Attachment(context.Background(), assetSecret+"/app.bin", readInto(&body))
		if visibility == "public" && (err != nil || body != "datos" || got.count() != 1) {
			t.Fatalf("público: %q %v (%v)", body, err, got.uris)
		}
		if visibility == "private" && (!errors.Is(err, issueimport.ErrAttachment) || got.count() != 0) {
			t.Fatalf("privado: %v (%v)", err, got.uris)
		}
		got.noSecrets(t)
	}
}

// Sin token GitLab no da las notas: el resumen dice que esos issues entraron sin sus comentarios.
func TestGitLabWithoutTokenSaysCommentsAreMissing(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	f.private = true
	run := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	said := strings.Join(run.Omitted, "\n")
	if !strings.Contains(said, "2 issues") || !strings.Contains(said, "token") {
		t.Fatalf("avisos = %q", said)
	}
}
