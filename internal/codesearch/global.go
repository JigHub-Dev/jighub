package codesearch

// La búsqueda de texto en el código de todos los proyectos que quien busca puede leer (docs/diseno/BUSQUEDA-ENTRE-PROYECTOS.md).
//
// Gasta como una búsqueda normal: el mismo hueco (Enter), la misma memoria apartada, el mismo plazo, trabajo, cuota y tope de
// líneas, repartidos entre los proyectos. Qué proyectos se miran sale de la consulta de proyectos visibles ANTES de buscar: de
// los demás no se lee nada, así que ni las cifras ni el «quedan más» dicen nada de ellos.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// GlobalProjects es cuántos proyectos se miran como mucho en una tanda; los demás, siguiendo desde Across.Next.
const GlobalProjects = 50

// GlobalWall es lo que dura como mucho una tanda, contando lo que tarda en leerse de jig la lista de archivos de cada proyecto.
var GlobalWall = 12 * time.Second

const (
	globalFiles    = 5  // archivos que se conservan por proyecto; el resto se ve en la búsqueda del proyecto
	globalMinLines = 10 // parte mínima de líneas de un proyecto
	globalMinSlice = 200 * time.Millisecond
	globalContext  = 2
	maxAfter       = 200
)

// Por qué una tanda no llegó a todos sus proyectos.
const (
	StopTime  = "tiempo"
	StopLines = "lineas"
	StopBusy  = "ocupado"
	StopQuota = "cuota"
)

// Range es a qué proyectos se limita una búsqueda: lo que dicen org: y proyecto: en la consulta, y desde dónde se sigue.
type Range struct {
	Org     string
	Project string // «organización/nombre»
	After   string // «organización/nombre» del último ya mirado
}

// SplitRange aparta org: y proyecto: (o repo:) de la consulta; lo demás lo lee ParseQuery. Entre comillas es texto que buscar.
func SplitRange(raw string) (string, Range) {
	var r Range
	var keep strings.Builder
	rest := raw
	for {
		trimmed := strings.TrimLeft(rest, " \t")
		gap := rest[:len(rest)-len(trimmed)]
		if trimmed == "" {
			break
		}
		tok, after := nextToken(trimmed)
		rest = after
		if key, val, found := strings.Cut(tok, ":"); found {
			if val = strings.Trim(val, `"`); val != "" {
				switch strings.ToLower(key) {
				case "org":
					r.Org = val
					continue
				case "proyecto", "project", "repo":
					r.Project = val
					continue
				}
			}
		}
		if keep.Len() > 0 {
			keep.WriteString(gap)
		}
		keep.WriteString(tok)
	}
	return keep.String(), r
}

// Target es un proyecto que quien busca puede leer.
type Target struct {
	Project store.Project
	Org     string // slug de su organización
}

// Name es «organización/proyecto».
func (t Target) Name() string { return t.Org + "/" + t.Project.Slug }

// QueryError es una consulta que no se puede buscar, con su explicación.
type QueryError struct{ Reason, Hint string }

func (e *QueryError) Error() string { return e.Reason }

// Targets devuelve los proyectos de una tanda, en orden de organización y nombre, y si quedan más. Todo sale de la lista de
// proyectos visibles: uno que no se puede leer responde igual que uno que no existe.
func Targets(ctx context.Context, az *authz.Authorizer, q store.Querier, actor authz.Actor, rng Range, limit int) (targets []Target, more bool, err error) {
	if rng.Project != "" {
		org, slug, found := strings.Cut(rng.Project, "/")
		if !found {
			org, slug = rng.Org, rng.Project
		}
		if org == "" {
			return nil, false, &QueryError{Reason: "proyecto: se escribe como organización/nombre.", Hint: "Por ejemplo proyecto:acme/web, o org:acme proyecto:web."}
		}
		if rng.After != "" || (rng.Org != "" && rng.Org != org) {
			return nil, false, nil
		}
		o, err := q.GetOrgBySlug(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: o.ID, Slug: slug})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		// Las mismas reglas que la lista, con su política de segundo factor y de SSO.
		seen, err := az.ReadableAmong(ctx, actor, []uuid.UUID{p.ID})
		if err != nil || len(seen) == 0 {
			return nil, false, err
		}
		return []Target{{Project: seen[0], Org: o.Slug}}, false, nil
	}
	afterOrg, afterSlug, _ := strings.Cut(rng.After, "/")
	if rng.Org != "" && afterOrg != rng.Org {
		afterOrg, afterSlug = rng.Org, ""
	}
	rows, err := az.VisibleProjectsPage(ctx, actor, afterOrg, afterSlug, limit+1)
	if err != nil {
		return nil, false, err
	}
	orgs := map[uuid.UUID]string{}
	for _, p := range rows {
		slug, known := orgs[p.OrgID]
		if !known {
			o, err := q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return nil, false, err
			}
			slug, orgs[p.OrgID] = o.Slug, o.Slug
		}
		if rng.Org != "" && slug != rng.Org {
			break
		}
		if len(targets) == limit {
			return targets, true, nil
		}
		targets = append(targets, Target{Project: p, Org: slug})
	}
	return targets, false, nil
}

// ProjectHits es lo hallado en un proyecto.
type ProjectHits struct {
	Target
	Tx        uint64 // el @N que se miró: el último que tiene índice
	Files     []FileResult
	MoreFiles int // archivos con coincidencias que no van en Files
	Lines     int
	Cut       bool // llegó a su parte de las líneas: puede haber más
	Partial   bool // no se miró entero
	// Last son los últimos cambios de Files, por @N. Faltan los que el índice del tronco aún no tiene.
	Last map[uint64]FileChange
}

const whyNoIndex = "todavía no tiene índice de búsqueda"

// Unsearched es un proyecto de la tanda que no se miró, o no entero sin hallar nada, y por qué.
type Unsearched struct {
	Target
	Why string
	// NoIndex: aún no tiene índice de texto; quien llama puede pedirlo.
	NoIndex bool
}

// Across es el resultado de una tanda. Todas sus cifras son de proyectos que quien busca puede leer.
type Across struct {
	Hits       []ProjectHits
	Unsearched []Unsearched
	Searched   int    // proyectos en los que se buscó
	Projects   int    // proyectos de esta tanda
	Lines      int    // líneas coincidentes
	Next       string // para seguir: el «organización/nombre» del último dado por mirado; "" si no quedan
	Stopped    string // por qué no se llegó a todos los de la tanda (Stop…); "" si se llegó
	Elapsed    time.Duration
}

// AcrossQuery es lo que se pidió.
type AcrossQuery struct {
	Raw               string
	Regex, Case, Word bool
	After             string
}

// Everywhere busca en los proyectos que actor puede leer. Quien llama ya entró con Enter y apartó la memoria de una búsqueda.
// Los errores de la consulta son *QueryError, *SyntaxError o *UnknownLangError; los del servidor, ErrBusy, ErrQuota o el que sea.
func Everywhere(ctx context.Context, az *authz.Authorizer, q store.Querier, db DB, jd TreeReader, actor authz.Actor, in AcrossQuery) (Across, error) {
	rest, rng := SplitRange(strings.TrimSpace(in.Raw))
	if len(in.After) <= maxAfter {
		rng.After = in.After
	}
	pat, filt := ParseQuery(rest)
	if !in.Regex {
		pat = Unquote(pat)
	}
	switch {
	case len(in.Raw) > 2*MaxPattern:
		return Across{}, &QueryError{Reason: "La consulta es demasiado larga."}
	case filt.TooBig:
		return Across{}, &QueryError{Reason: "Son demasiados filtros o comodines.", Hint: "Usa como mucho diez filtros, y ocho * o ? en cada ruta."}
	case strings.TrimSpace(pat) == "":
		return Across{}, &QueryError{Reason: "Falta el texto que buscar.", Hint: "Los filtros solos no buscan nada."}
	}
	m, err := CompileFor(ctx, Options{Pattern: pat, Regex: in.Regex, CaseSensitive: in.Case, Word: in.Word})
	if err != nil {
		return Across{}, err
	}
	targets, more, err := Targets(ctx, az, q, actor, rng, GlobalProjects)
	if err != nil {
		return Across{}, err
	}
	return searchAcross(ctx, db, jd, targets, more, m, filt)
}

// workSpent dice si la petición ya gastó el trabajo de una búsqueda.
func workSpent(ctx context.Context) bool {
	h, ok := ctx.Value(heldKey{}).(*held)
	return ok && h.work.Load() > maxSearchWork
}

// searchAcross busca en los proyectos de una tanda, repartiendo entre ellos las líneas y el plazo de una búsqueda: lo que un
// proyecto no gasta pasa a los siguientes.
func searchAcross(ctx context.Context, db DB, jd TreeReader, targets []Target, more bool, m *Matcher, f Filters) (Across, error) {
	start := time.Now()
	wall, cancel := context.WithDeadline(ctx, start.Add(GlobalWall))
	defer cancel()
	res := Across{Projects: len(targets)}
	last, remaining := "", DefaultMaxMatches
	stop := func(why string) (Across, error) {
		res.Stopped, res.Next, res.Elapsed = why, last, time.Since(start)
		return res, nil
	}
	for i, t := range targets {
		left := timeLeft(ctx)
		if i > 0 { // del primero siempre se dice algo: si no, seguir desde aquí no avanzaría
			switch {
			case remaining <= 0:
				return stop(StopLines)
			case wall.Err() != nil || left <= 0 || workSpent(ctx):
				return stop(StopTime)
			}
		}
		n := len(targets) - i
		share := max(remaining/n, min(remaining, globalMinLines))
		slice := max(left/time.Duration(n), min(left, globalMinSlice), time.Millisecond)
		hits, why, err := searchOne(ctx, wall, db, jd, t, m, f, share, slice)
		var unknown *UnknownLangError
		switch {
		case ctx.Err() != nil:
			return res, ctx.Err()
		case errors.As(err, &unknown):
			return res, err
		case errors.Is(err, ErrQuota), errors.Is(err, ErrBusy):
			if i == 0 {
				return res, err
			}
			if errors.Is(err, ErrQuota) {
				return stop(StopQuota)
			}
			return stop(StopBusy)
		case err != nil && (errors.Is(err, ErrSlowFilter) || wall.Err() != nil):
			if i > 0 { // otra tanda le da el plazo entero
				return stop(StopTime)
			}
			why = "tardaba demasiado: búscalo en su propia página"
		case err != nil:
			slog.Warn("búsqueda entre proyectos: no se pudo buscar", "proyecto", t.Name(), "error", err)
			why = "no se pudo leer"
		}
		last = t.Name()
		if why != "" {
			res.Unsearched = append(res.Unsearched, Unsearched{Target: t, Why: why, NoIndex: why == whyNoIndex})
			continue
		}
		res.Searched++
		res.Lines += hits.Lines
		remaining -= hits.Lines
		switch {
		case len(hits.Files) > 0:
			res.Hits = append(res.Hits, *hits)
		case hits.Partial:
			res.Unsearched = append(res.Unsearched, Unsearched{Target: t, Why: "no se miró entero: búscalo en su propia página"})
		}
	}
	if more {
		res.Next = last
	}
	res.Elapsed = time.Since(start)
	return res, nil
}

// searchOne busca en un proyecto ya autorizado, en el último @N que tiene índice: aquí no se indexa nada. why dice por qué no
// se miró.
func searchOne(ctx, wall context.Context, db DB, jd TreeReader, t Target, m *Matcher, f Filters, maxLines int, slice time.Duration) (*ProjectHits, string, error) {
	p := t.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil { // su nombre de jig puede ser hoy otro proyecto
		return nil, "no está enlazado con jig", nil
	}
	pctx := rls.WithOrg(ctx, p.OrgID)
	st, err := StateOf(pctx, db, p.ID)
	if err != nil {
		return nil, "", err
	}
	if st.Tx == 0 {
		return nil, whyNoIndex, nil
	}
	snap, release, err := Read(rls.WithOrg(wall, p.OrgID), jd, p.ID, jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs), p.JigdProject, st.Tx)
	switch {
	case errors.Is(err, ErrListTooBig):
		return nil, "su lista de archivos no cabe en la memoria de este servidor", nil
	case errors.Is(err, ErrListBusy):
		return nil, "el servidor está ocupado con otra lista de archivos grande", nil
	case err != nil:
		return nil, "", err
	}
	defer release()
	files, _, err := Select(pctx, f, snap.Files)
	if err != nil {
		return nil, "", err
	}
	behind := false
	if f.Agent != "" {
		if files, behind, err = byAgent(rls.WithOrg(wall, p.OrgID), db, p.ID, f.Agent, files); err != nil {
			return nil, "", err
		}
	}
	r, err := Search(pctx, db, Request{Project: p.ID, Files: files, Matcher: m, Context: globalContext, MaxMatches: maxLines, Limit: slice})
	if err != nil {
		return nil, "", err
	}
	h := &ProjectHits{Target: t, Tx: st.Tx, Files: r.Files, Lines: r.Lines, Cut: r.Cut && !r.Slow, Partial: behind || r.Slow || r.Broken > 0 || r.Unindexed > 0}
	if len(h.Files) > globalFiles {
		h.MoreFiles = len(h.Files) - globalFiles
		h.Files = slices.Clone(h.Files[:globalFiles]) // copia: lo demás no se retiene
	}
	if len(h.Files) > 0 { // sin la ficha, el resultado sale igual
		if h.Last, err = lastChanges(pctx, db, p.ID, h.Files); err != nil {
			slog.Warn("búsqueda entre proyectos: no se pudo leer quién tocó los archivos", "proyecto", t.Name(), "error", err)
		}
	}
	return h, "", nil
}
