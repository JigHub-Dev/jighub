package proposals

// El diff de una unida cuya copia borró quien la pagaba (liberar.go) se rearma desde el tronco de jig, que ya tiene lo que
// entró: un archivo por petición, al pedirlo y solo con sesión. Nada se vuelve a guardar. Lo ven quienes ven la propuesta, que
// son quienes ven el código (project.read).

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/udiff"
)

// ShiftedNote es lo que se dice de un diff rearmado que no es el que se revisó.
const ShiftedNote = "El tronco había cambiado al unir: esto es lo que entró en el archivo, no el diff tal como se revisó."

// PurgedNote es lo que se dice de un diff borrado a quien no se le rearma.
func PurgedNote(merged uint64) string {
	if merged == 0 {
		return "La copia se liberó."
	}
	return fmt.Sprintf("La copia se liberó: el cambio está en @%d.", merged)
}

// Rebuildable dice si el diff de c se borró y hay texto que rearmar (no lo hay de un binario, de un archivo sin cambios de
// contenido ni de uno que se guardó sin comparar).
func (c Change) Rebuildable() bool {
	return c.Purged && !c.Binary && c.BaseHash != c.NewHash && !c.NotCompared()
}

// purgedContent es lo que contesta quien necesitaría el archivo y ya no lo tiene.
func purgedContent(path string) error {
	return fail("La copia de %s se borró para liberar espacio: con esta propuesta ya no se puede hacer esto. Lo que entró está en el historial del proyecto.", path)
}

// rebuild rearma el diff de c, con cuatro lecturas de jig como mucho. Primero el que se revisó: el archivo de la base y el que
// quedó en @N, comprobados con las huellas guardadas. Si el tronco se había movido y jig juntó los dos cambios, lo que entró en
// @N (entre @N-1 y @N). Si no hay de dónde, lo dice en Missing: un diff vacío parecería «sin cambios».
func (s *Service) rebuild(ctx context.Context, p store.Project, merged, base uint64, c *Change) {
	if merged == 0 {
		c.Missing = "La copia se borró y la propuesta no anota en qué cambio entró."
		return
	}
	ctx = jigd.WithTrunk(ctx, jigd.Principal)
	old, next, shifted, err := s.sides(ctx, p.JigdProject, merged, base, *c)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "propuestas: no se pudo rearmar un diff borrado", "proyecto", p.Slug, "cambio", merged, "error", err)
		c.Missing = fmt.Sprintf("La copia se borró y no se pudo leer del tronco. Vuelve a cargar; si sigue igual, míralo en @%d.", merged)
		return
	case old == nil && next == nil:
		c.Missing = fmt.Sprintf("La copia se borró y el diff de este archivo no se puede rearmar desde el tronco: míralo en @%d.", merged)
		return
	}
	diffCtx, cancel := context.WithTimeout(ctx, maxDiffTime)
	defer cancel()
	d := udiff.Make(diffCtx, string(old), string(next))
	if d.Busy {
		c.Missing = "Hay demasiadas comparaciones de texto a la vez: vuelve a cargar en unos segundos."
		return
	}
	c.Diff, c.Added, c.Removed, c.Shifted = d.Text, d.Added, d.Removed, shifted
}

// sides son los dos lados del diff; los dos nil si el tronco no permite rearmarlo. Un lado que no existe va vacío, no nil.
func (s *Service) sides(ctx context.Context, project string, merged, base uint64, c Change) (old, next []byte, shifted bool, err error) {
	src := c.Path
	if c.Op == "rename" {
		src = c.OldPath
	}
	read := func(tx uint64, path string) ([]byte, bool, error) {
		if tx == 0 { // para jig, 0 es la punta
			return []byte{}, false, nil
		}
		b, _, there, err := s.readBase(ctx, project, tx, path)
		if b == nil {
			b = []byte{}
		}
		return b, there, err
	}
	// side lee el lado que la operación dice que existe; wanted es si tiene que estar.
	side := func(wanted bool, tx uint64, path string) ([]byte, bool, error) {
		if !wanted {
			return []byte{}, true, nil
		}
		b, there, err := read(tx, path)
		return b, there, err
	}
	old, oldThere, err := side(c.Op != "add", base, src)
	if err != nil {
		return nil, nil, false, err
	}
	next, nextThere, err := read(merged, c.Path)
	if err != nil {
		return nil, nil, false, err
	}
	oldOK := c.Op == "add" || oldThere && hashOf(old) == c.BaseHash
	nextOK := c.Op == "delete" && !nextThere || c.Op != "delete" && nextThere && hashOf(next) == c.NewHash
	if oldOK && nextOK {
		if c.Op == "delete" {
			next = []byte{}
		}
		return old, next, false, nil
	}
	old, oldThere, err = side(c.Op != "add", merged-1, src)
	if err != nil {
		return nil, nil, false, err
	}
	if !oldThere || nextThere == (c.Op == "delete") || (c.Op == "modify" && bytes.Equal(old, next)) {
		return nil, nil, false, nil // en @N ese archivo no cambió así
	}
	if c.Op == "delete" {
		next = []byte{}
	}
	return old, next, true, nil
}
