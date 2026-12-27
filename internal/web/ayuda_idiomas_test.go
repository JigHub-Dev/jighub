package web

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/web/vistas/vbase"
)

// helpHeader son las claves de la cabecera de una página.
func helpHeader(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := helpFS.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	head, _, ok := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n---\n")
	if !ok || !strings.HasPrefix(head, "---\n") {
		t.Fatalf("%s: sin cabecera", path)
	}
	out := map[string]string{}
	for _, line := range strings.Split(head, "\n")[1:] {
		key, value, _ := strings.Cut(line, ":")
		out[key] = strings.TrimSpace(value)
	}
	return out
}

// helpFiles son los .md de un directorio de la ayuda.
func helpFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := helpFS.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			out = append(out, e.Name())
		}
	}
	return out
}

// Cada página en inglés es la de una en español y va en el mismo sitio del índice. Las que aún faltan solo se listan: se ven en
// español con un aviso.
func TestAyudaEnInglesPorArchivo(t *testing.T) {
	es, en := helpFiles(t, "ayuda"), helpFiles(t, "ayuda/en")
	var guides []string
	for _, x := range externalHelp {
		guides = append(guides, x.Slug+".md")
	}
	for _, name := range append(slices.Clone(es), guides...) {
		if !slices.Contains(en, name) {
			t.Logf("sin versión en inglés: %s", name)
		}
	}
	for _, name := range en {
		if slices.Contains(guides, name) {
			continue
		}
		if !slices.Contains(es, name) {
			t.Errorf("ayuda/en/%s: no hay ayuda/%s", name, name)
			continue
		}
		want, got := helpHeader(t, "ayuda/"+name), helpHeader(t, "ayuda/en/"+name)
		for _, key := range []string{"grupo", "orden", "solo", "motor"} {
			if got[key] != want[key] {
				t.Errorf("ayuda/en/%s: %s es %q y en español %q", name, key, got[key], want[key])
			}
		}
	}
}

// La ayuda en inglés carga entera, tiene las mismas direcciones que la española y cada «Ayuda de esta pantalla» llega a su
// apartado aunque el enlace nombre el título en español.
func TestAyudaEnIngles(t *testing.T) {
	es, err := loadHelp(idioma.ES)
	if err != nil {
		t.Fatal(err)
	}
	en, err := loadHelp(idioma.EN)
	if err != nil {
		t.Fatal(err)
	}
	if len(en.Pages) != len(es.Pages) || len(en.Only) != len(es.Only) {
		t.Errorf("páginas: %d y %d en inglés, %d y %d en español", len(en.Pages), len(en.Only), len(es.Pages), len(es.Only))
	}
	for _, p := range es.Pages {
		if _, ok := en.Page(p.Slug); !ok {
			t.Errorf("falta en inglés la página %q", p.Slug)
		}
	}
	for _, p := range en.Pages {
		if strings.ContainsAny(p.HTML, "—→⟶➜") || strings.Contains(p.HTML, "<script") {
			t.Errorf("%s: sin rayas largas, flechas ni scripts", p.Slug)
		}
	}
	for _, name := range helpFiles(t, "ayuda") {
		text, src, err := helpRaw(name, idioma.EN)
		if err != nil {
			t.Fatal(err)
		}
		if src == idioma.ES && !strings.Contains(text, "This page is not available in English yet.") {
			t.Errorf("%s: sale en español sin avisar", name)
		}
		if strings.HasSuffix(name, ".nube.md") {
			if _, err := parseHelpFrom(name, strings.TrimSuffix(name, ".nube.md"), text, src); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	for screen, href := range vbase.ScreenHelpHref {
		slug, anchor, _ := strings.Cut(strings.TrimPrefix(href, "/ayuda/"), "#")
		p, ok := en.Page(slug)
		if !ok {
			t.Errorf("%s: no hay página de ayuda %q", screen, slug)
			continue
		}
		if anchor != "" && !strings.Contains(p.HTML, `id="`+anchor+`"`) {
			t.Errorf("%s: la página %q en inglés no llega al apartado %q", screen, slug, anchor)
		}
	}
}

// Lo que cada instalación quita o cambia se encuentra también en las páginas en inglés.
func TestAyudaEnInglesSegunLaInstalacion(t *testing.T) {
	base := helpDocsIn(idioma.EN)
	for _, mode := range []config.Config{{Mode: config.ModeSingle}, {Mode: config.ModeCloud}} {
		for _, remote := range []string{"", "https://jig.example.test"} {
			cfg := mode
			cfg.BaseURL, cfg.JigdPublicURL = "https://jighub.example.test", remote
			for _, photo := range []bool{false, true} {
				cfg.PhotoUpload = photo
				s, h := &Server{cfg: cfg}, base
				var err error
				if !s.jigFolders() {
					if h, err = cloudHelp(h, cfg.BaseURL, cfg.JigdRemoteURL()); err != nil {
						t.Fatal(err)
					}
					if h, err = withGuide(h, base.Only, cfg.JigdRemoteURL(), s.helpFillsIn); err != nil {
						t.Fatal(err)
					}
				}
				if h, err = withSitesHelp(h, base.Only); err != nil {
					t.Fatal(err)
				}
				for _, migrateOpen := range []bool{false, true} {
					if _, err := s.adaptHelp(h, migrateOpen); err != nil {
						t.Errorf("modo %v, con dirección %v, foto %v, migrar %v: %v", cfg.Mode, remote != "", photo, migrateOpen, err)
					}
				}
			}
		}
	}
}
