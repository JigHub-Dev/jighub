package proposals

import (
	"context"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"jighub/internal/store"
	"jighub/internal/textos"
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
// partió (base; 0 = la punta). Un archivo que sí enseñó y no vuelve es que la persona lo quitó; con `all` (KeepRest) no hay
// formulario: todo lo que no venga se conserva.
func (s *Service) keepUnshown(ctx context.Context, p store.Project, cur Proposal, base uint64, sent []FileInput, all bool) ([]FileInput, error) {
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
	var stale, moved []string    // moved: las rutas de antes de los renombres que se conservan
	dropped := map[string]bool{} // borrar lo que principal ya no tiene es sacarlo de la propuesta
	for i, it := range m.items {
		c := it.change
		j, resent := at[c.Path]
		// Lo que principal renombró vuelve con su nombre de ahora: el de antes ya no va.
		if _, ok := at[it.to]; ok && !resent && it.to != "" {
			continue
		}
		if !resent && shown[i] && !all {
			continue
		}
		if resent && it.gone && out[j].Delete {
			dropped[out[j].Path] = true
			continue
		}
		renamed := c.Op == "rename" && c.OldPath != ""
		// Lo que choca y no se vio (o borraría la ruta de antes de un renombre) pisaría el tronco.
		if it.action == actClash && (all && !resent || !all && (!shown[i] || renamed)) {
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
	out = slices.DeleteFunc(out, func(f FileInput) bool { return f.Delete && dropped[f.Path] })
	if len(stale) > 0 && all {
		return nil, diTexto1(textos.RevisionUnionMantenerChoca, strings.Join(stale[:min(len(stale), 10)], ", "))
	}
	if len(stale) > 0 {
		return nil, diTexto2(textos.RevisionUnionEditorChoca,
			strings.Join(stale[:min(len(stale), 10)], ", "), int(cur.Rev))
	}
	for _, old := range moved {
		if !slices.ContainsFunc(out, func(f FileInput) bool { return norm.NFC.String(f.Path) == old }) {
			out = append(out, FileInput{Path: old, Delete: true})
		}
	}
	return out, nil
}
