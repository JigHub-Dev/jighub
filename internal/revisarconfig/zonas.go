package revisarconfig

import (
	"strings"

	"jighub/internal/rutaglob"
)

// Las zonas protegidas de jig.toml que no alcanzan ningún archivo: una ruta mal escrita deja sin proteger lo que se creía
// protegido. Los patrones son los de jig (F2 §A.4.2): desde la raíz, con mayúsculas; `*` y `?` dentro de un tramo y `**` como
// tramo entero, cero o más carpetas. Sin clases ni llaves.

const (
	maxZonePatterns = 100
	maxZonePattern  = 300
)

// CheckZone apunta en r cada patrón de la zona name que no alcanza ninguno de paths.
func (r *ConfigReport) CheckZone(name string, patterns, paths []string) {
	r.Saw("jig.toml")
	if len(patterns) > maxZonePatterns {
		patterns = patterns[:maxZonePatterns]
	}
	for _, p := range patterns {
		if len(p) > maxZonePattern || matchesAny(p, paths) {
			continue
		}
		hint := "corrige la ruta"
		if !strings.Contains(p, "/") {
			hint = "sin / solo mira la raíz; para cualquier carpeta escribe **/" + p
		}
		r.Add("jig.toml", 0, "la zona «"+name+"» protege «"+p+"», que no alcanza ningún archivo: "+hint)
	}
}

func matchesAny(pattern string, paths []string) bool {
	segs := strings.Split(pattern, "/")
	for _, p := range paths {
		if rutaglob.Match(segs, strings.Split(p, "/")) {
			return true
		}
	}
	return false
}
