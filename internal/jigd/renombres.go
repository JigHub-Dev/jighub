package jigd

import "slices"

// HayAltaYBaja dice si en la lista puede haber un renombre: `show` lo cuenta como un alta y una baja.
func HayAltaYBaja(files []Change) bool {
	return slices.ContainsFunc(files, func(f Change) bool { return f.Op == "add" }) &&
		slices.ContainsFunc(files, func(f Change) bool { return f.Op == "delete" })
}

// ConRenombres junta en una entrada el alta y la baja que el diff empareja como renombre. Solo junta rutas que ya estaban en
// la lista y devuelve otra: la de `show` está en la caché.
func ConRenombres(files []Change, d Diff) []Change {
	ops := make(map[string]string, len(files))
	for _, f := range files {
		ops[f.Path] = f.Op
	}
	antes, idas := map[string]string{}, map[string]bool{}
	for _, f := range d.Files {
		if f.Op == "rename" && ops[f.Path] == "add" && ops[f.OldPath] == "delete" {
			antes[f.Path], idas[f.OldPath] = f.OldPath, true
		}
	}
	if len(antes) == 0 {
		return files
	}
	out := make([]Change, 0, len(files)-len(idas))
	for _, f := range files {
		if idas[f.Path] {
			continue
		}
		if old := antes[f.Path]; old != "" {
			f.Op, f.OldPath = "rename", old
		}
		out = append(out, f)
	}
	return out
}
