package usos

// «Quién se ve afectado fuera» (docs/diseno/SIMBOLOS.md): de un @N o de una propuesta, las definiciones públicas que quita,
// mueve o cambia y quién las usa en los demás proyectos que quien pregunta puede leer. Es la búsqueda de usos con varios
// símbolos a la vez: cada archivo de fuera se lee una sola vez. Cada definición se analiza como era ANTES del cambio, que es
// lo que hoy importan los demás.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
)

// ErrNoChange dice que no hay tal @N en el índice del proyecto.
var ErrNoChange = idioma.NuevoError(textos.CodigoBuscaNoChange)

const (
	maxImpactSymbols = 8       // definiciones que se buscan de un cambio
	MaxEditedFiles   = 30      // archivos de código de un cambio que se comparan
	MaxEditedBytes   = 6 << 20 // y lo que pesan antes y después, juntos
)

// ImpactQuery es qué cambio se mira. Project ya está autorizado por quien llama.
type ImpactQuery struct {
	Project store.Project
	Change  uint64 // un @N; 0 si vienen los archivos (una propuesta)
	// Files y Base: los archivos de una propuesta antes y después, y el @N del que salió. Omitted, los que no se pudieron leer.
	Files   []Edited
	Base    uint64
	Omitted int
	Range   codesearch.Range
}

// ImpactSymbol es una definición tocada y quién la usa fuera.
type ImpactSymbol struct {
	Touched
	Package  string
	Member   bool
	Projects []Project
}

// Impact es lo hallado. Las cifras de fuera son de proyectos que quien pregunta puede leer.
type Impact struct {
	Change uint64
	Base   uint64 // el @N de antes: las líneas de Symbols son de ahí
	Note   string
	noteEN string
	// Symbols son las definiciones buscadas, con o sin usos; Over, cuántas más tocadas no se buscaron, y Omitted, archivos del
	// cambio que no se compararon.
	Symbols    []ImpactSymbol
	Over       int
	Omitted    int
	Unsearched []Skipped
	Searched   int
	Next       string
	Stopped    string
	Index      []Pending
}

// NoteIn es Note en el idioma de ctx.
func (r Impact) NoteIn(ctx context.Context) string { return enIdioma(ctx, r.Note, r.noteEN) }

func (r *Impact) note(why razon) { r.Note, r.noteEN = why.es, why.en }

// changeFiles son los archivos de código que tocó @tx, antes y después. ctx ya lleva la organización de p.
func (s Search) changeFiles(ctx context.Context, p store.Project, tx uint64) (files []Edited, omitted int, err error) {
	st, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (tx == 0 || tx > uint64(st.TouchTip)) {
		return nil, 0, ErrNoChange
	}
	if err != nil {
		return nil, 0, err
	}
	var exts []string
	for _, f := range []string{famGo, famJS, famPython, famRust} {
		exts = append(exts, familyExts(f)...)
	}
	rows, err := s.DB.Query(ctx, `SELECT path, op, size FROM path_touch
		WHERE project_id = $1 AND tx = $2 AND lower(substring(path from '\.[^./]+$')) = ANY($3::text[]) ORDER BY path LIMIT 500`,
		p.ID, int64(tx), exts)
	if err != nil {
		return nil, 0, err
	}
	type touch struct {
		path, op string
		size     int64
	}
	var touches []touch
	defer rows.Close()
	for rows.Next() {
		var t touch
		if err := rows.Scan(&t.path, &t.op, &t.size); err != nil {
			return nil, 0, err
		}
		touches = append(touches, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	held := int64(0)
	for _, t := range touches {
		if len(files) >= MaxEditedFiles || t.size > symbols.MaxBytes || held >= MaxEditedBytes {
			omitted++
			continue
		}
		f := Edited{Path: t.path}
		lt, err := s.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: t.path, Tx: int64(tx) - 1})
		switch {
		case errors.Is(err, pgx.ErrNoRows) || err == nil && lt.Op == "delete":
		case err != nil:
			return nil, 0, err
		case lt.Size > symbols.MaxBytes:
			omitted++
			continue
		default:
			if f.Old, _, err = s.JD.ReadFile(ctx, p.JigdProject, uint64(lt.Tx), t.path, symbols.MaxBytes); err != nil {
				return nil, 0, err
			}
		}
		if t.op != "delete" {
			if f.New, _, err = s.JD.ReadFile(ctx, p.JigdProject, tx, t.path, symbols.MaxBytes); err != nil {
				return nil, 0, err
			}
		}
		held += int64(len(f.Old) + len(f.New))
		files = append(files, f)
	}
	return files, omitted, nil
}

// Impact busca quién usa fuera lo que toca un cambio. Quien llama ya entró con codesearch.Enter y apartó la memoria de una
// búsqueda. Errores propios: ErrNoChange, codesearch.ErrBusy y codesearch.ErrQuota.
func (s Search) Impact(ctx context.Context, actor authz.Actor, in ImpactQuery) (Impact, error) {
	res := Impact{Change: in.Change, Omitted: in.Omitted}
	done, err := codesearch.Turn(ctx)
	if err != nil {
		return res, err
	}
	defer done()
	wall, cancel := context.WithTimeout(ctx, codesearch.GlobalWall)
	defer cancel()
	s.memo, s.headers = map[string]manifestList{}, map[string]header{}

	p := in.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		res.note(dice(textos.CodigoBuscaProjectNotLinked))
		return res, nil
	}
	own := rls.WithOrg(wall, p.OrgID)
	files, base := in.Files, in.Base
	if in.Change > 0 {
		if files, res.Omitted, err = s.changeFiles(own, p, in.Change); err != nil {
			return res, err
		}
		base = in.Change - 1
	}
	if base == 0 {
		res.note(dice(textos.CodigoBuscaFirstChange))
		return res, nil
	}
	res.Base = base
	var origins []*Origin
	for _, t := range TouchedDefs(files) {
		if len(origins) >= maxImpactSymbols || wall.Err() != nil {
			res.Over++
			continue
		}
		o, r, err := s.origin(own, Query{Project: p, Name: t.Name, Path: t.Path, Line: t.Line, Tx: base})
		switch {
		case errors.Is(err, ErrNoDefinition):
			continue
		case err != nil && wall.Err() != nil:
			res.Over++
			continue
		case err != nil:
			return res, err
		case o == nil || r.Note != "": // no se puede usar desde fuera
			continue
		}
		origins = append(origins, o)
		res.Symbols = append(res.Symbols, ImpactSymbol{Touched: t, Package: r.Package, Member: r.Member})
	}
	if len(origins) == 0 {
		res.note(razon{textos.CodigoBuscaNothingExternal.T(ctxES, Analyzed), textos.CodigoBuscaNothingExternal.T(ctxEN, textos.CodigoBuscaAnalyzed.En(idioma.EN))})
		return res, nil
	}

	targets, more, err := codesearch.Targets(wall, s.Authz, s.Q, actor, in.Range, codesearch.GlobalProjects)
	if err != nil {
		return res, err
	}
	reads, last, examined, full := 0, "", 0, false
	stop := func(why string) {
		res.Stopped, res.Next, full = why, last, true
	}
	for _, t := range targets {
		if t.Project.ID == p.ID {
			last = t.Name()
			continue
		}
		if examined > 0 {
			if wall.Err() != nil {
				stop(StopTime)
				break
			}
			if reads >= maxReads {
				stop(StopFiles)
				break
			}
		}
		hit, err := s.impacted(wall, t, origins, &reads)
		switch {
		case ctx.Err() != nil:
			return res, ctx.Err()
		case err != nil && wall.Err() != nil:
			if examined > 0 {
				stop(StopTime)
			}
			hit.why = dice(textos.CodigoBuscaTookTooLong)
		case err != nil:
			slog.Warn("afectados fuera: no se pudo mirar", "proyecto", t.Name(), "error", err)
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
		if hit.pending > 0 {
			res.Index = append(res.Index, Pending{ID: t.Project.ID, Tx: hit.tx})
		}
		for i, pr := range hit.uses {
			if len(pr.Files) > 0 {
				res.Symbols[i].Projects = append(res.Symbols[i].Projects, pr)
			}
		}
		switch {
		case hit.partial:
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, dice(textos.CodigoBuscaNotAllFiles)))
		case hit.pending > 0:
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, dice(textos.CodigoBuscaMissingFiles)))
		}
	}
	if more && !full {
		res.Next = last
	}
	// Lo que alguien usa, delante.
	slices.SortStableFunc(res.Symbols, func(a, b ImpactSymbol) int { return len(b.Projects) - len(a.Projects) })
	return res, nil
}

// impactHit es lo de un proyecto: uses va en el orden de los orígenes.
type impactHit struct {
	uses    []Project
	tx      uint64
	pending int
	partial bool
	why     razon
}

// impacted mira un proyecto ya autorizado.
func (s Search) impacted(ctx context.Context, t codesearch.Target, origins []*Origin, reads *int) (impactHit, error) {
	var out impactHit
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
	out.uses = make([]Project, len(origins))
	for i := range out.uses {
		out.uses[i] = Project{Org: t.Org, Slug: p.Slug, Tx: out.tx}
	}
	for _, family := range allFamilies() {
		var mine []int
		var names, hints, keys []string
		keyed := true // todos los símbolos de la familia tienen clave de importación
		for i, o := range origins {
			if o.Family != family {
				continue
			}
			mine = append(mine, i)
			names = appendNew(names, o.Name)
			hints = appendNew(hints, o.hint())
			if key := o.importKey(); key == "" {
				keyed = false
			} else {
				keys = appendNew(keys, key)
				if o.isDefault { // se importa con cualquier nombre
					names = appendNew(names, key)
				}
			}
		}
		if len(mine) == 0 {
			continue
		}
		var pending int
		if err := s.DB.QueryRow(ctx, `SELECT count(*)::int FROM path_current c
			WHERE c.project_id = $1 AND c.live AND lower(substring(c.path from '\.[^./]+$')) = ANY($2::text[])
			  AND NOT EXISTS (SELECT 1 FROM symbol_file f WHERE f.project_id = c.project_id AND f.path = c.path AND f.tx = c.tx)`,
			p.ID, familyExts(family)).Scan(&pending); err != nil {
			return out, err
		}
		out.pending += pending
		candidates := func(keyed bool) ([]versionOf, error) {
			return s.versions(ctx, `SELECT f.path, f.tx FROM symbol_file f
				JOIN path_current c ON c.project_id = f.project_id AND c.path = f.path AND c.tx = f.tx AND c.live
				WHERE f.project_id = $1 AND f.words && $2::text[] AND f.lang = ANY($3::text[])
				  AND (NOT $6::bool OR NOT f.words @> ARRAY[$7::text] OR f.words && $8::text[])
				ORDER BY (f.words && $8::text[]) DESC, (f.words && $4::text[]) DESC, f.path LIMIT $5`,
				p.ID, names, familyLangs(family), hints, maxCandidates+1, keyed, symbols.ImportsKnown, keys)
		}
		// Por un alias de tsconfig se importa sin nombrar el paquete: en JS no se descarta por la clave hasta saber que no los hay.
		mayAlias := family == famJS
		cands, err := candidates(keyed && !mayAlias)
		if err != nil {
			return out, err
		}
		var byDefault []string // paquetes que exportan por omisión alguno de estos: por un alias se importan sin nombrar nada
		for _, i := range mine {
			if mayAlias && origins[i].isDefault && origins[i].importKey() != "" {
				byDefault = appendNew(byDefault, origins[i].Package)
			}
		}
		if len(cands) == 0 {
			if len(byDefault) == 0 {
				continue
			}
			manifests, _, err := s.manifests(ctx, p, family)
			if err != nil {
				return out, err
			}
			if !dependsJS(manifests, byDefault) {
				continue
			}
		}
		var aliases tsProject
		if mayAlias {
			var pkgs []string
			for _, i := range mine {
				pkgs = appendNew(pkgs, origins[i].Package)
			}
			var partial bool
			if aliases, partial, err = s.projectAliases(ctx, p, pkgs, reads); err != nil {
				return out, err
			}
			out.partial = out.partial || partial
			if aliases == nil && keyed {
				if cands, err = candidates(true); err != nil {
					return out, err
				}
				if len(cands) == 0 {
					continue
				}
			}
			if aliases != nil && len(byDefault) > 0 {
				more, err := s.aliasedFiles(ctx, p, aliases, byDefault)
				if err != nil {
					return out, err
				}
				cands = withFirst(more, cands)
			}
		}
		if len(cands) > maxCandidates {
			cands, out.partial = cands[:maxCandidates], true
		}
		manifests, partial, err := s.manifests(ctx, p, family)
		if err != nil {
			return out, err
		}
		out.partial = out.partial || partial
		analyzers := map[int]func(path, src string) (File, bool){}
		for _, i := range mine {
			a, err := s.analyzer(ctx, origins[i], p, manifests)
			if err != nil {
				return out, err
			}
			if a != nil {
				analyzers[i] = aliases.uses(a)
			}
		}
		if len(analyzers) == 0 {
			continue
		}
		for _, c := range cands {
			if ctx.Err() != nil || *reads >= maxReads {
				out.partial = true
				break
			}
			*reads++
			data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(c.tx), c.path, symbols.MaxBytes)
			if err != nil {
				out.partial = true
				continue
			}
			src := string(data)
			for _, i := range mine {
				a := analyzers[i]
				// Con varios símbolos, el archivo tiene que nombrar este.
				if a == nil || !origins[i].isDefault && !strings.Contains(src, origins[i].Name) {
					continue
				}
				if f, ok := a(c.path, src); ok {
					f.Path, f.Tx = c.path, uint64(c.tx)
					out.uses[i].Files = append(out.uses[i].Files, f)
				}
			}
		}
	}
	for i := range out.uses {
		trimFiles(&out.uses[i])
	}
	return out, nil
}
