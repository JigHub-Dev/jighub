package issues

import (
	"fmt"
	"sort"
	"strings"
)

// CheckTemplates es lo que de `.jighub/ISSUE_TEMPLATE/` no se va a usar y por qué, con los mismos topes y el mismo orden que
// al ofrecer las plantillas. paths son los archivos que hay directamente en la carpeta; read devuelve false con lo que no se
// puede leer o pasa de MaxTemplateFile.
func CheckTemplates(paths []string, read func(path string) ([]byte, bool)) []Warning {
	base := func(p string) string { return p[strings.LastIndex(p, "/")+1:] }
	var out []Warning
	warn := func(path, problem string) { out = append(out, Warning{Source: path, Problems: []string{problem}}) }
	var used []string
	for _, p := range paths {
		switch {
		case isTemplateFile(base(p)):
			used = append(used, p)
		case !strings.HasPrefix(base(p), "."):
			warn(p, "solo se leen archivos .md, .yml y .yaml: cámbiale la extensión o sácalo de la carpeta")
		}
	}
	sort.Slice(used, func(i, j int) bool {
		if a, b := isConfigFile(base(used[i])), isConfigFile(base(used[j])); a != b {
			return a
		}
		return used[i] < used[j]
	})
	build := newCatalogBuilder()
	total := 0
	for i, p := range used {
		left := fmt.Sprintf("se leen como mucho %d archivos y %d KiB, por nombre: desde este no se ofrece ninguno", maxTemplateFiles, maxTemplateBytes>>10)
		if i == maxTemplateFiles {
			warn(p, left)
			break
		}
		b, ok := read(p)
		if !ok {
			warn(p, fmt.Sprintf("no se pudo leer: tiene que ser texto de %d KiB como mucho", maxTemplateFile>>10))
			continue
		}
		if total += len(b); total > maxTemplateBytes {
			warn(p, left)
			break
		}
		build.add(p, b)
	}
	return append(out, build.cat.Warnings...)
}
