package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/tope"
)

// Cinco importaciones contra un origen que no contesta: ninguna ocupa puesto ni memoria mientras espera, así que ninguna hace
// cola y lo demás sigue funcionando.
func TestImportacionesLentasNoFrenanLoDemas(t *testing.T) {
	before := tope.Heavy.Total()
	tope.Heavy.SetTotal(228 << 20)
	t.Cleanup(func() { tope.Heavy.SetTotal(before) })

	var waiting atomic.Int32
	answer := make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/issues"):
			waiting.Add(1)
			<-answer
			_, _ = w.Write([]byte("[]"))
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	defer origin.Close()

	e := newSubEnv(t)
	e.srv.SetGitHubAPI(origin.URL)
	m := e.srv.ImportManager()
	var ids []string
	for range 5 {
		run, err := m.Start(context.Background(), conv.Project{ID: uuid.New(), OrgID: uuid.New()},
			issueimport.StartInput{Kind: issueimport.KindGitHub, Repo: "acme/app", By: "x", ByID: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, run.ID)
	}
	count := func() (running, queued int) {
		for _, id := range ids {
			if r, ok := m.Get(id); ok && r.Status == issueimport.Running {
				if r.Queued {
					queued++
				} else {
					running++
				}
			}
		}
		return
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				r, q := count()
				t.Fatalf("no llegó: %s (corren %d, en cola %d, esperando al origen %d)", what, r, q, waiting.Load())
			}
		}
	}
	held := func() string {
		var b strings.Builder
		tope.Heavy.WriteMetrics(&b)
		return b.String()
	}
	until("las cinco esperando al origen", func() bool {
		r, q := count()
		return waiting.Load() == 5 && r == 5 && q == 0
	})
	until("nada apartado mientras esperan", func() bool {
		return strings.Contains(held(), `jighub_heavy_memory_used_bytes{part="request"} 0`)
	})

	if w := e.upload(t, subForm("sube mientras importan"), nil, subFile{"docs/nuevo.md", "# Nuevo\n"}); w.Code != http.StatusSeeOther {
		t.Errorf("subir: %d %.300s", w.Code, body(w))
	}
	for _, url := range []string{"/equipo/jig/comparar/@1..@2", "/equipo/jig/buscar?q=a", "/ajustes/datos/descargar"} {
		if w := e.get(t, url); w.Code != http.StatusOK {
			t.Errorf("%s: %d %.300s", url, w.Code, body(w))
		}
	}

	close(answer)
	until("todas terminadas", func() bool { r, q := count(); return r+q == 0 })
}
