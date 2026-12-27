package deps

// Revisión de dependencias de un cambio (docs/diseno/DEPENDENCIAS.md): qué paquetes añade, quita o cambia de versión una
// propuesta o un @N en sus archivos de bloqueo, qué fallos conocidos trae lo que llega y cuáles arregla lo que se va. Compara
// el texto antes y después y no guarda nada. Como el resto del paquete, no decide permisos: quien llama dice si se ven los fallos.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/deps/lockfile"
	"jighub/internal/deps/osv"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Topes de una revisión.
const (
	MaxReviewFiles   = 10
	MaxReviewBytes   = 8 << 20  // por archivo
	MaxReviewTotal   = 24 << 20 // antes y después, juntos
	maxReviewChanges = 500
)

// ErrNoChange dice que no hay tal @N en el índice del proyecto.
var ErrNoChange = errors.New("ese @N no está en el índice del proyecto") // idioma: no

// ReviewSide es un archivo de bloqueo antes y después (nil: no está).
type ReviewSide struct {
	Path          string
	Before, After []byte
}

// Fault es un fallo conocido de una de las versiones que llegan o se van.
type Fault struct {
	ID       string
	Severity string // critical | high | medium | low, o vacío sin clasificar
	Summary  string
	FixedIn  string
	Version  string
	URL      string
}

// Bump es un paquete que cambia en un archivo: versiones que se van (From) y que llegan (To). Sin From, es nuevo; sin To, se quita.
type Bump struct {
	Path      string
	Ecosystem string
	Name      string
	From, To  []string
	Added     []Fault // fallos de lo que llega que lo que se va no tenía
	Fixed     []Fault // fallos de lo que se va que lo que llega ya no tiene
}

// Review es lo que cambia en las dependencias.
type Review struct {
	Files   []string // los archivos comparados
	Changes []Bump   // primero lo que trae fallos, lo más grave delante
	Unread  []string // archivos que no se pudieron leer, o solo en parte
	NoBase  []string // ecosistemas que cambian sin una base de fallos vigente: no cuentan como revisados
	Omitted int      // archivos o cambios fuera de los topes
}

type pkgName struct{ eco, name string }

func versionsOf(ctx context.Context, path string, data []byte) (map[pkgName][]string, bool, error) {
	out := map[pkgName][]string{}
	if data == nil {
		return out, false, nil
	}
	f, err := lockfile.Parse(ctx, path, data)
	if err != nil {
		return nil, false, err
	}
	for _, k := range f.Packages {
		key := pkgName{cmp.Or(k.Ecosystem, f.Ecosystem), k.Name}
		if key.eco == "" || key.name == "" || k.Version == "" || len(key.name) > maxName || len(k.Version) > maxVersion {
			continue
		}
		if !slices.Contains(out[key], k.Version) {
			out[key] = append(out[key], k.Version)
		}
	}
	return out, f.Truncated, nil
}

func without(list, other []string) []string {
	var out []string
	for _, v := range list {
		if !slices.Contains(other, v) {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

// Review compara los archivos. faults pide además los fallos conocidos (solo para quien puede ver los avisos del proyecto).
func (s *Service) Review(ctx context.Context, sides []ReviewSide, faults bool) (Review, error) {
	var res Review
	for _, side := range sides {
		before, cut, err := versionsOf(ctx, side.Path, side.Before)
		var after map[pkgName][]string
		var cut2 bool
		if err == nil {
			after, cut2, err = versionsOf(ctx, side.Path, side.After)
		}
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			res.Unread = append(res.Unread, side.Path)
			continue
		}
		// Con un lado recortado, lo que falta parecería añadido o quitado: se dice.
		if cut || cut2 {
			res.Unread = append(res.Unread, side.Path)
		}
		res.Files = append(res.Files, side.Path)
		keys := map[pkgName]bool{}
		for k := range before {
			keys[k] = true
		}
		for k := range after {
			keys[k] = true
		}
		for k := range keys {
			from, to := without(before[k], after[k]), without(after[k], before[k])
			if len(from) > 0 || len(to) > 0 {
				res.Changes = append(res.Changes, Bump{Path: side.Path, Ecosystem: k.eco, Name: k.name, From: from, To: to})
			}
		}
	}
	byName := func(a, b Bump) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Ecosystem, b.Ecosystem), strings.Compare(a.Name, b.Name))
	}
	slices.SortFunc(res.Changes, byName)
	if faults && len(res.Changes) > 0 {
		if err := s.faults(ctx, &res); err != nil {
			return res, err
		}
		worst := func(b Bump) int {
			n := 0
			for _, f := range b.Added {
				n = max(n, severityRank(f.Severity)+1)
			}
			return n
		}
		slices.SortStableFunc(res.Changes, func(a, b Bump) int { return worst(b) - worst(a) })
	}
	if n := len(res.Changes) - maxReviewChanges; n > 0 {
		res.Changes, res.Omitted = res.Changes[:maxReviewChanges], res.Omitted+n
	}
	return res, nil
}

// faults llena Added y Fixed de cada cambio con lo que dice la base.
func (s *Service) faults(ctx context.Context, res *Review) error {
	base := s.base(s.Q)
	synced, err := base.Synced(ctx)
	if err != nil {
		return err
	}
	refs := map[string][]osv.Ref{}
	for _, b := range res.Changes {
		at, ok := synced[b.Ecosystem]
		if (!ok || !osv.Current(at)) && !slices.Contains(res.NoBase, b.Ecosystem) {
			res.NoBase = append(res.NoBase, b.Ecosystem)
		}
		if !ok {
			continue
		}
		for _, v := range slices.Concat(b.From, b.To) {
			refs[b.Ecosystem] = append(refs[b.Ecosystem], osv.Ref{Name: b.Name, Version: v})
		}
	}
	slices.Sort(res.NoBase)
	if s.Want != nil { // lo que falta se pide; lo de una propuesta que ningún proyecto usa aún se renueva al mirarlo
		want := slices.Clone(res.NoBase)
		for _, b := range res.Changes {
			if at, ok := synced[b.Ecosystem]; ok && osv.Current(at) && time.Since(at) > 24*time.Hour {
				want = append(want, b.Ecosystem)
			}
		}
		if len(want) > 0 {
			s.Want(ctx, want)
		}
	}
	found := map[string]map[osv.Ref][]osv.Vuln{}
	for eco, list := range refs {
		found[eco] = map[osv.Ref][]osv.Vuln{}
		for batch := range slices.Chunk(list, matchBatch) {
			m, err := base.Match(ctx, eco, batch)
			if err != nil {
				return err
			}
			for ref, vulns := range m {
				found[eco][ref] = vulns
			}
		}
	}
	for i := range res.Changes {
		b := &res.Changes[i]
		ids := func(versions []string) map[string]bool {
			out := map[string]bool{}
			for _, v := range versions {
				for _, x := range found[b.Ecosystem][osv.Ref{Name: b.Name, Version: v}] {
					out[x.ID] = true
					for _, a := range x.Aliases {
						out[a] = true
					}
				}
			}
			return out
		}
		only := func(versions []string, other map[string]bool) []Fault {
			var out []Fault
			seen := map[string]bool{}
			for _, v := range versions {
				for _, x := range distinct(found[b.Ecosystem][osv.Ref{Name: b.Name, Version: v}], func(string) bool { return false }) {
					known := append([]string{x.ID}, x.Aliases...)
					if slices.ContainsFunc(known, func(id string) bool { return other[id] || seen[id] }) {
						continue
					}
					for _, id := range known {
						seen[id] = true
					}
					out = append(out, Fault{ID: x.ID, Severity: severity(x.Severity), Summary: clip(x.Summary, 300), FixedIn: clip(x.FixedIn, maxVersion), Version: v, URL: link(x.URL)})
				}
			}
			slices.SortStableFunc(out, func(x, y Fault) int { return severityRank(y.Severity) - severityRank(x.Severity) })
			return out
		}
		had, has := ids(b.From), ids(b.To)
		b.Added, b.Fixed = only(b.To, had), only(b.From, has)
	}
	return nil
}

// ChangeSides son los archivos de bloqueo que cambiaron después de @since y hasta @tx, antes y después, y cuántos no caben en
// los topes. since 0 es «solo @tx».
func (s *Service) ChangeSides(ctx context.Context, read Reader, p store.Project, since, tx uint64) (sides []ReviewSide, omitted int, err error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil, 0, ErrNoChange
	}
	st, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (tx == 0 || tx > uint64(st.TouchTip) || since >= tx) {
		return nil, 0, ErrNoChange
	}
	if err != nil {
		return nil, 0, err
	}
	if since == 0 {
		since = tx - 1
	}
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT path FROM path_touch WHERE project_id = $1 AND tx > $2 AND tx <= $3 ORDER BY path LIMIT 20000`,
		p.ID, int64(since), int64(tx))
	if err != nil {
		return nil, 0, err
	}
	var paths []string
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, 0, err
		}
		if lockfile.Recognizes(path) {
			paths = append(paths, path)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	// at lee el archivo como estaba en @n: nil si no estaba. big: no cabe.
	at := func(path string, n uint64) (data []byte, big bool, err error) {
		lt, err := s.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: path, Tx: int64(n)})
		switch {
		case errors.Is(err, pgx.ErrNoRows) || err == nil && lt.Op == "delete":
			return nil, false, nil
		case err != nil:
			return nil, false, err
		case lt.Size > MaxReviewBytes:
			return nil, true, nil
		}
		data, _, err = read.ReadFile(ctx, p.JigdProject, uint64(lt.Tx), path, MaxReviewBytes)
		if jigd.IsUnsupportedFile(err) { // un enlace o un binario: se cuenta como omitido
			return nil, true, nil
		}
		return data, false, err
	}
	held := 0
	for _, path := range paths {
		if len(sides) >= MaxReviewFiles || held >= MaxReviewTotal {
			omitted++
			continue
		}
		before, big, err := at(path, since)
		if err != nil {
			return nil, 0, err
		}
		after, big2, err := at(path, tx)
		if err != nil {
			return nil, 0, err
		}
		if big || big2 {
			omitted++
			continue
		}
		held += len(before) + len(after)
		sides = append(sides, ReviewSide{Path: path, Before: before, After: after})
	}
	return sides, omitted, nil
}
