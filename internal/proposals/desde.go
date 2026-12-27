package proposals

// «Lo que cambió desde tu revisión»: una versión anterior contra la actual, archivo por archivo, con lo guardado de cada una. Una
// ruta que una versión no toca es la que había en su base y, si hace falta, se lee de jig. Si las dos parten de puntos distintos
// del tronco, un archivo que el tronco también cambió trae líneas ajenas en la comparación: se marca (Mixed).
//
// Lo «revisado» es la última versión en la que la cuenta comentó una línea: el comentario guarda sobre qué versión se escribió.

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// MixedNote es lo que se dice de un archivo cuya comparación trae también lo que cambió el tronco.
const MixedNote = "El tronco cambió este archivo entre las dos versiones: aquí se mezclan esos cambios con los de quien propone." // idioma: no (la web usa textos.RevisionUnionDesdeMezclado)

const (
	onlyModeNote = "Solo cambió el permiso de ejecución."                                                                            // idioma: no (se traduce con NoteIn)
	unreadNote   = "No se pudo leer del tronco cómo estaba este archivo. Vuelve a cargar; si sigue igual, mira la propuesta entera." // idioma: no (se traduce con MissingIn)
)

// Reviewed es lo que se sabe de la revisión de una cuenta en una propuesta.
type Reviewed struct {
	Line    int  // última versión en la que comentó una línea (0: en ninguna)
	Current int  // la versión actual
	Own     bool // la actual la subió esa cuenta: ya sabe lo que cambió
}

// Since es la versión desde la que la propuesta cambió para esa cuenta (0: no cambió, o no se sabe). seen es la última cuyo diff
// se le pintó (0: ninguna) y solo cuenta si no comentó ninguna línea; sight dice que la respuesta sale de ella.
func (r Reviewed) Since(seen int) (k int, sight bool) {
	switch {
	case r.Own:
	case r.Line > 0:
		if r.Line < r.Current {
			return r.Line, false
		}
	case seen > 0 && seen < r.Current:
		return seen, true
	}
	return 0, false
}

// LastReviewed es, por número, lo revisado por u en esas propuestas. Una sola consulta para toda una página de la lista.
func (s *Service) LastReviewed(ctx context.Context, p store.Project, u store.User, numbers ...int) (map[int]Reviewed, error) {
	out := map[int]Reviewed{}
	if len(numbers) == 0 {
		return out, nil
	}
	ns, keys := make([]int32, len(numbers)), make([]string, len(numbers))
	for i, n := range numbers {
		ns[i], keys[i] = int32(n), strconv.Itoa(n)
	}
	rows, err := s.q.MyReviewedProposals(ctx, store.MyReviewedProposalsParams{Keys: keys, UserID: u.ID, ProjectID: p.ID, Numbers: ns})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[int(r.Number)] = Reviewed{Line: int(r.Reviewed), Current: int(r.Rev), Own: r.Own}
	}
	return out, nil
}

// Comparison es la versión From contra la actual, To.
type Comparison struct {
	From, To int
	Files    []ComparedFile // solo los que no quedan igual en las dos
	Why      string         // por qué no se puede comparar: entonces no hay archivos
	why      saying
}

// WhyIn es Why en el idioma de ctx.
func (c Comparison) WhyIn(ctx context.Context) string {
	if c.why == nil {
		return c.Why
	}
	return c.why(ctx)
}

// ComparedFile es un archivo de la comparación. Missing, de Change, dice por qué no hay diff.
type ComparedFile struct {
	Change
	Mixed bool // ver MixedNote
	Note  string
	note  saying
}

// NoteIn es Note en el idioma de ctx.
func (f ComparedFile) NoteIn(ctx context.Context) string {
	if f.note == nil {
		return f.Note
	}
	return f.note(ctx)
}

// verSide es una ruta tal como la deja una versión.
type verSide struct {
	row          *store.ProposalChange // nil: la versión no la toca y esto es lo de su base
	exists, had  bool                  // had: estaba en su base
	origin, hash string                // origin: huella en la base de aquello de lo que parte (en un renombre, la del nombre anterior)
	exec, binary bool
	content      []byte
}

// baseHash es la huella que tenía la ruta en la base de su versión ("" si no estaba).
func (v verSide) baseHash() string {
	if v.had {
		return v.origin
	}
	return ""
}

func sidesOf(rows []store.ProposalChange) map[string]verSide {
	out := map[string]verSide{}
	for i := range rows {
		if c := &rows[i]; c.Op == "rename" && c.OldPath != "" {
			out[c.OldPath] = verSide{row: c, had: true, origin: c.BaseHash}
		}
	}
	for i := range rows { // después: una ruta con su propia fila manda sobre el nombre que dejó un renombre
		c := &rows[i]
		v := verSide{row: c, had: c.Op != "add" && c.Op != "rename", origin: c.BaseHash, binary: c.IsBinary}
		if c.Op != "delete" {
			v.exists, v.hash, v.exec, v.content = true, c.NewHash, c.Executable, c.NewContent
			if c.NewContent != nil {
				v.binary = isBinary(c.NewContent)
			}
		}
		out[c.Path] = v
	}
	return out
}

// SameFiles dice si las versiones a y b dejan los mismos archivos igual, por sus huellas. Con la misma base, es que entre las dos
// no cambió nada. false también si no se pudo leer.
func (s *Service) SameFiles(ctx context.Context, pr Proposal, a, b int) bool {
	x, errX := s.Files(ctx, pr, a)
	y, errY := s.Files(ctx, pr, b)
	return errX == nil && errY == nil && slices.EqualFunc(x, y, func(o, n Change) bool {
		return o.Path == n.Path && o.OldPath == n.OldPath && o.Op == n.Op && o.Executable == n.Executable && o.NewHash == n.NewHash
	})
}

// ReserveCompare aparta lo que cuesta cargar la versión from y la actual para compararlas.
func (s *Service) ReserveCompare(ctx context.Context, pr Proposal, from int) (context.Context, func(), error) {
	now, err := s.storedBytesOf(ctx, pr)
	if err != nil {
		return ctx, nil, err
	}
	old := pr
	old.Rev = from
	then, err := s.storedBytesOf(ctx, old)
	if err != nil {
		return ctx, nil, err
	}
	return tope.Heavy.Reserve(ctx, viewWeight(now+then))
}

// Compare arma lo que cambió entre la versión from y la actual de pr. Con only, de ese archivo y ninguno más. Lee de jig: quien
// llama exige sesión, además de poder ver la propuesta.
func (s *Service) Compare(ctx context.Context, p store.Project, pr Proposal, from int, only string) (Comparison, error) {
	return s.compare(ctx, p, pr, from, only, nil)
}

// compare es Compare. Con keep no arma diffs de líneas: entrega las dos versiones de cada archivo que tuvo que juntar (de uno
// que sale tal como se guardó no lo llama).
func (s *Service) compare(ctx context.Context, p store.Project, pr Proposal, from int, only string, keep func(a, b verSide)) (Comparison, error) {
	out := Comparison{From: from, To: pr.Rev}
	if from < 1 || from >= pr.Rev {
		return out, diTexto2(textos.RevisionUnionDesdeNoAnterior, from, pr.Number)
	}
	load := func(rev int) (uint64, []store.ProposalChange, error) {
		r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(rev)})
		if err != nil {
			return 0, nil, err
		}
		rows, err := s.q.ListProposalChangesFull(ctx, r.ID)
		return uint64(r.BaseTx), rows, err
	}
	oldBase, oldRows, err := load(from)
	if err != nil {
		return out, err
	}
	curBase, curRows, err := load(pr.Rev)
	if err != nil {
		return out, err
	}
	purged := func(c store.ProposalChange) bool { return c.PurgedBytes != nil }
	switch {
	case len(oldRows) == 0: // liberar.go borra las filas de las versiones anteriores
		out.why = says1(textos.RevisionUnionDesdeVersionBorrada, from)
	case slices.ContainsFunc(oldRows, purged), slices.ContainsFunc(curRows, purged):
		out.why = textos.RevisionUnionDesdeCopiaBorrada.T
	}
	if out.why != nil {
		out.Why = out.why.es()
		return out, nil
	}
	old, cur := sidesOf(oldRows), sidesOf(curRows)
	held := 0
	for _, rows := range [][]store.ProposalChange{oldRows, curRows} {
		for _, c := range rows {
			held += len(c.NewContent) + len(c.Diff)
		}
	}
	paths := slices.Concat(slices.Collect(maps.Keys(old)), slices.Collect(maps.Keys(cur)))
	slices.Sort(paths)
	paths = slices.Compact(paths)

	readCtx := jigd.WithTrunk(ctx, jigd.Principal)
	// atBase es lo que había en path en el @N de principal.
	atBase := func(tx uint64, path string) (verSide, bool) {
		// Para jig, 0 es la punta. Un proyecto en duda o desenlazado puede tener hoy en ese nombre el código de otro.
		if tx == 0 || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
			return verSide{}, false
		}
		b, exec, there, err := s.readHolding(readCtx, held, p.JigdProject, tx, path)
		if err != nil {
			slog.WarnContext(ctx, "propuestas: no se pudo leer la base para comparar versiones", "proyecto", p.Slug, "cambio", tx, "error", err)
			return verSide{}, false
		}
		if !there {
			return verSide{}, true
		}
		held += len(b)
		h := hashOf(b)
		return verSide{exists: true, had: true, origin: h, hash: h, exec: exec, binary: isBinary(b), content: b}, true
	}
	diffCtx, cancel := context.WithTimeout(ctx, maxDiffTime)
	defer cancel()
	sameBase := oldBase == curBase
	done := map[string]bool{}
	add := func(f ComparedFile) {
		if only == "" || f.Path == only {
			out.Files = append(out.Files, f)
		}
	}
	unread := func(path string) {
		f := ComparedFile{Change: Change{Path: path, Op: "modify"}}
		f.lacks(textos.RevisionUnionDesdeNoSeLeyo.T)
		add(f)
	}

	// Primero los renombres que solo hace la actual: van en una fila, como se guardaron.
	for i := range curRows {
		c := &curRows[i]
		if c.Op != "rename" || c.OldPath == "" || only != "" && only != c.Path {
			continue
		}
		if _, ok := old[c.Path]; ok {
			continue
		}
		if _, ok := old[c.OldPath]; ok {
			continue
		}
		if !sameBase {
			was, ok := atBase(oldBase, c.OldPath)
			if !ok || was.hash != c.BaseHash { // el tronco cambió el archivo renombrado: se compara ruta por ruta
				continue
			}
		}
		done[c.Path], done[c.OldPath] = true, true
		add(asStored(c))
	}

	for _, path := range paths {
		if done[path] || only != "" && path != only {
			continue
		}
		a, inOld := old[path]
		b, inCur := cur[path]
		var mixed bool
		switch {
		case inOld && inCur:
			mixed = !sameBase && a.origin != b.origin
		case inCur: // la versión anterior la dejaba como su base
			if !sameBase {
				was, ok := atBase(oldBase, path)
				if !ok {
					unread(path)
					continue
				}
				a, mixed = was, was.hash != b.baseHash()
			}
			if !mixed && b.row.Op != "rename" {
				add(asStored(b.row)) // parte de lo mismo: lo que cambia es exactamente lo que guarda la actual
				continue
			}
			if sameBase {
				a = verSide{}
				if b.had {
					was, ok := atBase(oldBase, path)
					if !ok || was.hash != b.origin {
						unread(path)
						continue
					}
					a = was
				}
			}
		default: // la actual la deja como su base: quien propone la quitó, o ya está en el tronco
			if sameBase && !a.had {
				b = verSide{}
			} else {
				now, ok := atBase(curBase, path)
				if !ok || sameBase && now.hash != a.origin {
					unread(path)
					continue
				}
				b, mixed = now, !sameBase && now.hash != a.baseHash()
			}
		}
		if a.exists == b.exists && (!a.exists || a.hash == b.hash && a.exec == b.exec) {
			continue
		}
		f := ComparedFile{Change: Change{Path: path, Op: "modify", Executable: b.exec, BaseHash: a.hash, NewHash: b.hash, Binary: a.binary || b.binary}, Mixed: mixed}
		switch {
		case !a.exists:
			f.Op = "add"
		case !b.exists:
			f.Op, f.Executable = "delete", a.exec
		case a.hash == b.hash:
			f.Note, f.note = onlyModeNote, textos.RevisionUnionDesdeSoloPermiso.T
		}
		if keep != nil {
			keep(a, b)
		} else if !f.Binary && a.hash != b.hash {
			d := udiff.Make(diffCtx, string(a.content), string(b.content))
			if d.Busy {
				return out, diTexto(textos.RevisionUnionDesdeDemasiadas)
			}
			f.Diff, f.Added, f.Removed = d.Text, d.Added, d.Removed
			if d.Skipped {
				f.Note = NotComparedNote
			}
		}
		add(f)
	}
	slices.SortFunc(out.Files, func(x, y ComparedFile) int { return strings.Compare(x.Path, y.Path) })
	return out, nil
}

// asStored es el cambio tal como se guardó.
func asStored(c *store.ProposalChange) ComparedFile {
	f := ComparedFile{Change: Change{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Executable: c.Executable, Binary: c.IsBinary, Added: int(c.Added), Removed: int(c.Removed), Diff: c.Diff, BaseHash: c.BaseHash, NewHash: c.NewHash}}
	if f.NotCompared() {
		f.Note = NotComparedNote
	}
	return f
}
