package web

import (
	"strings"
	"testing"
)

func TestAyudaPorInstalacion(t *testing.T) {
	const maquina = "Trabajar desde tu máquina con `jig` llegará pronto."
	for _, st := range []helpState{
		{importOpen: true, migrateOpen: true, photo: true},
		{importOpen: true},
		{},
		{migrateOpen: true},
		{cloud: true, remote: true, migrateOpen: true},
		{cloud: true},
		{cloud: true, remote: true},
		{cloud: true, remote: true, importOpen: true, migrateOpen: true},
		{cloud: true, remote: true, importOpen: true},
		{remote: true},
		{remote: true, migrateOpen: true},
	} {
		h, err := installHelp(helpDocs(), st, maquina)
		if err != nil {
			t.Fatalf("%+v: %v", st, err)
		}
		for _, p := range h.Pages {
			// la página de README enseña cómo se pinta un README, rutas «docs/» y saltos incluidos
			if p.Slug == "readme" {
				continue
			}
			if strings.Contains(p.HTML, "docs/INSTALACION") || strings.Contains(p.HTML, "docs/PETICIONES") || strings.Contains(p.HTML, "JIGHUB_FOTO") || strings.Contains(p.HTML, "La fuente de esta guía") {
				t.Errorf("%+v: %s enseña una nota interna", st, p.Slug)
			}
			// sin importar nada manda a /importar: con jig abierto por red el código se trae desde /nuevo
			if !st.importOpen && (strings.Contains(p.HTML, `href="/importar"`) || strings.Contains(p.HTML, "nuevo-proyecto.jpg")) {
				t.Errorf("%+v: %s sigue ofreciendo importar", st, p.Slug)
			}
			if !st.migrateOpen && strings.Contains(p.HTML, `href="/migrar/`) {
				t.Errorf("%+v: %s sigue ofreciendo migrar", st, p.Slug)
			}
		}
		g := h.bySlug["de-github-a-jighub"]
		if g == nil {
			t.Fatalf("%+v: falta la guía", st)
		}
		if st.migrateOpen && !strings.Contains(g.HTML, `href="/migrar/github"`) {
			t.Errorf("%+v: la guía no ofrece migrar", st)
		}
		if strings.Contains(g.HTML, "<br") {
			t.Errorf("%+v: la guía corta líneas a media frase", st)
		}
		if st.cloud && (strings.Contains(g.HTML, "git-remote-jig") || strings.Contains(g.HTML, "agent-kit")) {
			t.Errorf("%+v: la guía cuenta en la nube lo que no hay", st)
		}
		if !st.importOpen && !st.remote && !strings.Contains(g.HTML, "llegará más adelante") {
			t.Errorf("%+v: la guía no dice que importar llegará", st)
		}
		if !st.importOpen && st.remote {
			if strings.Contains(g.HTML, "llegará más adelante") || !strings.Contains(g.HTML, `href="/nuevo"`) || !strings.Contains(g.HTML, "Voy a subir un repositorio que ya tengo") {
				t.Errorf("%+v: la guía no dice cómo subir el código", st)
			}
			if c := h.bySlug["crear-proyecto"]; !strings.Contains(c.HTML, "el código lo subes tú") || strings.Contains(c.HTML, "llegará más adelante") {
				t.Errorf("%+v: crear-proyecto no dice cómo subir el código", st)
			}
		}
	}
}
