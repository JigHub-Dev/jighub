package migrate

import (
	"context"
	"slices"
	"strings"

	"jighub/internal/jigd"
)

// Mirror es lo que hace falta de jigd para saber qué @N es cada confirmación de git: el índice del espejo (`git_index`, P4.7). *jigd.Client
// lo cumple.
type Mirror interface {
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
	GitCommits(ctx context.Context, project string, from, to uint64) ([]jigd.GitCommit, error)
	Call(ctx context.Context, op string, args map[string]any, out any) error
}

// Place es dónde quedó una confirmación en el tronco. Exact: el árbol de ese @N es el suyo; si no, es de una rama fusionada que llegó
// al tronco en ese @N. Tx 0: no está.
type Place struct {
	Tx    uint64
	Exact bool
}

// CommitIndex dice a qué @N corresponde cada SHA de git. Se arma una vez por migración, al primer uso, y vale mientras dure.
type CommitIndex struct {
	bySHA map[string]Place
	tip   uint64
	// sorted son los SHA conocidos en orden, para buscar uno abreviado; nil hasta que hace falta.
	sorted []string
	// Missing es cuántos @N el espejo todavía no había exportado (sin SHA): un tag que caiga ahí no se puede enlazar.
	Missing int
}

// BuildIndex recorre el espejo de jigd. Antes le pide ponerse al día (`git_mirror` con `sync`): un proyecto recién importado puede tener
// el espejo atrasado, y sin eso los últimos @N no tendrían SHA. Si esa petición falla se sigue con lo que haya.
func BuildIndex(ctx context.Context, m Mirror, project string) (*CommitIndex, error) {
	_ = m.Call(ctx, "git_mirror", map[string]any{"project": project, "sync": true}, nil)
	info, err := m.ProjectInfo(ctx, project)
	if err != nil {
		return nil, err
	}
	ix := &CommitIndex{bySHA: map[string]Place{}, tip: info.Tip}
	for from := uint64(1); from <= info.Tip; {
		to := from + 999
		if to > info.Tip {
			to = info.Tip
		}
		entries, err := m.GitCommits(ctx, project, from, to)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.Commit == nil || *e.Commit == "" {
				ix.Missing++
				continue
			}
			ix.Add(*e.Commit, Place{Tx: e.Tx, Exact: true})
		}
		from = to + 1
	}
	return ix, nil
}

// Add anota un SHA conocido; el último gana.
func (ix *CommitIndex) Add(sha string, at Place) {
	ix.bySHA[strings.ToLower(sha)], ix.sorted = at, nil
}

// abbrevMin es lo menos que mide un SHA abreviado para buscarlo (Bitbucket da el de la fusión con 12 cifras).
const abbrevMin = 12

// Find devuelve dónde quedó un SHA (en minúsculas o mayúsculas), o Place{} si ninguno coincide. Uno abreviado vale solo si un
// único SHA conocido empieza así.
func (ix *CommitIndex) Find(sha string) Place {
	if ix == nil {
		return Place{}
	}
	sha = strings.ToLower(strings.TrimSpace(sha))
	if at, ok := ix.bySHA[sha]; ok || len(sha) < abbrevMin || len(sha) >= 64 {
		return at
	}
	if ix.sorted == nil {
		ix.sorted = make([]string, 0, len(ix.bySHA))
		for full := range ix.bySHA {
			ix.sorted = append(ix.sorted, full)
		}
		slices.Sort(ix.sorted)
	}
	i, _ := slices.BinarySearch(ix.sorted, sha)
	if i == len(ix.sorted) || !strings.HasPrefix(ix.sorted[i], sha) || i+1 < len(ix.sorted) && strings.HasPrefix(ix.sorted[i+1], sha) {
		return Place{}
	}
	return ix.bySHA[ix.sorted[i]]
}

// Tip es la punta del tronco cuando se armó el índice.
func (ix *CommitIndex) Tip() uint64 { return ix.tip }

// Len es cuántos SHA conoce.
func (ix *CommitIndex) Len() int { return len(ix.bySHA) }

// NewIndex arma un índice con SHA ya conocidos (para pruebas).
func NewIndex(tip uint64, shas map[string]uint64) *CommitIndex {
	ix := &CommitIndex{bySHA: map[string]Place{}, tip: tip}
	for s, tx := range shas {
		ix.Add(s, Place{Tx: tx, Exact: true})
	}
	return ix
}

// AddBranches anota lo que llegó al tronco por una fusión: cada commit de una rama, en el @N del primer commit del tronco que
// lo trajo y sin ser exacto. parents es la historia de git y tip, su último commit que está en el tronco. Devuelve lo anotado.
func (ix *CommitIndex) AddBranches(tip string, parents map[string][]string) (shas []string, txs []int64) {
	var chain []string // la línea de primeros padres, de la punta hacia atrás
	onChain := map[string]bool{}
	for c := strings.ToLower(tip); c != "" && !onChain[c]; {
		chain, onChain[c] = append(chain, c), true
		p := parents[c]
		if len(p) == 0 {
			break
		}
		c = p[0]
	}
	for _, c := range slices.Backward(chain) { // del más antiguo al más nuevo: gana la fusión que lo trajo primero
		at := ix.bySHA[c]
		if at.Tx == 0 || len(parents[c]) < 2 {
			continue
		}
		todo := slices.Clone(parents[c][1:])
		for len(todo) > 0 {
			s := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if _, known := ix.bySHA[s]; known || s == "" || onChain[s] {
				continue
			}
			ix.Add(s, Place{Tx: at.Tx})
			shas, txs = append(shas, s), append(txs, int64(at.Tx))
			todo = append(todo, parents[s]...)
		}
	}
	return shas, txs
}
