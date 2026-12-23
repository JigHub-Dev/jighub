package autoria

// Quién está cambiando ahora mismo una ruta: el trabajo sin entrar de las carpetas de jig (docs/diseno/HISTORIA-Y-ARBOL.md).
// Es de los miembros, como el enjambre; quien lo enseña lo comprueba antes y tapa las claves de la tarea.

import (
	"cmp"
	"slices"
	"strings"

	"jighub/internal/jigd"
)

const (
	// maxBusy son las carpetas que se nombran; maxBusyFiles, los archivos de cada una.
	maxBusy      = 10
	maxBusyFiles = 10
)

// BusyPath es un agente con cambios sin entrar en la ruta.
type BusyPath struct {
	Agent, Task string
	BaseTx      uint64
	Files       []string // los primeros maxBusyFiles de la ruta
	Total       int      // cuántos de la ruta lleva
	NoSignal    bool     // jig lleva rato sin latido suyo: el borrador sigue, puede que el agente no
}

// InProgress son las carpetas con algo sin entrar en under (un archivo o una carpeta), primero las que más llevan.
func InProgress(folders []jigd.Folder, under string) []BusyPath {
	var out []BusyPath
	for _, f := range folders {
		var files []string
		for _, p := range f.Paths {
			if p == under || strings.HasPrefix(p, under+"/") {
				files = append(files, p)
			}
		}
		if len(files) == 0 {
			continue
		}
		b := BusyPath{BaseTx: f.BaseTx, Files: files[:min(len(files), maxBusyFiles)], Total: len(files), NoSignal: f.Expired}
		if f.Agent != nil {
			b.Agent = *f.Agent
		}
		if f.Task != nil {
			b.Task = *f.Task
		}
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b BusyPath) int { return cmp.Or(b.Total-a.Total, cmp.Compare(a.Agent, b.Agent)) })
	return out[:min(len(out), maxBusy)]
}

// Unlisted son las carpetas de las que jig no da la lista entera de archivos y en lo que da no hay ninguno de under: no se
// puede saber si la tocan, y callarlo sería decir que no hay nadie. Devuelve sus agentes.
func Unlisted(folders []jigd.Folder, under string) []string {
	var out []string
	for _, f := range folders {
		if f.OmittedPaths == 0 && f.DraftTotal <= len(f.Paths) {
			continue
		}
		if slices.ContainsFunc(f.Paths, func(p string) bool { return p == under || strings.HasPrefix(p, under+"/") }) {
			continue
		}
		if f.Agent != nil {
			out = append(out, *f.Agent)
		}
	}
	slices.Sort(out)
	return out[:min(len(out), maxBusy)]
}
