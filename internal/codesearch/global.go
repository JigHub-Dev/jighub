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
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// GlobalProjects es cuántos proyectos se miran como mucho en una tanda; los demás, siguiendo desde Across.Next.
const GlobalProjects = 50

// GlobalWall es lo que dura como mucho una tanda, contando lo que tarda en leerse de jig la lista de archivos de cada proyecto.
var GlobalWall = 12 * time.Second

const (
	globalFiles    = 5  // archivos que se conservan por proyecto; el resto se pide con proyecto: y SkipFiles
	oneFiles       = 30 // los que se conservan cuando se busca en un solo proyecto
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

// SplitTrunk aparta tronco: (o trunk:) de la consulta de una búsqueda guardada; "" es principal. Entre comillas es texto que
// buscar.
func SplitTrunk(raw string) (string, string) {
	trunk := ""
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
			if key = strings.ToLower(key); key == "tronco" || key == "trunk" {
				if val = strings.ToLower(strings.Trim(val, `"`)); val != "" {
					trunk = val
					continue
				}
			}
		}
		if keep.Len() > 0 {
			keep.WriteString(gap)
		}
		keep.WriteString(tok)
	}
	if trunk == jigd.Principal {
		trunk = ""
	}
	return keep.String(), trunk
}

// TrunkRef pasa el tronco: de la consulta a la forma de ref de una búsqueda en un @N: «v1@tip», o «v1@35» si ref ya traía el
// número. Sin tronco: devuelve las dos como llegaron.
func TrunkRef(raw, ref string) (string, string, error) {
	rest, trunk := SplitTrunk(raw)
	if trunk == "" {
		return rest, ref, nil
	}
	if _, rng := SplitRange(rest); rng.Project == "" {
		return "", "", errTrunkProject
	}
	if ref == "" {
		return rest, trunk + "@tip", nil
	}
	if i := strings.LastIndex(ref, "@"); i > 0 {
		if ref[:i] != trunk {
			return "", "", NuevoQueryError(textos.CodigoBuscaRefTrunk.T, textos.CodigoBuscaKeepOne)
		}
		return rest, ref, nil
	}
	return rest, trunk + "@" + strings.TrimPrefix(ref, "@"), nil
}

var errTrunkProject = NuevoQueryError(textos.CodigoBuscaTrunkProject.T, textos.CodigoBuscaTrunkExample)

// Target es un proyecto que quien busca puede leer.
type Target struct {
	Project store.Project
	Org     string // slug de su organización
}

// Name es «organización/proyecto».
func (t Target) Name() string { return t.Org + "/" + t.Project.Slug }

// QueryError es una consulta que no se puede buscar, con su explicación. Reason y Hint van en español (los leen la API y MCP); la
// web pide Explica.
type QueryError struct {
	Reason, Hint     string
	reasonEN, hintEN string
}

func (e *QueryError) Error() string { return e.Reason }

// NuevoQueryError arma el error en los dos idiomas. reason es el T de un texto o un cierre que le pone sus datos.
func NuevoQueryError(reason func(context.Context) string, hint idioma.Texto) *QueryError {
	return &QueryError{Reason: reason(ctxES), reasonEN: reason(ctxEN), Hint: hint.En(idioma.ES), hintEN: hint.En(idioma.EN)}
}

// Explica es la explicación y la sugerencia en el idioma de ctx.
func (e *QueryError) Explica(ctx context.Context) (reason, hint string) {
	return enIdioma(ctx, e.Reason, e.reasonEN), enIdioma(ctx, e.Hint, e.hintEN)
}

var ctxES, ctxEN = idioma.Con(context.Background(), string(idioma.ES)), idioma.Con(context.Background(), string(idioma.EN))

// enIdioma elige entre las dos versiones de un texto que ya trae sus datos; sin la inglesa, la española.
func enIdioma(ctx context.Context, es, en string) string {
	if en == "" || idioma.Actual(ctx) == idioma.ES {
		return es
	}
	return en
}

// Mensaje es lo que la web enseña de un error de búsqueda, en el idioma de ctx.
func Mensaje(ctx context.Context, err error) string {
	var query *QueryError
	var bad *SyntaxError
	var lang *UnknownLangError
	var over overTime
	var two *twoError
	switch {
	case errors.As(err, &query):
		reason, _ := query.Explica(ctx)
		return reason
	case errors.As(err, &bad):
		reason, _ := bad.Explica(ctx)
		return reason
	case errors.As(err, &lang):
		return textos.CodigoBuscaUnknownLang.T(ctx, strings.Join(lang.Langs, ", "))
	case errors.As(err, &over):
		return textos.CodigoBuscaOverTime.T(ctx, tope.Wait(budgetTime), tope.Wait(over.retry))
	case errors.As(err, &two):
		return enIdioma(ctx, two.es, two.en)
	}
	return idioma.Mensaje(ctx, err)
}

// twoError es un error con datos en los dos idiomas; Error() da el español.
type twoError struct{ es, en string }

func (e *twoError) Error() string { return e.es }

// Targets devuelve los proyectos de una tanda, en orden de organización y nombre, y si quedan más. Todo sale de la lista de
// proyectos visibles: uno que no se puede leer responde igual que uno que no existe.
func Targets(ctx context.Context, az *authz.Authorizer, q store.Querier, actor authz.Actor, rng Range, limit int) (targets []Target, more bool, err error) {
	if rng.Project != "" {
		org, slug, found := strings.Cut(rng.Project, "/")
		if !found {
			org, slug = rng.Org, rng.Project
		}
		if org == "" {
			return nil, false, NuevoQueryError(textos.CodigoBuscaProjectForm.T, textos.CodigoBuscaProjectExample)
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
	NextSkip  int // buscando en un solo proyecto, con qué SkipFiles se piden los siguientes; 0 si no quedan
	unindexed bool
	Lines     int
	Cut       bool // llegó a su parte de las líneas: puede haber más
	Partial   bool // no se miró entero
	// Last son los últimos cambios de Files, por @N. Faltan los que el índice del tronco aún no tiene.
	Last map[uint64]FileChange
}

// Unsearched es un proyecto de la tanda que no se miró, o no entero sin hallar nada, y por qué.
type Unsearched struct {
	Target
	Why string // en español, como la lee la API; la web pide Porque
	en  string
	// NoIndex: aún no tiene índice de texto; quien llama puede pedirlo.
	NoIndex bool
}

// Porque es Why en el idioma de ctx.
func (u Unsearched) Porque(ctx context.Context) string { return enIdioma(ctx, u.Why, u.en) }

func unsearched(t Target, why idioma.Texto) Unsearched {
	return Unsearched{Target: t, Why: why.En(idioma.ES), en: why.En(idioma.EN)}
}

// Across es el resultado de una tanda. Todas sus cifras son de proyectos que quien busca puede leer.
type Across struct {
	Hits       []ProjectHits
	Unsearched []Unsearched
	Searched   int      // proyectos en los que se buscó
	Projects   int      // proyectos de esta tanda
	Lines      int      // líneas coincidentes
	Stale      []Target // con el índice a medias: quien llama puede pedir que se complete
	Next       string   // para seguir: el «organización/nombre» del último dado por mirado; "" si no quedan
	Stopped    string   // por qué no se llegó a todos los de la tanda (Stop…); "" si se llegó
	Elapsed    time.Duration
}

// AcrossQuery es lo que se pidió.
type AcrossQuery struct {
	Raw               string
	Regex, Case, Word bool
	After             string
	// SkipFiles salta los primeros archivos con coincidencias de un proyecto; solo vale con proyecto:.
	SkipFiles int
	// At, si no es 0, es el @N que se mira en vez del último con índice; solo vale con proyecto: (cada proyecto tiene sus @N).
	// Prepare pone al día su índice antes de buscar: un @N antiguo puede no tenerlo.
	At      uint64
	Prepare func(ctx context.Context, t Target, snap *Snapshot)
	// Trunk es el tronco al que pertenece At cuando no es principal. agente: y las fichas de los cambios no valen en él.
	Trunk string
}

// Everywhere busca en los proyectos que actor puede leer. Quien llama ya entró con Enter y apartó la memoria de una búsqueda.
// Los errores de la consulta son *QueryError, *SyntaxError o *UnknownLangError; los del servidor, ErrBusy, ErrQuota o el que sea.
func Everywhere(ctx context.Context, az *authz.Authorizer, q store.Querier, db DB, jd TreeReader, actor authz.Actor, in AcrossQuery) (Across, error) {
	// Quien llama resuelve antes el tronco: de la consulta (TrunkRef); aquí solo queda el de principal, que no filtra.
	plain, trunk := SplitTrunk(strings.TrimSpace(in.Raw))
	if trunk != "" {
		return Across{}, errTrunkProject
	}
	rest, rng := SplitRange(plain)
	if len(in.After) <= maxAfter {
		rng.After = in.After
	}
	pat, filt := ParseQuery(rest)
	if !in.Regex {
		pat = Unquote(pat)
	}
	switch {
	case len(in.Raw) > 2*MaxPattern:
		return Across{}, NuevoQueryError(textos.CodigoBuscaQueryLong.T, idioma.Texto{})
	case filt.TooBig:
		return Across{}, NuevoQueryError(textos.CodigoBuscaTooManyFilters.T, textos.CodigoBuscaFilterLimits)
	case strings.TrimSpace(pat) == "":
		return Across{}, NuevoQueryError(textos.CodigoBuscaNoText.T, textos.CodigoBuscaOnlyFilters)
	}
	m, err := CompileFor(ctx, Options{Pattern: pat, Regex: in.Regex, CaseSensitive: in.Case, Word: in.Word})
	if err != nil {
		return Across{}, err
	}
	targets, more, err := Targets(ctx, az, q, actor, rng, GlobalProjects)
	if err != nil {
		return Across{}, err
	}
	keep := filesPerProject{max: globalFiles}
	if rng.Project != "" {
		keep = filesPerProject{max: oneFiles, skip: min(max(in.SkipFiles, 0), DefaultMaxMatches), pages: true}
		keep.at, keep.prepare, keep.trunk = in.At, in.Prepare, in.Trunk
	}
	// Con un lenguaje que no existe hay que llegar a Select, que es quien lo dice; y un @N antiguo puede no estar indexado.
	_, unknown := resolveLangs(filt.Langs)
	_, unknownNot := resolveLangs(filt.NotLangs)
	keep.early = keep.at == 0 && len(unknown)+len(unknownNot) == 0
	return searchAcross(ctx, db, jd, targets, more, m, filt, keep)
}

// filesPerProject dice qué archivos con coincidencias se conservan de cada proyecto.
type filesPerProject struct {
	max, skip int
	early     bool // antes de pedir a jig la lista de archivos se pregunta al índice si puede haber algo
	pages     bool // se puede seguir pidiendo (un solo proyecto)
	at        uint64
	trunk     string // tronco de at; "" es principal
	prepare   func(ctx context.Context, t Target, snap *Snapshot)
}

// apply deja en h los archivos que tocan y cuenta los demás.
func (k filesPerProject) apply(h *ProjectHits) {
	from := min(k.skip, len(h.Files))
	to := min(from+k.max, len(h.Files))
	h.MoreFiles = len(h.Files) - to
	if k.pages && h.MoreFiles > 0 {
		h.NextSkip = to
	}
	if from > 0 || to < len(h.Files) {
		h.Files = slices.Clone(h.Files[from:to]) // copia: lo demás no se retiene
	}
}

// workSpent dice si la petición ya gastó el trabajo de una búsqueda.
func workSpent(ctx context.Context) bool {
	h, ok := ctx.Value(heldKey{}).(*held)
	return ok && h.work.Load() > maxSearchWork
}

// searchAcross busca en los proyectos de una tanda, repartiendo entre ellos las líneas y el plazo de una búsqueda: lo que un
// proyecto no gasta pasa a los siguientes.
func searchAcross(ctx context.Context, db DB, jd TreeReader, targets []Target, more bool, m *Matcher, f Filters, keep filesPerProject) (Across, error) {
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
		hits, why, err := searchOne(ctx, wall, db, jd, t, m, f, keep, share, slice)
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
			why = textos.CodigoBuscaSlowOwnPage
		case err != nil:
			slog.Warn("búsqueda entre proyectos: no se pudo buscar", "proyecto", t.Name(), "error", err)
			why = textos.CodigoBuscaUnreadable
		}
		last = t.Name()
		if why != (idioma.Texto{}) {
			skip := unsearched(t, why)
			skip.NoIndex = why == textos.CodigoBuscaNoIndex
			res.Unsearched = append(res.Unsearched, skip)
			continue
		}
		if hits.unindexed && keep.at == 0 { // Stale pide el índice de la punta; el de un @N lo pide Prepare
			res.Stale = append(res.Stale, t)
		}
		res.Searched++
		res.Lines += hits.Lines
		remaining -= hits.Lines
		switch {
		case len(hits.Files) > 0:
			res.Hits = append(res.Hits, *hits)
		case hits.Partial:
			why := textos.CodigoBuscaNotWhole
			if keep.at != 0 && hits.unindexed {
				why = textos.CodigoBuscaNotIndexedYet
			}
			res.Unsearched = append(res.Unsearched, unsearched(t, why))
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
func searchOne(ctx, wall context.Context, db DB, jd TreeReader, t Target, m *Matcher, f Filters, keep filesPerProject, maxLines int, slice time.Duration) (*ProjectHits, idioma.Texto, error) {
	p := t.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil { // su nombre de jig puede ser hoy otro proyecto
		return nil, textos.CodigoBuscaNotLinked, nil
	}
	pctx := rls.WithOrg(ctx, p.OrgID)
	st, err := StateOf(pctx, db, p.ID)
	if err != nil {
		return nil, idioma.Texto{}, err
	}
	tx := st.Tx
	if keep.at != 0 {
		tx = keep.at
	}
	if tx == 0 {
		return nil, textos.CodigoBuscaNoIndex, nil
	}
	if keep.early {
		none, err := noneCanMatch(rls.WithOrg(wall, p.OrgID), db, p.ID, m.Need)
		if err != nil {
			return nil, idioma.Texto{}, err
		}
		if none { // mirado: no hace falta ni leer su lista de archivos
			return &ProjectHits{Target: t, Tx: tx}, idioma.Texto{}, nil
		}
	}
	// El árbol y los archivos de otro tronco se leen de él; el índice de texto va por contenido y se comparte.
	reading, key := rls.WithOrg(jigd.WithTrunk(wall, keep.trunk), p.OrgID), jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs)
	if keep.trunk != "" {
		key += "|" + keep.trunk
	}
	snap, release, err := Read(reading, jd, p.ID, key, p.JigdProject, tx)
	switch {
	case errors.Is(err, ErrListTooBig):
		return nil, textos.CodigoBuscaListNoFit, nil
	case errors.Is(err, ErrListBusy):
		return nil, textos.CodigoBuscaServerBusy, nil
	case err != nil:
		return nil, idioma.Texto{}, err
	}
	defer release()
	if keep.at != 0 && keep.prepare != nil {
		keep.prepare(reading, t, snap)
	}
	files, _, err := Select(pctx, f, snap.Files)
	if err != nil {
		return nil, idioma.Texto{}, err
	}
	behind := false
	switch {
	case f.ByAuthor() && keep.trunk != "": // autoria_tronco.go
		var unknown int
		if files, unknown, err = ByAuthorInTrunk(reading, jd, p.JigdProject, tx, f, files); err != nil {
			return nil, idioma.Texto{}, err
		}
		behind = unknown > 0
	case f.ByAuthor():
		if files, behind, err = byAuthor(rls.WithOrg(wall, p.OrgID), db, p.ID, f, files); err != nil {
			return nil, idioma.Texto{}, err
		}
	}
	r, err := Search(pctx, db, Request{Project: p.ID, Files: files, Matcher: m, Context: globalContext, MaxMatches: maxLines, Limit: slice,
		Has: f.Has, HasNot: f.HasNot, Second: SecondFor(jd, p.JigdProject, tx, keep.trunk, f, len(snap.Files))})
	if err != nil {
		return nil, idioma.Texto{}, err
	}
	h := &ProjectHits{Target: t, Tx: tx, Files: r.Files, Lines: r.Lines, Cut: r.Cut && !r.Slow, Partial: behind || r.Slow || r.Broken > 0 || r.Unindexed > 0, unindexed: r.Unindexed > 0}
	keep.apply(h)
	if len(h.Files) > 0 && keep.trunk == "" { // sin la ficha, el resultado sale igual
		if h.Last, err = lastChanges(pctx, db, p.ID, h.Files); err != nil {
			slog.Warn("búsqueda entre proyectos: no se pudo leer quién tocó los archivos", "proyecto", t.Name(), "error", err)
		}
	}
	return h, idioma.Texto{}, nil
}
