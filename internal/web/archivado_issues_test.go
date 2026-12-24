package web_test

// Un archivado es de solo lectura: sus páginas de issues no ofrecen nada que luego se rechace.

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestArchivadoNoOfreceLoQueRechazaEnIssues(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/issues") // registra el proyecto
	const base = "/equipo/jig"
	e.cpost(t, base+"/issues", url.Values{"titulo": {"Uno"}, "body": {"- [ ] casilla"}, "plantilla": {"-"}})
	e.cpost(t, base+"/issues/1/comentarios", url.Values{"body": {"hola"}})
	e.cpost(t, base+"/hitos", url.Values{"titulo": {"M1"}, "title": {"M1"}})

	// Los formularios que escriben en el proyecto; salir, el tema y exportar no cuentan.
	forms := regexp.MustCompile(`<form[^>]*method="post"[^>]*action="(/equipo/jig/[^"]*)"`)
	offered := func(page string) []string {
		var out []string
		for _, m := range forms.FindAllStringSubmatch(page, -1) {
			if !strings.HasSuffix(m[1], "/issues/exportar") {
				out = append(out, m[1])
			}
		}
		return out
	}
	pages := []string{"/issues/1", "/issues", "/issues?q=is%3Aopen", "/hitos", "/etiquetas", "/filtros", "/issues/cola"}
	if len(offered(e.get(t, base+"/issues/1").Body.String())) == 0 {
		t.Fatal("abierto, la ficha no ofrece ningún formulario: la prueba no mira nada")
	}
	if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET archived_at = now() WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		w := e.get(t, base+p)
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, fraseArchivado) {
			t.Errorf("GET %s en un archivado: %d, tiene que verse y decir que está archivado", p, w.Code)
		}
		if got := offered(body); len(got) > 0 {
			t.Errorf("GET %s en un archivado ofrece %v", p, got)
		}
		for _, link := range []string{`/issues/nuevo"`, `/issues/plan"`, `/issues/importar"`, "Tu rol en este proyecto"} {
			if strings.Contains(body, link) {
				t.Errorf("GET %s en un archivado ofrece %s", p, link)
			}
		}
	}
	for _, p := range []string{"/issues/nuevo", "/issues/plan", "/issues/1/plan", "/issues/importar", "/issues/importar/csv", "/issues/importar-jighub"} {
		if w := e.get(t, base+p); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), fraseArchivado) {
			t.Errorf("GET %s en un archivado: %d, se esperaba el aviso de archivado", p, w.Code)
		}
	}
}

// La página de traer un archivo no niega las imágenes que la exportación sí lleva.
func TestImportarDeOtraInstalacionNoNiegaLasImagenes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/issues/importar-jighub")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "no vienen en el archivo") {
		t.Errorf("importar de otra instalación: %d, no debe decir que las imágenes no vienen", w.Code)
	}
}
