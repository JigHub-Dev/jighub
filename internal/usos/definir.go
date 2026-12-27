package usos

// «Ir a la definición» en otro proyecto (docs/diseno/SIMBOLOS.md): de un nombre escrito en un archivo, en qué otro proyecto
// está definido lo que ese archivo importa. Es la búsqueda de usos al revés y con las mismas reglas: de cada definición con ese
// nombre se calcula cómo se importa y se comprueba que el archivo que pregunta la importe así. Qué proyectos se miran sale de
// la lista de proyectos visibles ANTES de mirar. No hay grafo de dependencias guardado ni se ejecuta nada.

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
)

// ErrNoFile dice que el archivo desde el que se pregunta no está en ese @N.
var ErrNoFile = idioma.NuevoError(textos.CodigoBuscaNoFile)

const (
	maxDefsPerProject = 8  // definiciones con el nombre que se comprueban de cada proyecto
	maxDefinitions    = 30 // y que se devuelven
	whyDefinitions    = 6  // de cuántas se busca el último cambio
)

// DefQuery es por qué nombre se pregunta y desde dónde. Project ya está autorizado por quien llama.
type DefQuery struct {
	Project store.Project
	Path    string // el archivo en el que está escrito el nombre
	Name    string
	Line    int    // la línea, si se sabe: descarta las definiciones que no tienen que ver con ella
	Tx      uint64 // el @N del archivo; 0 es la punta indexada
	Range   codesearch.Range
}

// Definition es una definición en otro proyecto que el archivo alcanza.
type Definition struct {
	Org     string
	Slug    string
	OrgID   uuid.UUID
	ID      uuid.UUID   // del proyecto que la tiene
	Tx      uint64      // el @N de ese proyecto que se miró
	Def     symbols.Def // ruta, línea, tipo y firma
	Package string      // lo que hay que importar

	Certainty string
	Why       []string // por qué es «posible» y no «seguro»; en español, la web pide Reasons
	whyEN     []string
	Imports   []Line // las importaciones del archivo que pregunta
	Declared  string // el manifiesto suyo que declara la dependencia
	Change    *symbols.Change

	project store.Project
}

// Reasons es Why en el idioma de ctx.
func (d Definition) Reasons(ctx context.Context) []string { return enIdiomas(ctx, d.Why, d.whyEN) }

// Definitions es lo hallado. Todas sus cifras son de proyectos que quien pregunta puede leer.
type Definitions struct {
	Name string
	Path string
	Line int
	Tx   uint64
	// Note, si no está vacía, es por qué no se buscó.
	Note       string
	noteEN     string
	Found      []Definition
	Unsearched []Skipped
	Searched   int
	Next       string
	Stopped    string
	Index      []Pending
}

// NoteIn es Note en el idioma de ctx.
func (d Definitions) NoteIn(ctx context.Context) string { return enIdioma(ctx, d.Note, d.noteEN) }

func (d *Definitions) note(why razon) { d.Note, d.noteEN = why.es, why.en }

// defLookup es lo que se sabe de quien pregunta antes de mirar fuera.
type defLookup struct {
	family    string
	names     []string
	bindLines []int
	path      string
	line      int
	raw       string
	project   store.Project
	manifests []manifest
	defaults  []string // JS: paquetes de los que el nombre pedido se importa por omisión (omision.go)
}

// Definitions busca la definición de un nombre en los proyectos que actor puede leer. Quien llama ya entró con codesearch.Enter
// y apartó la memoria de una búsqueda. Errores propios: ErrNoFile, codesearch.ErrBusy y codesearch.ErrQuota.
func (s Search) Definitions(ctx context.Context, actor authz.Actor, in DefQuery) (Definitions, error) {
	res := Definitions{Name: in.Name, Path: in.Path, Line: in.Line, Tx: in.Tx}
	done, err := codesearch.Turn(ctx)
	if err != nil {
		return res, err
	}
	defer done()
	wall, cancel := context.WithTimeout(ctx, codesearch.GlobalWall)
	defer cancel()
	s.memo, s.headers = map[string]manifestList{}, map[string]header{}

	p := in.Project
	q := defLookup{family: familyOf(in.Path), path: in.Path, line: in.Line, project: p}
	switch {
	case q.family == "":
		res.note(razon{textos.CodigoBuscaOnlyAnalyzed.T(ctxES, Analyzed), textos.CodigoBuscaOnlyAnalyzed.T(ctxEN, textos.CodigoBuscaAnalyzed.En(idioma.EN))})
		return res, nil
	case p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil:
		res.note(dice(textos.CodigoBuscaProjectNotLinked))
		return res, nil
	}
	own := rls.WithOrg(wall, p.OrgID)
	st, err := s.Q.GetIndexState(own, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && st.TouchTip == 0 {
		res.note(dice(textos.CodigoBuscaProjectNotIndexed))
		return res, nil
	}
	if err != nil {
		return res, err
	}
	switch tip := uint64(st.TouchTip); {
	case res.Tx == 0:
		res.Tx = tip
	case res.Tx > tip:
		res.note(dice(textos.CodigoBuscaIndexBehind))
		return res, nil
	}
	lt, err := s.Q.LatestTouch(own, store.LatestTouchParams{ProjectID: p.ID, Path: in.Path, Tx: int64(res.Tx)})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && lt.Op == "delete" {
		return res, ErrNoFile
	}
	if err != nil {
		return res, err
	}
	if lt.Size > symbols.MaxBytes {
		res.note(dice(textos.CodigoBuscaFileTooBig))
		return res, nil
	}
	data, _, err := s.JD.ReadFile(own, p.JigdProject, uint64(lt.Tx), in.Path, symbols.MaxBytes)
	if err != nil {
		return res, err
	}
	q.raw = string(data)
	if q.family == famJS {
		q.raw = unalias(in.Path, q.raw, s.tsAliases(own, p, in.Path))
	}
	if !mayImport(q.family, q.raw) {
		res.note(dice(textos.CodigoBuscaImportsNothing))
		return res, nil
	}
	q.names, q.bindLines = brought(q.family, q.raw, in.Name)
	if q.family == famJS {
		q.defaults = defaultImports(in.Path, q.raw, in.Name)
	}
	if q.manifests, _, err = s.manifests(own, p, q.family); err != nil {
		return res, err
	}

	targets, more, err := codesearch.Targets(wall, s.Authz, s.Q, actor, in.Range, codesearch.GlobalProjects)
	if err != nil {
		return res, err
	}
	reads, last, examined := 0, "", 0
	stop := func(why string) {
		res.Stopped, res.Next = why, last
	}
	full := false
	for _, t := range targets {
		if t.Project.ID == p.ID {
			last = t.Name()
			continue
		}
		if examined > 0 { // del primero siempre se dice algo: si no, seguir desde aquí no avanzaría
			if wall.Err() != nil {
				stop(StopTime)
				full = true
				break
			}
			if reads >= maxReads || len(res.Found) >= maxDefinitions {
				stop(StopFiles)
				full = true
				break
			}
		}
		hit, err := s.defines(wall, t, q, &reads)
		switch {
		case ctx.Err() != nil:
			return res, ctx.Err()
		case err != nil && wall.Err() != nil:
			if examined > 0 {
				stop(StopTime)
				full = true
			}
			hit.why = dice(textos.CodigoBuscaTookTooLong)
		case err != nil:
			slog.Warn("definición en otro proyecto: no se pudo mirar", "proyecto", t.Name(), "error", err)
			hit.why = dice(textos.CodigoBuscaUnreadable)
		}
		if full {
			break
		}
		last, examined = t.Name(), examined+1
		if hit.why.es != "" {
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, hit.why))
			continue
		}
		res.Searched++
		res.Found = append(res.Found, hit.found...)
		if len(hit.found) > 0 {
			continue
		}
		switch {
		case hit.partial:
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, dice(textos.CodigoBuscaNotAllDefs)))
		case hit.pending > 0:
			res.Index = append(res.Index, Pending{ID: t.Project.ID, Tx: hit.tx})
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, dice(textos.CodigoBuscaMissingFiles)))
		}
	}
	if more && !full {
		res.Next = last
	}
	res.Found = ranked(res.Found)
	if jd, ok := s.JD.(*jigd.Client); ok {
		svc := &symbols.Service{Q: s.Q, JD: jd}
		for i := range res.Found[:min(len(res.Found), whyDefinitions)] {
			f := &res.Found[i]
			f.Change = svc.Why(rls.WithOrg(wall, f.project.OrgID), f.project, []symbols.Def{f.Def})[0]
		}
	}
	return res, nil
}

// ranked quita el ruido de los métodos cuando hay algo seguro, baja a «posible» lo que publican dos proyectos a la vez (no se
// puede saber cuál se compila) y pone lo seguro delante.
func ranked(list []Definition) []Definition {
	sureProject := map[uuid.UUID]bool{}
	publishers := map[string]map[uuid.UUID]bool{}
	for _, d := range list {
		if d.Certainty != Sure {
			continue
		}
		sureProject[d.project.ID] = true
		if publishers[d.Package] == nil {
			publishers[d.Package] = map[uuid.UUID]bool{}
		}
		publishers[d.Package][d.project.ID] = true
	}
	list = slices.DeleteFunc(list, func(d Definition) bool {
		return d.Certainty != Sure && d.Def.Scope != "" && sureProject[d.project.ID]
	})
	for i := range list {
		if n := len(publishers[list[i].Package]); list[i].Certainty == Sure && n > 1 {
			list[i].Certainty = Maybe
			list[i].Why = []string{textos.CodigoBuscaPublishers.T(ctxES, n, list[i].Package)}
			list[i].whyEN = []string{textos.CodigoBuscaPublishers.T(ctxEN, n, list[i].Package)}
		}
	}
	slices.SortStableFunc(list, func(a, b Definition) int {
		switch {
		case a.Certainty == b.Certainty:
			return 0
		case a.Certainty == Sure:
			return -1
		}
		return 1
	})
	if len(list) > maxDefinitions {
		list = list[:maxDefinitions]
	}
	return list
}

// defHit es lo de un proyecto.
type defHit struct {
	found   []Definition
	tx      uint64
	pending int
	partial bool
	why     razon // por qué no se miró
}

// defines mira un proyecto ya autorizado: sus definiciones con esos nombres y, de cada una, si el archivo que pregunta la importa.
func (s Search) defines(ctx context.Context, t codesearch.Target, q defLookup, reads *int) (defHit, error) {
	var out defHit
	p := t.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		out.why = dice(textos.CodigoBuscaNotLinked)
		return out, nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	st, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && st.TouchTip == 0 {
		out.why = dice(textos.CodigoBuscaNotIndexed)
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.tx = uint64(st.TouchTip)
	names := q.names
	if len(q.defaults) > 0 {
		names = append(slices.Clone(names), s.defaultExports(ctx, p, q.defaults, reads)...)
	}
	defs, err := s.named(ctx, p, q.family, names)
	if err != nil {
		return out, err
	}
	if len(defs) == 0 {
		err := s.DB.QueryRow(ctx, `SELECT count(*)::int FROM path_current c
			WHERE c.project_id = $1 AND c.live AND lower(substring(c.path from '\.[^./]+$')) = ANY($2::text[])
			  AND NOT EXISTS (SELECT 1 FROM symbol_file f WHERE f.project_id = c.project_id AND f.path = c.path AND f.tx = c.tx)`,
			p.ID, familyExts(q.family)).Scan(&out.pending)
		return out, err
	}
	if len(defs) > maxDefsPerProject {
		defs, out.partial = defs[:maxDefsPerProject], true
	}
	for _, d := range defs {
		if ctx.Err() != nil || *reads >= maxReads {
			out.partial = true
			break
		}
		*reads++
		o, res, err := s.origin(ctx, Query{Project: p, Name: d.Name, Path: d.Path, Line: d.Line})
		switch {
		case errors.Is(err, ErrNoDefinition):
			continue
		case err != nil:
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			out.partial = true
			continue
		case o == nil || res.Note != "": // no se puede usar desde fuera
			continue
		}
		analyze, err := s.analyzer(rls.WithOrg(ctx, q.project.OrgID), o, q.project, q.manifests)
		if err != nil {
			return out, err
		}
		if analyze == nil { // lo que el archivo importa es lo de su propio proyecto
			continue
		}
		f, ok := analyze(q.path, q.raw)
		if !ok || q.line > 0 && !slices.Contains(f.at, q.line) && !slices.Contains(q.bindLines, q.line) {
			continue
		}
		out.found = append(out.found, Definition{Org: t.Org, Slug: p.Slug, OrgID: p.OrgID, ID: p.ID, Tx: out.tx, Def: d, Package: o.Package,
			Certainty: f.Certainty, Why: f.Why, whyEN: f.whyEN, Imports: f.Imports, Declared: f.Declared, project: p})
	}
	return out, nil
}

// named son las definiciones vigentes de un proyecto con alguno de esos nombres; las de fuera de clases, delante.
func (s Search) named(ctx context.Context, p store.Project, family string, names []string) ([]symbols.Def, error) {
	rows, err := s.DB.Query(ctx, `SELECT d.name, d.kind, d.lang, d.path, d.tx, d.line, d.col, d.scope, d.sig FROM symbol_def d
		JOIN path_current c ON c.project_id = d.project_id AND c.path = d.path AND c.tx = d.tx AND c.live
		WHERE d.project_id = $1 AND d.name_lower = ANY(ARRAY(SELECT lower(n) FROM unnest($2::text[]) n)) AND d.name = ANY($2::text[]) AND d.lang = ANY($3::text[])
		ORDER BY (d.scope <> ''), length(d.path), d.path, d.line LIMIT $4`,
		p.ID, names, familyLangs(family), maxDefsPerProject+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []symbols.Def
	for rows.Next() {
		var d symbols.Def
		var tx int64
		if err := rows.Scan(&d.Name, &d.Kind, &d.Lang, &d.Path, &tx, &d.Line, &d.Col, &d.Scope, &d.Sig); err != nil {
			return nil, err
		}
		d.Tx = uint64(tx)
		out = append(out, d)
	}
	return out, rows.Err()
}
