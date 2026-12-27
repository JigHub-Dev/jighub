package web_test

// La fila de documentos de la portada: qué trae al abrir, cada documento en su dirección, quién puede verlos y lo que cuesta.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/web"
)

// conDocs hace que el jig falso tenga docs/ y un README que enlaza a uno de ellos.
func conDocs(orden string) {
	files := map[string]string{
		"README.md":             "# jig\n\n[Cómo desplegar](docs/DESPLIEGUE.md)\n",
		"docs/API.md":           "---\ntitle: x\n---\n\n```sh\n# no es el título\n```\n\n# La **API**\n\nMARCA-API y [el README](../README.md).\n",
		"docs/DESPLIEGUE.md":    "# Cómo desplegar\n\nMARCA-DESPLIEGUE con [la API](API.md#arriba).\n",
		"docs/design/README.md": "Cómo está hecho\n===\n\nMARCA-DISENO\n",
	}
	if orden != "" {
		files["docs/orden.txt"] = orden
	}
	entry := func(p, kind string) map[string]any {
		return map[string]any{"name": p[strings.LastIndex(p, "/")+1:], "path": p, "kind": kind, "size": len(files[p]), "mode": "0644", "hash": "h", "last_tx": 3, "files": 1}
	}
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		path, _ := args["path"].(string)
		switch op {
		case "cat":
			text, ok := files[path]
			if !ok {
				return nil, nil, false
			}
			return map[string]any{"tx": 3, "path": path, "kind": "file", "size": len(text), "hash": "h-" + path, "mode": "0644",
				"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil, true
		case "tree":
			var list []any
			switch path {
			case "":
				list = []any{entry("docs", "dir"), entry("README.md", "file")}
			case "docs":
				list = []any{entry("docs/design", "dir"), entry("docs/API.md", "file"), entry("docs/DESPLIEGUE.md", "file")}
				if orden != "" {
					list = append(list, entry("docs/orden.txt", "file"))
				}
			case "docs/design":
				list = []any{entry("docs/design/README.md", "file")}
			default:
				return nil, nil, false
			}
			return map[string]any{"project": "jig", "tx": 3, "path": path, "entries": list}, nil, true
		}
		return nil, nil, false
	}
}

func panel(e *env, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.Header.Set("Jh-Panel", "1")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestPortadaConDocumentos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	conDocs("")
	expect(t, e.cpost(t, "/equipo/jig/wiki", url.Values{"titulo": {"Guardia"}, "texto": {"MARCA-WIKI"}}), http.StatusSeeOther)

	home := e.get(t, "/equipo/jig/")
	body := home.Body.String()
	expect(t, home, 200, `class="docs-fila"`, "La API", "Cómo desplegar", "Cómo está hecho", "Guardia",
		`href="/equipo/jig/docs/API.md"`, `href="/equipo/jig/docs/design/README.md"`, `href="/equipo/jig/wiki/guardia"`, `href="/equipo/jig/wiki/nueva"`)
	// Al abrir viene solo el README: ningún otro documento.
	for _, marca := range []string{"MARCA-API", "MARCA-DESPLIEGUE", "MARCA-DISENO", "MARCA-WIKI", `href="/equipo/jig/wiki"><`} {
		if strings.Contains(body, marca) {
			t.Errorf("la portada trae %q sin pedirlo", marca)
		}
	}
	// El enlace del README a otro documento de la fila lleva a su lectura, no al archivo.
	if !strings.Contains(body, `href="/equipo/jig/docs/DESPLIEGUE.md"`) || strings.Contains(body, `/archivo/@3/docs/DESPLIEGUE.md"`) {
		t.Error("el enlace del README no apunta al documento de la fila")
	}

	// Cada documento tiene su dirección: la portada entera con él, y sus enlaces relativos resueltos.
	doc := e.get(t, "/equipo/jig/docs/DESPLIEGUE.md")
	expect(t, doc, 200, "<html", `class="docs-fila"`, "MARCA-DESPLIEGUE", `href="/equipo/jig/docs/API.md#`,
		`data-ruta="/equipo/jig/docs/DESPLIEGUE.md"`, `href="/equipo/jig/docs/DESPLIEGUE.md" title="Cómo desplegar" aria-current="page"`, "acerca")
	expect(t, e.get(t, "/equipo/jig/docs/API.md"), 200, "MARCA-API", `href="/equipo/jig/"`)

	// Con la cabecera llega solo el panel.
	for path, marca := range map[string]string{
		"/equipo/jig/docs/DESPLIEGUE.md": "MARCA-DESPLIEGUE", "/equipo/jig/wiki/guardia": "MARCA-WIKI", "/equipo/jig/": "Cómo desplegar",
	} {
		w := panel(e, path)
		expect(t, w, 200, `class="docs-panel"`, marca)
		if strings.Contains(w.Body.String(), "<html") || strings.Contains(w.Body.String(), "docs-fila") {
			t.Errorf("%s: el panel trae la página entera", path)
		}
		if w.Header().Get("Vary") == "" {
			t.Errorf("%s: sin Vary", path)
		}
	}
	expect(t, e.get(t, "/equipo/jig/wiki/guardia"), 200, "<html", `class="docs-fila"`, "MARCA-WIKI")

	// Solo documentos markdown de docs/.
	for _, path := range []string{"/equipo/jig/docs/orden.txt", "/equipo/jig/docs/NOEXISTE.md", "/equipo/jig/docs/design", "/equipo/jig/docs/"} {
		if code := e.get(t, path).Code; code != http.StatusNotFound {
			t.Errorf("%s: %d, se esperaba 404", path, code)
		}
	}

	// Quien no ve el proyecto no ve sus documentos.
	cookie := e.cookie
	e.cookie = nil
	for _, path := range []string{"/equipo/jig/docs/API.md", "/equipo/jig/wiki/guardia"} {
		for _, w := range []*httptest.ResponseRecorder{e.get(t, path), panel(e, path)} {
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "MARCA-") {
				t.Errorf("%s sin sesión: %d", path, w.Code)
			}
		}
	}
	e.cookie = cookie

	// Con la wiki apagada la fila queda con los archivos.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/secciones", url.Values{"issues": {"on"}}), http.StatusSeeOther)
	body = e.get(t, "/equipo/jig/").Body.String()
	if strings.Contains(body, "Guardia") || strings.Contains(body, "/wiki/nueva") || !strings.Contains(body, "La API") {
		t.Error("con la wiki apagada la fila no debe llevar sus páginas")
	}
}

func TestPortadaOrdenDeDocumentos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	conDocs("# primero lo de operar\ndesign/README.md\nDESPLIEGUE.md\n")
	body := e.get(t, "/equipo/jig/").Body.String()
	fila := body[strings.Index(body, `class="docs-fila"`):]
	last := 0
	for _, href := range []string{`href="/equipo/jig/"`, `href="/equipo/jig/docs/design/README.md"`, `href="/equipo/jig/docs/DESPLIEGUE.md"`, `href="/equipo/jig/docs/API.md"`} {
		i := strings.Index(fila, href)
		if i < last {
			t.Fatalf("%s fuera de orden", href)
		}
		last = i
	}
}

func TestPortadaSoloReadmeSinFila(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/")
	expect(t, w, 200, `href="/equipo/jig/wiki/nueva"`)
	if strings.Contains(w.Body.String(), "docs-fila") {
		t.Error("con solo el README no hay fila")
	}
}

// La portada con documentos y páginas pregunta a la base lo mismo que con solo el README, y en la segunda visita no vuelve a
// leer archivos de jig.
func TestPortadaDocumentosConsultas(t *testing.T) {
	medir := func(que string, preparar func(e *env)) int {
		ctx := context.Background()
		e := newEnv(t)
		e.login(t)
		count := &contador{}
		tracer := db.Tracer()
		count.QueryTracer, count.AcquireTracer = tracer, tracer.(pgxpool.AcquireTracer)
		pc := e.pool(t).Config()
		pc.ConnConfig.Tracer = count
		pool, err := pgxpool.NewWithConfig(ctx, pc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
		srv, err := web.New(ctx, cfg, pool, fakeJigd(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		srv.Bootstrap(ctx)
		e.h = srv.Handler()
		preparar(e)
		e.get(t, "/equipo/jig/")
		cats := lastJigd.cats
		total, _, detail := count.medir(func() { expect(t, e.get(t, "/equipo/jig/"), 200) })
		took := make([]time.Duration, 40)
		for i := range took {
			start := time.Now()
			e.get(t, "/equipo/jig/")
			took[i] = time.Since(start)
		}
		slices.Sort(took)
		t.Logf("portada %-20s %d consultas, mediana %s", que, total, took[len(took)/2])
		if os.Getenv("JIGHUB_CONSULTAS") != "" {
			t.Log("\n" + strings.Join(detail, "\n"))
		}
		if lastJigd.cats != cats {
			t.Errorf("%s: la segunda visita volvió a leer %d archivos", que, lastJigd.cats-cats)
		}
		return total
	}
	solo := medir("solo con README", func(*env) {})
	docs := medir("con docs/", func(*env) { conDocs("") })
	wiki := medir("con docs/ y wiki", func(e *env) {
		conDocs("")
		for _, title := range []string{"Uno", "Dos", "Tres"} {
			expect(t, e.cpost(t, "/equipo/jig/wiki", url.Values{"titulo": {title}, "texto": {"cuerpo"}}), http.StatusSeeOther)
		}
	})
	if docs != solo || wiki != solo {
		t.Errorf("las consultas crecen con los documentos: %d, %d, %d", solo, docs, wiki)
	}
}
