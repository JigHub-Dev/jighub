package proposals

// Compare con el contenido de cada archivo, como lo dejaba la versión from y como lo deja la actual: para resumir por
// definiciones lo que cambió desde una revisión (internal/resumenrev/cargar).

import (
	"context"

	"jighub/internal/store"
	"jighub/internal/udiff"
)

// VersionSide es un archivo de Compare con sus dos contenidos. nil es «no está en ese lado», salvo con Unread: entonces no se
// entrega ninguno.
type VersionSide struct {
	ComparedFile
	Before, After []byte
	Unread        bool
}

// CompareSides es Compare entregando los contenidos en vez de los diffs, con los topes maxFiles, maxFile (cada versión) y
// maxTotal (todo lo entregado). De un archivo que la comparación junta cuenta sus líneas, sin llenar Diff. why es el Why de
// Comparison. Lee de jig: quien llama exige sesión y aparta la memoria con ReserveCompareSides.
func (s *Service) CompareSides(ctx context.Context, p store.Project, pr Proposal, from, maxFiles, maxFile, maxTotal int) (out []VersionSide, why string, err error) {
	// Un contenido solo vale bajo su huella: así cada lado de la comparación encuentra el suyo sin fiarse del orden.
	byHash := map[string][]byte{}
	save := func(hash string, content []byte) {
		if hash == "" || hashOf(content) != hash {
			return
		}
		if content == nil {
			content = []byte{}
		}
		byHash[hash] = content
	}
	cmp, err := s.compare(ctx, p, pr, from, "", func(a, b verSide) {
		save(a.hash, a.content)
		save(b.hash, b.content)
	})
	if err != nil || cmp.Why != "" {
		return nil, cmp.Why, err
	}
	sides := func(f ComparedFile) (before, after []byte, ok bool) {
		had, has := true, true
		if f.Op != "add" {
			before, had = byHash[f.BaseHash]
		}
		if f.Op != "delete" {
			after, has = byHash[f.NewHash]
		}
		return before, after, had && has
	}
	// Lo que sale tal como lo guardó la actual no pasó por la comparación: su base y lo que deja se piden aparte.
	missing := map[string]bool{}
	for _, f := range cmp.Files {
		if _, _, ok := sides(f); !ok && !f.Binary && f.Missing == "" {
			missing[f.Path] = true
		}
	}
	if len(missing) > 0 {
		_, stored, _, err := s.Sides(ctx, p, pr, func(path string) bool { return missing[path] }, maxFiles, maxFile, maxTotal)
		if err != nil {
			return nil, "", err
		}
		for _, x := range stored {
			for _, b := range [][]byte{x.Before, x.After} {
				if b != nil {
					save(hashOf(b), b)
				}
			}
		}
	}
	diffCtx, cancel := context.WithTimeout(ctx, maxDiffTime)
	defer cancel()
	count, total := 0, 0
	for _, f := range cmp.Files {
		v := VersionSide{ComparedFile: f}
		if !f.Binary && f.Missing == "" {
			before, after, ok := sides(f)
			if ok && f.Added+f.Removed == 0 && f.Diff == "" && f.BaseHash != f.NewHash {
				d := udiff.Make(diffCtx, string(before), string(after))
				if d.Busy {
					return nil, "", fail("Hay demasiadas comparaciones de texto a la vez: vuelve a cargar en unos segundos.")
				}
				v.Added, v.Removed = d.Added, d.Removed
				if d.Skipped {
					v.Note = NotComparedNote
				}
			}
			if !ok || len(before) > maxFile || len(after) > maxFile || count >= maxFiles || total >= maxTotal {
				v.Unread = true
			} else {
				v.Before, v.After = before, after
				count++
				total += len(before) + len(after)
			}
		}
		out = append(out, v)
	}
	return out, "", nil
}
