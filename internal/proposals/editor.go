package proposals

import (
	"context"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"jighub/internal/store"
)

// El formulario de una versión nueva no enseña la versión entera. Una versión reemplaza a la anterior, así que lo que no enseña
// se conserva aquí: sin esto, enviarlo lo descartaría.

// EditorSlots son las casillas de archivo de ese formulario.
const EditorSlots = 3

// inEditor dice cuáles de los cambios de una versión, en su orden, salen en las casillas: los primeros que son texto (un binario
// no pasa entero por un cuadro de texto). Con la misma regla se precarga el formulario y se sabe, al recibirlo, qué no enseñó.
func inEditor(changes []Change) []bool {
	out := make([]bool, len(changes))
	n := 0
	for i, c := range changes {
		if n < EditorSlots && !c.Binary {
			out[i], n = true, n+1
		}
	}
	return out
}

// keepUnshown completa lo que envió el formulario con lo que este no enseñó de la versión actual, puesto sobre el @N del que
// partió (base; 0 = la punta). Un archivo que sí enseñó y no vuelve es que la persona lo quitó.
func (s *Service) keepUnshown(ctx context.Context, p store.Project, cur Proposal, base uint64, sent []FileInput) ([]FileInput, error) {
	m, _, err := s.planAt(ctx, p, cur, base)
	if err != nil {
		return nil, err
	}
	changes := make([]Change, len(m.items))
	for i, it := range m.items {
		changes[i] = it.change
	}
	shown := inEditor(changes)
	out := slices.Clone(sent)
	at := map[string]int{}
	for i, f := range out {
		at[norm.NFC.String(f.Path)] = i
	}
	var stale, moved []string // moved: las rutas de antes de los renombres que se conservan
	for i, it := range m.items {
		c := it.change
		j, resent := at[c.Path]
		if !resent && shown[i] {
			continue
		}
		renamed := c.Op == "rename" && c.OldPath != ""
		// Lo que choca y no se vio (o borraría la ruta de antes de un renombre) pisaría el tronco.
		if it.action == actClash && (!shown[i] || renamed) {
			stale = append(stale, c.Path)
			continue
		}
		if renamed {
			moved = append(moved, c.OldPath)
		}
		if resent {
			out[j].Executable = out[j].Executable || c.Executable // el formulario no lo enseña
			if c.ModeOnly() {
				out[j].Executable, out[j].SetMode = c.Executable, true
			}
			continue
		}
		content := c.content
		if it.action == actWrite {
			content = it.content
		}
		out = append(out, FileInput{Path: c.Path, Content: content, Delete: c.Op == "delete", Executable: c.Executable, SetMode: c.ModeOnly()})
	}
	if len(stale) > 0 {
		return nil, fail("No se subió nada: el tronco cambió %s y lo que propone la versión %d ahí ya no se junta solo, así que este formulario no puede conservarlo sin pisar el tronco. Sube un parche con la propuesta entera.",
			strings.Join(stale[:min(len(stale), 10)], ", "), cur.Rev)
	}
	for _, old := range moved {
		if !slices.ContainsFunc(out, func(f FileInput) bool { return norm.NFC.String(f.Path) == old }) {
			out = append(out, FileInput{Path: old, Delete: true})
		}
	}
	return out, nil
}
