package web

import (
	"strings"
	"testing"
)

func TestAyudaPorInstalacion(t *testing.T) {
	const maquina = "Trabajar desde tu máquina con `jig` llegará pronto."
	for _, st := range []helpState{
		{migrateOpen: true, photo: true},
		{},
		{migrateOpen: true},
		{Cloud: true, Remote: true, migrateOpen: true},
		{Cloud: true},
		{Cloud: true, Remote: true},
		{Remote: true},
		{Remote: true, migrateOpen: true},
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
			// el servidor no trae código: nada manda a importar ni a traer una cuenta
			if strings.Contains(p.HTML, `href="/importar"`) || strings.Contains(p.HTML, `href="/traer"`) || strings.Contains(p.HTML, "nuevo-proyecto.jpg") {
				t.Errorf("%+v: %s sigue ofreciendo importar", st, p.Slug)
			}
			if !st.migrateOpen && strings.Contains(p.HTML, `href="/migrar/`) {
				t.Errorf("%+v: %s sigue ofreciendo migrar", st, p.Slug)
			}
		}
		// «Conectar jig», el aviso de LFS y los primeros pasos la enlazan en todas las instalaciones
		if h.BySlug["traer-repositorio"] == nil {
			t.Errorf("%+v: /ayuda/traer-repositorio da 404", st)
		}
		g := h.BySlug["de-github-a-jighub"]
		if g == nil {
			t.Fatalf("%+v: falta la guía", st)
		}
		if st.migrateOpen && !strings.Contains(g.HTML, `href="/migrar/github"`) {
			t.Errorf("%+v: la guía no ofrece migrar", st)
		}
		if strings.Contains(g.HTML, "<br") {
			t.Errorf("%+v: la guía corta líneas a media frase", st)
		}
		if st.Cloud && (strings.Contains(g.HTML, "git-remote-jig") || strings.Contains(g.HTML, "agent-kit")) {
			t.Errorf("%+v: la guía cuenta en la nube lo que no hay", st)
		}
		if !st.Remote && !strings.Contains(g.HTML, "JIGHUB_JIGD_PUBLIC_URL") {
			t.Errorf("%+v: la guía no dice que falta el ajuste para subir el código", st)
		}
		if st.Remote {
			if strings.Contains(g.HTML, "JIGHUB_JIGD_PUBLIC_URL") || !strings.Contains(g.HTML, `href="/nuevo"`) || !strings.Contains(g.HTML, "Voy a subir un repositorio que ya tengo") {
				t.Errorf("%+v: la guía no dice cómo subir el código", st)
			}
			if c := h.BySlug["crear-proyecto"]; !strings.Contains(c.HTML, "el código lo subes tú") || strings.Contains(c.HTML, "JIGHUB_JIGD_PUBLIC_URL") {
				t.Errorf("%+v: crear-proyecto no dice cómo subir el código", st)
			}
		}
	}
}
