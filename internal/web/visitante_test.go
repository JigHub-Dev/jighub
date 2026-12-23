package web_test

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

var (
	anclaRe    = regexp.MustCompile(`(?s)<a\s([^>]*)>(.*?)</a>`)
	hrefRe     = regexp.MustCompile(`(?:^|\s)href="([^"]*)"`)
	destinosRe = regexp.MustCompile(`data-destinos="([^"]*)"`)
)

// Sin cuenta no se ofrece lo que no se puede abrir: en las páginas de un proyecto público (cabecera, menús, ⌘K y cuerpo)
// ningún enlace manda a entrar, y el que va a /entrar lo dice. Con cuenta, todo sigue ahí.
func TestElVisitanteNoVeLoQueNoPuedeAbrir(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	prop := siembraA11y(t, e)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public', listed=true, discussions_on=true WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/"), http.StatusOK, `href="/proyectos"`, `href="/tableros"`, `href="/orgs"`, `href="/ajustes/perfil"`, "Destacar", "Derivar")

	anon := &env{h: e.h, q: e.q}
	const proyecto = "/equipo/jig/"
	// La cifra de estrellas sí se ve, como texto: ni botón ni enlace. La de observadores, no.
	portada := anon.get(t, proyecto)
	expect(t, portada, http.StatusOK, `<span class="cod-vis">0 estrellas</span>`)
	for _, sobra := range []string{`/equipo/jig/estrella"`, `/equipo/jig/observar"`} {
		if strings.Contains(body(portada), sobra) {
			t.Errorf("la portada sin cuenta ofrece %s", sobra)
		}
	}
	var cola []string
	for _, ruta := range paginasA11y {
		if strings.HasPrefix(ruta, proyecto) || strings.HasPrefix(ruta, "{prop}") {
			cola = append(cola, strings.ReplaceAll(ruta, "{prop}", prop))
		}
	}
	for _, ruta := range []string{"contribuir", "primeros-pasos", "seguridad", "seguridad/reportes", "dependencias", "wiki", "paquetes"} {
		cola = append(cola, proyecto+ruta)
	}

	// destino sigue las redirecciones de un enlace y dice si acaban mandando a entrar.
	visto := map[string]bool{}
	mandaAEntrar := func(href string) bool {
		if v, ok := visto[href]; ok {
			return v
		}
		manda := false
		for to, i := href, 0; i < 5; i++ {
			w := anon.get(t, to)
			to = w.Header().Get("Location")
			if manda = strings.HasPrefix(to, "/entrar"); manda || w.Code < 300 || w.Code >= 400 || !strings.HasPrefix(to, "/") {
				break
			}
		}
		visto[href] = manda
		return manda
	}

	leidas, hechas := 0, map[string]bool{}
	for i := 0; i < len(cola) && leidas < 250; i++ {
		ruta := cola[i]
		if hechas[ruta] {
			continue
		}
		hechas[ruta] = true
		w := anon.get(t, ruta)
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			continue // lo que el visitante no ve no ofrece nada
		}
		leidas++
		b := body(w)
		var hrefs []string
		for _, m := range anclaRe.FindAllStringSubmatch(b, -1) {
			h := hrefRe.FindStringSubmatch(m[1])
			if h == nil {
				continue
			}
			href := html.UnescapeString(h[1])
			if href == "/entrar" || strings.HasPrefix(href, "/entrar?") {
				if !strings.Contains(strings.ToLower(m[1]+m[2]), "entra") && !strings.Contains(m[2], "Crear") {
					t.Errorf("%s: un enlace a %s no dice que es para entrar: %.200s", ruta, href, strings.TrimSpace(m[2]))
				}
				continue
			}
			hrefs = append(hrefs, href)
		}
		if m := destinosRe.FindStringSubmatch(b); m != nil {
			var destinos []struct {
				H string `json:"h"`
			}
			if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &destinos); err != nil {
				t.Fatalf("%s: destinos de ⌘K: %v", ruta, err)
			}
			for _, d := range destinos {
				hrefs = append(hrefs, d.H)
			}
		}
		for _, href := range hrefs {
			href, _, _ = strings.Cut(href, "#")
			if !strings.HasPrefix(href, "/") || strings.HasPrefix(href, "//") || strings.HasPrefix(href, "/static/") {
				continue
			}
			if mandaAEntrar(href) {
				t.Errorf("%s ofrece %s, que sin cuenta manda a entrar", ruta, href)
				continue
			}
			if strings.HasPrefix(href, proyecto) {
				cola = append(cola, href)
			}
		}
	}
	if leidas < 20 {
		t.Fatalf("solo se leyeron %d páginas como visitante: la prueba no está mirando nada", leidas)
	}
}
