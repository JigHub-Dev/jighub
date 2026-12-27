package quota

// Qué ocupa un dueño, clase por clase, y cómo bajar cada una: es lo que dice el aviso de «no queda espacio» (web, API, MCP y
// `jh`). Solo se nombra lo que de verdad hace bajar la cuenta.

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Class es una clase de lo que ocupa un dueño.
type Class int

const (
	// Rest es lo que no tiene una clase propia.
	Rest Class = iota
	// Code es el código y su historial.
	Code
	// GitCopy es la copia para `git clone`.
	GitCopy
	// Repos es código, historial y copia juntos: jig no contestó y no se sabe cuánto es de cada uno.
	Repos
	// Uploads es lo subido que todavía no entró.
	Uploads
	// Files son los adjuntos de versiones y los paquetes.
	Files
	// Proposals es el contenido de propuestas.
	Proposals
	// Runs son los archivos, registros y salidas de las tareas.
	Runs
	// Copies son las copias de proyectos borrados.
	Copies
)

var classTexts = map[Class]idioma.Con1[string]{
	Rest:      textos.EspacioClaseResto,
	Code:      textos.EspacioClaseCodigo,
	GitCopy:   textos.EspacioClaseCopiaGit,
	Repos:     textos.EspacioClaseRepos,
	Uploads:   textos.EspacioClaseSubidas,
	Files:     textos.EspacioClaseArchivos,
	Proposals: textos.EspacioClasePropuestas,
	Runs:      textos.EspacioClaseEjecuciones,
	Copies:    textos.EspacioClaseCopias,
}

// Use es cuánto ocupa una clase.
type Use struct {
	Class Class
	Bytes int64
}

// UseLines es cada clase que ocupa algo, de mayor a menor, con su tamaño y cómo bajarla, en el idioma de ctx.
func UseLines(ctx context.Context, uses []Use) []string {
	sorted := slices.Clone(uses)
	slices.SortStableFunc(sorted, func(a, b Use) int { return cmp.Compare(b.Bytes, a.Bytes) })
	var out []string
	for _, u := range sorted {
		if u.Bytes > 0 {
			out = append(out, classTexts[u.Class].T(ctx, SizeIn(ctx, u.Bytes)))
		}
	}
	return out
}

// UsesText es UseLines en una frase. Vacío si no hay nada que nombrar.
func UsesText(ctx context.Context, uses []Use) string {
	lines := UseLines(ctx, uses)
	if len(lines) == 0 {
		return ""
	}
	return textos.EspacioQueOcupa.T(ctx, strings.Join(lines, "; "))
}
