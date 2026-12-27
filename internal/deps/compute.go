package deps

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/deps/lockfile"
	"jighub/internal/deps/osv"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// found es un archivo de bloqueo vigente en el índice de rutas.
type found struct {
	path string
	tx   int64
}

// reading es lo leído de un archivo que cambió.
type reading struct {
	file store.UpsertDepsFileParams
	rows []pkgRow
}

// pkgRow es una fila de deps_package, como la recibe InsertDepsPackages.
type pkgRow struct {
	Ecosystem string   `json:"ecosystem"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Direct    bool     `json:"direct"`
	Dev       bool     `json:"dev"`
	Requires  []string `json:"requires"`
	SinceTx   int64    `json:"since_tx"`
	License   string   `json:"license"`
}

func (r pkgRow) key() string { return r.Ecosystem + "\x00" + r.Name + "\x00" + r.Version }

// Compute pone al día las dependencias del tronco principal de un proyecto: relee los archivos de bloqueo que cambiaron, vuelve a
// cruzar todo con la base de fallos y avisa de lo grave que sea nuevo. Repetirlo sin cambios no escribe nada distinto.
func (s *Service) Compute(ctx context.Context, p store.Project) error {
	ist, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // todavía no hay índice: el próximo refresco lo vuelve a pedir
	}
	if err != nil {
		return err
	}
	upTo := ist.TouchTip
	if upTo <= 0 {
		return nil
	}
	if err := s.Q.EnsureDepsState(ctx, p.ID); err != nil {
		return err
	}
	if err := s.Q.MarkDepsTried(ctx, p.ID); err != nil { // antes de lo que puede fallar siempre
		return err
	}
	all, omitted, err := s.lockfiles(ctx, p.ID)
	if err != nil {
		return err
	}
	reads, err := s.read(ctx, p, all, omitted)
	if err != nil {
		return err
	}
	if err := s.save(ctx, p, upTo, omitted, all, reads); err != nil {
		return fmt.Errorf("dependencias de %s: %w", p.Slug, err) // idioma: no
	}
	return s.Notice(ctx, p)
}

// lockfiles son los archivos de bloqueo vigentes, los de menos carpetas primero, hasta el tope; y los que quedaron fuera.
func (s *Service) lockfiles(ctx context.Context, project uuid.UUID) ([]found, []found, error) {
	var out []found
	var paths []string
	after := ""
	for {
		rows, err := s.Q.ListDepsPaths(ctx, store.ListDepsPathsParams{ProjectID: project, After: after, Lim: pathPage})
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			if len(r.Path) <= maxPath && lockfile.Recognizes(r.Path) { // Recognizes ya salta vendor, node_modules y compañía
				out = append(out, found{path: r.Path, tx: r.Tx})
				paths = append(paths, r.Path)
			}
		}
		if len(rows) < pathPage {
			break
		}
		after = rows[len(rows)-1].Path
	}
	// Un manifiesto con su bloqueo al lado sobra; y los bloqueos van antes, para que el tope no se lo lleven los manifiestos.
	read, omitted := orderLockfiles(out, paths)
	return read, omitted, nil
}

// sortLockfiles pone los bloqueos antes que los manifiestos y, dentro de cada grupo, los de menos carpetas primero.
func sortLockfiles(out []found) {
	declared := func(p string) int {
		if lockfile.Declared(p) {
			return 1
		}
		return 0
	}
	slices.SortFunc(out, func(a, b found) int {
		return cmp.Or(cmp.Compare(declared(a.path), declared(b.path)), cmp.Compare(strings.Count(a.path, "/"), strings.Count(b.path, "/")),
			cmp.Compare(a.path, b.path))
	})
}

// read lee de jig los archivos que cambiaron desde lo guardado (o que habían quedado cortados), dentro del tope de paquetes. Lo que
// conserva sus filas sin volver a leerse (roto, desaparecido o fuera del tope de archivos) ocupa su parte antes que nada; si un
// archivo resulta roto en esta vuelta, se repite con lo suyo ya apartado, para que los leídos antes no se queden con ello.
func (s *Service) read(ctx context.Context, p store.Project, all, omitted []found) ([]reading, error) {
	old, err := s.Q.ListDepsFiles(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	have := map[string]store.DepsFile{}
	for _, f := range old {
		have[f.Path] = f
	}
	held := map[string]*reading{} // conserva sus filas; con reading, además hay que guardar su porqué
	for _, f := range omitted {
		held[f.path] = nil
	}
	for _, f := range all {
		if o, ok := have[f.path]; ok && o.Error != "" && o.Tx == f.tx {
			held[f.path] = nil
		}
	}
	for {
		budget, edges := MaxPackages, MaxEdges
		for path := range held {
			budget, edges = budget-int(have[path].Packages), edges-int(have[path].Edges)
		}
		var out []reading
		again := false
		for _, f := range all {
			if r, ok := held[f.path]; ok {
				if r != nil {
					out = append(out, *r)
				}
				continue
			}
			o, ok := have[f.path]
			if ok && o.Tx == f.tx && !o.Truncated && int(o.Packages) <= budget && int(o.Edges) <= edges {
				budget, edges = budget-int(o.Packages), edges-int(o.Edges)
				continue
			}
			r, exists, err := s.readOne(ctx, p, f, budget, edges)
			if err != nil {
				return nil, err
			}
			if (!exists || r.file.Error != "") && o.Packages > 0 {
				held[f.path], again = nil, true
				if exists {
					held[f.path] = &r
				}
				continue
			}
			if !exists {
				continue
			}
			budget, edges = budget-len(r.rows), edges-int(r.file.Edges)
			out = append(out, r)
		}
		if !again {
			return out, nil
		}
	}
}

// readOne lee y analiza un archivo. ok false: ya no está. Un archivo que no se entiende se guarda con su porqué; un fallo de jig se
// devuelve para reintentar.
func (s *Service) readOne(ctx context.Context, p store.Project, f found, budget, edgeBudget int) (reading, bool, error) {
	r := reading{file: store.UpsertDepsFileParams{ProjectID: p.ID, Path: f.path, Tx: f.tx}}
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(f.tx), f.path, lockfile.MaxBytes)
	var big *jigd.ContentTooLarge
	switch {
	case errors.As(err, &big):
		r.file.Error = textos.CodigoAnalisisArchivoGrande.En(idioma.ES)
		return r, true, nil
	case jigd.IsNotFound(err):
		return r, false, nil
	case jigd.IsUnsupportedFile(err):
		r.file.Error = textos.CodigoAnalisisArchivoEnlace.En(idioma.ES)
		return r, true, nil
	case err != nil:
		return r, false, fmt.Errorf("dependencias de %s: %s en @%d: %w", p.Slug, f.path, f.tx, err) // idioma: no
	}
	parsed, err := lockfile.Parse(ctx, f.path, data)
	if err != nil {
		if ctx.Err() != nil {
			return r, false, ctx.Err()
		}
		r.file.Error = clip(textos.CodigoAnalisisNoSeLeyo.En(idioma.ES)+err.Error(), 200)
		return r, true, nil
	}
	since, err := s.Q.ListDepsSince(ctx, store.ListDepsSinceParams{ProjectID: p.ID, Path: f.path})
	if err != nil {
		return r, false, err
	}
	seen := map[string]int64{}
	for _, o := range since {
		seen[pkgRow{Ecosystem: o.Ecosystem, Name: o.Name, Version: o.Version}.key()] = o.SinceTx
	}
	var edges int
	r.rows, edges, r.file.Truncated = rows(parsed, f.tx, seen, budget, edgeBudget)
	r.file.Edges = int32(edges)
	r.file.Truncated = r.file.Truncated || parsed.Truncated
	r.file.Ecosystem = parsed.Ecosystem
	r.file.KnowsDirect, r.file.KnowsDev = says(f.path, data)
	if parsed.Truncated {
		r.file.KnowsDirect = false // sin todas las aristas no se puede afirmar que algo no sea directo
	}
	r.file.Packages = int32(len(r.rows))
	return r, true, nil
}

// rows pasa lo analizado a filas: sin repetidos, sin nombres desmedidos, hasta limit paquetes y edgeLimit relaciones (devuelve
// cuántas gastó). seen da desde qué @N estaba cada versión.
func rows(f lockfile.File, tx int64, seen map[string]int64, limit, edgeLimit int) (out []pkgRow, edges int, truncated bool) {
	index := map[string]int{}
	for _, k := range f.Packages {
		r := pkgRow{Ecosystem: cmp.Or(k.Ecosystem, f.Ecosystem), Name: k.Name, Version: k.Version, Direct: k.Direct, Dev: k.Dev,
			Requires: []string{}, SinceTx: tx, License: k.License}
		if r.Ecosystem == "" || r.Name == "" || r.Version == "" {
			continue // el propio proyecto o una carpeta local: no es algo que tenga fallos publicados
		}
		if len(r.Name) > maxName || len(r.Version) > maxVersion || !utf8.ValidString(r.Name+r.Version) || strings.ContainsRune(r.Name+r.Version, 0) {
			truncated = true
			continue
		}
		for _, q := range k.Requires {
			if len(r.Requires) >= maxRequires || edges >= edgeLimit {
				truncated = true
				break
			}
			if len(q) <= maxName+1+maxVersion && utf8.ValidString(q) && !strings.ContainsRune(q, 0) {
				r.Requires = append(r.Requires, q)
				edges++
			}
		}
		if i, ok := index[r.key()]; ok {
			have := &out[i]
			have.Direct, have.Dev = have.Direct || r.Direct, have.Dev && r.Dev
			have.Requires = union(have.Requires, r.Requires)
			have.License = cmp.Or(have.License, r.License)
			continue
		}
		if len(out) >= limit {
			truncated = true
			continue
		}
		if old, ok := seen[r.key()]; ok {
			r.SinceTx = min(old, tx)
		}
		index[r.key()] = len(out)
		out = append(out, r)
	}
	for i := range out {
		if out[i].Requires == nil { // union de dos vacías
			out[i].Requires = []string{}
		}
	}
	return out, edges, truncated
}

// save escribe los archivos y los avisos en una sola transacción. Lo que quedó fuera del tope de archivos conserva lo que ya
// se había leído de él.
func (s *Service) save(ctx context.Context, p store.Project, upTo int64, omitted, all []found, reads []reading) error {
	tx, err := db.Begin(ctx, s.Pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	row, err := q.LockDepsProject(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // se desligó o quedó en duda mientras se leía
	}
	if err != nil {
		return err
	}
	if row.JigdProject != p.JigdProject || !sameMs(row.JigdCreatedMs, p.JigdCreatedMs) {
		return nil // la fila es ahora de otro proyecto de jig
	}
	st, err := q.LockDepsState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // se limpió
	}
	if err != nil {
		return err
	}
	if st.Tx > upTo {
		return nil // otro cálculo más nuevo llegó antes
	}
	old, err := q.ListDepsFiles(ctx, p.ID)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, f := range slices.Concat(all, omitted) {
		keep[f.path] = true
	}
	prev := map[string]store.DepsFile{}
	for _, f := range old {
		prev[f.Path] = f
		if !keep[f.Path] {
			if err := q.DeleteDepsFile(ctx, store.DeleteDepsFileParams{ProjectID: p.ID, Path: f.Path}); err != nil {
				return err
			}
		}
	}
	for _, r := range reads {
		// Un archivo que ahora no se entiende conserva su última lectura buena: si se borrara, sus avisos se cerrarían como resueltos.
		o, read := prev[r.file.Path]
		broken := read && r.file.Error != ""
		if broken {
			r.file.Ecosystem, r.file.Packages, r.file.Edges, r.file.Truncated = o.Ecosystem, o.Packages, o.Edges, o.Truncated
			r.file.KnowsDirect, r.file.KnowsDev = o.KnowsDirect, o.KnowsDev
		}
		if err := q.UpsertDepsFile(ctx, r.file); err != nil {
			return err
		}
		if broken {
			continue
		}
		if err := q.DeleteDepsPackages(ctx, store.DeleteDepsPackagesParams{ProjectID: p.ID, Path: r.file.Path}); err != nil {
			return err
		}
		if len(r.rows) == 0 {
			continue
		}
		raw, err := json.Marshal(r.rows)
		if err != nil {
			return err
		}
		if err := q.InsertDepsPackages(ctx, store.InsertDepsPackagesParams{ProjectID: p.ID, Path: r.file.Path, Rows: raw}); err != nil {
			return err
		}
	}
	mark, over, err := s.cross(ctx, q, p)
	if err != nil {
		return err
	}
	if err := q.SetDepsState(ctx, store.SetDepsStateParams{Tx: upTo, OsvSync: mark, Omitted: int32(len(omitted)), AlertsOmitted: int32(over),
		ProjectID: p.ID}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// Un ecosistema recién adoptado no espera a la pasada. Por un archivado no se pide: el repaso no lo recalcularía.
	if s.Want != nil && !p.ArchivedAt.Valid {
		missing, err := s.Unchecked(ctx, []uuid.UUID{p.ID})
		if err != nil {
			return err
		}
		if len(missing[p.ID]) > 0 {
			s.Want(ctx, missing[p.ID])
		}
	}
	return nil
}

func sameMs(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// SyncMark resume las descargas de la base: cambia cuando alguna se actualiza. Vacía, no hay base.
func (s *Service) SyncMark(ctx context.Context) (string, error) {
	synced, err := s.base(s.Q).Synced(ctx)
	if err != nil {
		return "", err
	}
	return syncMark(synced), nil
}

func syncMark(synced map[string]time.Time) string {
	parts := make([]string, 0, len(synced))
	for eco, at := range synced {
		parts = append(parts, eco+"="+strconv.FormatInt(at.Unix(), 10))
	}
	slices.Sort(parts)
	return strings.Join(parts, ";")
}

// cross cruza las versiones usadas con la base y abre, actualiza o cierra avisos, como mucho MaxAlerts abiertos (los más
// graves). Devuelve la marca de la base usada y cuántos fallos quedaron fuera.
func (s *Service) cross(ctx context.Context, q *store.Queries, p store.Project) (string, int, error) {
	base := s.base(q)
	synced, err := base.Synced(ctx)
	if err != nil {
		return "", 0, err
	}
	used, err := q.ListDepsUsed(ctx, p.ID)
	if err != nil {
		return "", 0, err
	}
	old, err := q.ListDepsAlerts(ctx, store.ListDepsAlertsParams{ProjectID: p.ID, Lim: maxAlertRows})
	if err != nil {
		return "", 0, err
	}
	present := map[string]bool{}
	refs := map[string][]osv.Ref{}
	since := map[string]int64{}
	for _, u := range used {
		k := u.Ecosystem + "\x00" + u.Name + "\x00" + u.Version
		present[k], since[k] = true, u.SinceTx
		if _, ok := synced[u.Ecosystem]; ok {
			refs[u.Ecosystem] = append(refs[u.Ecosystem], osv.Ref{Name: u.Name, Version: u.Version})
		}
	}
	known := map[string]bool{}     // versión y fallo que ya tienen aviso
	dismissed := map[string]bool{} // y de ellos, los descartados
	for _, a := range old {
		k := a.Ecosystem + "\x00" + a.Name + "\x00" + a.Version + "\x00" + a.VulnID
		known[k], dismissed[k] = true, a.DismissedAt.Valid
	}
	open := map[string]bool{} // de los que ya tienen aviso, los que la base sigue diciendo
	// Los candidatos a aviso se recortan sobre la marcha: la memoria no crece con lo que diga la base.
	var picked, also []candidate
	over := 0
	trim := func() {
		slices.SortFunc(picked, candidate.compare)
		if len(picked) > MaxAlerts {
			over += len(picked) - MaxAlerts
			picked = picked[:MaxAlerts]
		}
	}
	for eco, list := range refs {
		for batch := range slices.Chunk(list, matchBatch) {
			matched, err := base.Match(ctx, eco, batch)
			if err != nil {
				return "", 0, err
			}
			for ref, vulns := range matched {
				k := eco + "\x00" + ref.Name + "\x00" + ref.Version
				if !present[k] {
					continue
				}
				for _, v := range distinct(vulns, func(id string) bool { return known[k+"\x00"+id] }) {
					key := k + "\x00" + v.ID
					c := candidate{known: known[key], UpsertDepsAlertParams: store.UpsertDepsAlertParams{ProjectID: p.ID, Ecosystem: eco,
						Name: ref.Name, Version: ref.Version, VulnID: v.ID, Aliases: aliases(v.Aliases), Summary: clip(v.Summary, 300),
						Severity: severity(v.Severity), FixedIn: clip(v.FixedIn, maxVersion), Url: link(v.URL), FirstTx: since[k]}}
					if known[key] {
						open[key] = true
					}
					if dismissed[key] { // ya tiene fila y motivo: se pone al día sin ocupar sitio
						also = append(also, c)
						continue
					}
					if picked = append(picked, c); len(picked) >= 2*MaxAlerts {
						trim()
					}
				}
			}
		}
	}
	trim()
	kept := map[string]bool{}
	for _, c := range append(also, picked...) {
		if err := q.UpsertDepsAlert(ctx, c.UpsertDepsAlertParams); err != nil {
			return "", 0, err
		}
		kept[c.Ecosystem+"\x00"+c.Name+"\x00"+c.Version+"\x00"+c.VulnID] = true
	}
	var gone, evicted []uuid.UUID
	for _, a := range old {
		if a.ResolvedAt.Valid {
			continue
		}
		k := a.Ecosystem + "\x00" + a.Name + "\x00" + a.Version
		// Sin base de ese ecosistema no se sabe si el fallo sigue publicado: solo se cierra si la versión ya no está.
		_, checked := synced[a.Ecosystem]
		switch key := k + "\x00" + a.VulnID; {
		case !present[k] || (checked && !open[key]):
			gone = append(gone, a.ID)
		case checked && !kept[key] && !a.DismissedAt.Valid: // sigue publicado, pero ya no está entre los más graves
			evicted = append(evicted, a.ID)
		}
	}
	if len(gone) > 0 {
		if err := q.ResolveDepsAlerts(ctx, store.ResolveDepsAlertsParams{ProjectID: p.ID, Ids: gone}); err != nil {
			return "", 0, err
		}
	}
	if len(evicted) > 0 {
		if err := q.DeleteDepsAlerts(ctx, store.DeleteDepsAlertsParams{ProjectID: p.ID, Ids: evicted}); err != nil {
			return "", 0, err
		}
	}
	return syncMark(synced), over, nil
}

// candidate es un fallo que podría tener aviso.
type candidate struct {
	store.UpsertDepsAlertParams
	known bool // ya lo tiene
}

// compare ordena por lo que merece quedarse: lo más grave; a igual gravedad, lo que ya tenía aviso y lo más antiguo.
func (c candidate) compare(o candidate) int {
	had := func(x candidate) int {
		if x.known {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(severityRank(o.Severity), severityRank(c.Severity)), cmp.Compare(had(o), had(c)),
		cmp.Compare(c.FirstTx, o.FirstTx), cmp.Compare(c.Ecosystem, o.Ecosystem), cmp.Compare(c.Name, o.Name),
		cmp.Compare(c.Version, o.Version), cmp.Compare(c.VulnID, o.VulnID))
}

// distinct junta las entradas que son el mismo fallo (una es alias de otra): la base trae a menudo la de GitHub y la del propio
// ecosistema. Gana la que ya tenía aviso, para que un descarte no se pierda; si no, la más grave.
func distinct(vulns []osv.Vuln, known func(id string) bool) []osv.Vuln {
	list := slices.Clone(vulns)
	slices.SortFunc(list, func(a, b osv.Vuln) int {
		ka, kb := 0, 0
		if known(a.ID) {
			ka = 1
		}
		if known(b.ID) {
			kb = 1
		}
		return cmp.Or(cmp.Compare(kb, ka), cmp.Compare(severityRank(b.Severity), severityRank(a.Severity)), cmp.Compare(a.ID, b.ID))
	})
	at := map[string]int{}
	var out []osv.Vuln
	for _, v := range list {
		ids := append([]string{v.ID}, v.Aliases...)
		i := -1
		for _, id := range ids {
			if n, ok := at[id]; ok {
				i = n
				break
			}
		}
		if i < 0 {
			i = len(out)
			out = append(out, v)
		} else {
			have := &out[i]
			if severityRank(v.Severity) > severityRank(have.Severity) {
				have.Severity = v.Severity
			}
			have.FixedIn = cmp.Or(have.FixedIn, v.FixedIn)
			have.Summary = cmp.Or(have.Summary, v.Summary)
			have.URL = cmp.Or(have.URL, v.URL)
			have.Aliases = union(have.Aliases, slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == have.ID }))
		}
		for _, id := range ids {
			at[id] = i
		}
	}
	return out
}

func aliases(a []string) []string {
	if len(a) > 20 {
		a = a[:20]
	}
	return append([]string{}, a...) // nunca nil: la columna no admite NULL
}

func severity(s string) string {
	if severityRank(s) == 0 {
		return ""
	}
	return s
}

// link deja solo direcciones https: se pintan como enlace.
func link(u string) string {
	if !strings.HasPrefix(u, "https://") || len(u) > 500 {
		return ""
	}
	return u
}

// clip recorta a n letras.
func clip(s string, n int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
