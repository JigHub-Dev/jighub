package migrate_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/migrate"
	"jighub/internal/wiki"
)

// La wiki de Gitea entra por su API; repetirlo no duplica ni pisa.
func TestGiteaWikiMigratesAndRepeats(t *testing.T) {
	e := newEnv(t)
	body := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/repos/acme/app":
			send(map[string]any{"full_name": "acme/app", "private": true, "has_wiki": true})
		case "/repos/acme/app/wiki/pages":
			w.Header().Set("X-Total-Count", "3")
			send([]map[string]any{{"title": "Home", "sub_url": "Home"}, {"title": "Guia", "sub_url": "Guia"}, {"title": "Vacia", "sub_url": "Vacia"}})
		case "/repos/acme/app/wiki/page/Home":
			send(map[string]any{"content_base64": body("Mira [la guía](Guia) de @ana.")})
		case "/repos/acme/app/wiki/page/Guia":
			send(map[string]any{"content_base64": body("Pasos.")})
		case "/repos/acme/app/wiki/page/Vacia":
			send(map[string]any{"content_base64": ""})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	e.svc.Bases["gitea"] = srv.URL
	e.svc.Policy = publicDNS("203.0.113.7")
	e.svc.Wiki = wiki.New(e.q, conv.New(e.pool, e.q), authz.New(e.q), community.New(e.pool, e.q))
	req := e.existing(migrate.PieceWiki)
	req.Provider, req.Repo, req.Token = "gitea", gtServer+"/acme/app", gtToken
	m := e.start(req)
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StDone {
		t.Fatalf("migración: %s %s", got.State, got.Error)
	}
	wantStep(t, e.step(m.ID, migrate.PieceWiki), 3, 2, 0, 0, 1)
	if n := e.count("SELECT count(*) FROM wiki_pages WHERE project_id = $1", e.proj.ID); n != 2 {
		t.Fatalf("páginas = %d", n)
	}
	again := e.start(req)
	e.run(again.ID)
	wantStep(t, e.step(again.ID, migrate.PieceWiki), 3, 0, 2, 0, 1)
}

// Los archivos que no son imagen se copian como los adjuntos de un issue: se guardan para descargar, lo de fuera no se pide
// y volver a traer no los duplica.
func TestGiteaWikiCopiesFiles(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/repos/acme/app":
			send(map[string]any{"full_name": "acme/app", "private": true, "has_wiki": true})
		case "/repos/acme/app/wiki/pages":
			w.Header().Set("X-Total-Count", "1")
			send([]map[string]any{{"title": "Home", "sub_url": "Home"}})
		case "/repos/acme/app/wiki/page/Home":
			send(map[string]any{"content_base64": base64.StdEncoding.EncodeToString(
				[]byte("![manual](doc/manual.pdf) y [fuera](https://fuera.ejemplo.test/x.pdf)"))})
		case "/acme/app/wiki/raw/doc/manual.pdf":
			_, _ = w.Write([]byte("%PDF-1.4 manual"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	e.svc.Bases["gitea"] = srv.URL
	e.svc.Policy = publicDNS("203.0.113.7")
	e.svc.Wiki = wiki.New(e.q, conv.New(e.pool, e.q), authz.New(e.q), community.New(e.pool, e.q))
	req := e.existing(migrate.PieceWiki)
	req.Provider, req.Repo, req.Token = "gitea", gtServer+"/acme/app", gtToken
	for range 2 {
		m := e.start(req)
		e.run(m.ID)
		if got := e.get(m.ID); got.State != migrate.StDone {
			t.Fatalf("migración: %s %s", got.State, got.Error)
		}
	}
	if n := e.count(`SELECT count(*) FROM wiki_images WHERE project_id = $1 AND file_name = 'manual.pdf'
		AND mime = 'application/octet-stream'`, e.proj.ID); n != 1 {
		t.Fatalf("archivos copiados = %d", n)
	}
	// Queda como enlace de descarga (sin «!»), y lo de otra web sigue como estaba.
	if n := e.count(`SELECT count(*) FROM conv_comments WHERE project_id = $1 AND subject_kind = 'wiki'
		AND body LIKE '[manual](-/imagen/%) y [fuera](https://fuera.ejemplo.test/x.pdf)'`, e.proj.ID); n != 1 {
		t.Fatalf("la página no apunta a la copia")
	}
}
