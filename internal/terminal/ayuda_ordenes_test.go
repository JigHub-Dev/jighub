package terminal

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

// Ningún artículo de la ayuda nombra una orden que el programa no tenga. Se miran las palabras de la orden, no sus opciones.
func TestLaAyudaSoloNombraOrdenesQueExisten(t *testing.T) {
	files, err := filepath.Glob("../web/ayuda/*.md")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "../../docs/GUIA-DE-GITHUB-A-JIGHUB.md", "../../docs/GUIA-AGENTE-JH.md")
	var routes [][]string
	for _, o := range ordenes() {
		routes = append(routes, strings.Fields(o.ruta))
	}
	nombre := regexp.QuoteMeta(terminalid.Nombre)
	inline := regexp.MustCompile("`" + nombre + " ([^`]+)`")
	inBlock := regexp.MustCompile(`(?:^\s*(?:\$ )?|\|\s*|&&\s*|;\s*|\$\()` + nombre + ` ([^#|;)]*)`)
	word := regexp.MustCompile(`^[a-záéíóúñ][a-z0-9áéíóúñ-]*$`)
	fenceLine := regexp.MustCompile("^\\s*(`{3,}|~{3,})")
	seen := 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		fence := ""
		for i, line := range strings.Split(strings.ReplaceAll(string(raw), "{{terminal}}", terminalid.Nombre), "\n") {
			if m := fenceLine.FindStringSubmatch(line); m != nil {
				switch {
				case fence == "":
					fence = m[1]
				case strings.HasPrefix(m[1], fence):
					fence = ""
				}
				continue
			}
			re := inline
			if fence != "" {
				re = inBlock
			}
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				var words []string
				for _, w := range strings.Fields(m[1]) {
					if !word.MatchString(w) {
						break
					}
					words = append(words, w)
				}
				if len(words) == 0 || words[0] == "ayuda" {
					continue
				}
				seen++
				// Vale una orden entera (lo demás son argumentos) o el principio de varias («jh pagina»).
				if !slices.ContainsFunc(routes, func(r []string) bool {
					n := min(len(r), len(words))
					return slices.Equal(r[:n], words[:n])
				}) {
					t.Errorf("%s:%d: «%s %s» no es una orden", filepath.Base(file), i+1, terminalid.Nombre, m[1])
				}
			}
		}
	}
	if seen < 100 {
		t.Errorf("se leyeron muy pocas órdenes (%d): revisa las expresiones", seen)
	}
}
