package releases

// Lo que se deshizo dentro de un rango: una reversión de jig o una propuesta «Deshacer #N» (proposals.ProposeRevert), que entra
// como un cambio cualquiera. Lo deshecho no deja efecto en la versión y no se cuenta como novedad.

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// maxUndoChecks es cuántas propuestas de deshacer se comprueban como mucho en un rango (dos diffs cada una).
const maxUndoChecks = 20

var undoTitleRE = regexp.MustCompile(`^Deshacer #([0-9]+): `)

// UndoTitle dice si title es el de una propuesta «Deshacer #N» y cuál deshace. El título no basta: ver Inverse.
func UndoTitle(title string) (number int, ok bool) {
	m := undoTitleRE.FindStringSubmatch(title)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 32)
	return int(n), err == nil
}

// Inverse dice si b es lo contrario de a (inverse).
func Inverse(a, b jigd.Diff) bool { return inverse(a, b) }

// patches lee el diff de un cambio. *jigd.Client lo cumple.
type patches interface {
	DiffAll(ctx context.Context, project string, tx any) (jigd.Diff, error)
}

// undoing dice qué deshace qué en un rango.
type undoing struct {
	of      map[int64]int64   // quien deshace (reversión o propuesta de deshacer) → lo deshecho
	killers map[int64][]int64 // lo deshecho → quienes lo deshicieron
}

func newUndoing(of map[int64]int64) undoing {
	u := undoing{of: of, killers: map[int64][]int64{}}
	for _, by := range slices.Sorted(maps.Keys(of)) {
		u.killers[of[by]] = append(u.killers[of[by]], by)
	}
	return u
}

// deadBy es quién dejó sin efecto a tx; ok es false si sigue puesto (nadie lo deshizo, o se deshizo quien lo deshizo).
func (u undoing) deadBy(tx int64) (by int64, ok bool) {
	return u.walk(tx, map[int64]bool{})
}

func (u undoing) walk(tx int64, seen map[int64]bool) (int64, bool) {
	if seen[tx] {
		return 0, false
	}
	seen[tx] = true
	defer delete(seen, tx)
	for _, k := range u.killers[tx] {
		if _, dead := u.walk(k, seen); !dead {
			return k, true
		}
	}
	return 0, false
}

// undoingOf junta las reversiones del rango con las propuestas de deshacer. De una propuesta no se cree el título: su diff tiene
// que ser el contrario del de la que dice deshacer. Lo que deshace algo que ya había salido queda marcado en c.shipped.
func (s *Service) undoingOf(ctx context.Context, p store.Project, c changes) (undoing, error) {
	of := map[int64]int64{}
	inRange := map[int64]bool{}
	var lands []int64
	for _, r := range c.rows {
		inRange[r.Tx] = true
		switch {
		case r.Kind == "revert" && r.OfTx != nil:
			of[r.Tx] = *r.OfTx
		case r.Kind == "land" && r.Tx > 0:
			lands = append(lands, r.Tx)
		}
	}
	reader, ok := s.jig.(patches)
	if !ok || len(lands) == 0 {
		return newUndoing(of), nil
	}
	props, err := s.q.ReleaseNoteProposals(ctx, store.ReleaseNoteProposalsParams{ProjectID: p.ID, Txs: lands})
	if err != nil {
		return undoing{}, err
	}
	checked := 0
	for _, pr := range props {
		m := undoTitleRE.FindStringSubmatch(pr.Title)
		if m == nil || checked == maxUndoChecks {
			continue
		}
		n, err := strconv.ParseInt(m[1], 10, 32)
		if err != nil {
			continue
		}
		orig, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(n)})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return undoing{}, err
		}
		if orig.State != "merged" || orig.MergedTx == nil || *orig.MergedTx >= pr.MergedTx {
			continue
		}
		target := *orig.MergedTx
		if !inRange[target] && (c.had == nil || !c.had(target)) {
			continue // no es de esta línea: el que deshace cuenta como un cambio más
		}
		checked++
		before, err := reader.DiffAll(ctx, p.JigdProject, uint64(target))
		if err != nil {
			return undoing{}, err
		}
		after, err := reader.DiffAll(ctx, p.JigdProject, uint64(pr.MergedTx))
		if err != nil {
			return undoing{}, err
		}
		if !inverse(before, after) {
			continue
		}
		of[pr.MergedTx] = target
		if !inRange[target] {
			c.shipped[target] = true
		}
	}
	return newUndoing(of), nil
}

// inverse dice si b quita exactamente las líneas que a puso y pone las que a quitó, en los mismos archivos. Lo que no se puede
// comprobar (binarios, diffs recortados) no vale.
func inverse(a, b jigd.Diff) bool {
	read := func(d jigd.Diff, flip bool) (map[string]int, bool) {
		out := map[string]int{}
		if d.Matching > len(d.Files) {
			return nil, false
		}
		for _, f := range d.Files {
			if f.NoteCode == jigd.NoteEmptyDir {
				continue
			}
			if f.Binary || (f.Diff == "" && f.Added+f.Removed > 0) || (f.Diff == "" && f.Note != "") {
				return nil, false
			}
			pair := []string{f.Path, f.Path}
			if f.OldPath != "" {
				pair[1] = f.OldPath
			}
			slices.Sort(pair)
			key := strings.Join(pair, "\x00")
			out[key]++
			hunk := false
			for _, l := range strings.Split(f.Diff, "\n") {
				switch {
				case strings.HasPrefix(l, "@@"):
					hunk = true
				case !hunk || l == "" || (l[0] != '+' && l[0] != '-'):
				default:
					add := (l[0] == '+') != flip
					out[key+"\x00"+strconv.FormatBool(add)+l[1:]]++
				}
			}
		}
		return out, true
	}
	x, okA := read(a, false)
	y, okB := read(b, true)
	return okA && okB && len(x) > 0 && maps.Equal(x, y)
}
