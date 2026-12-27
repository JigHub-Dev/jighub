package usos

// La búsqueda en los demás proyectos. Qué proyectos se miran sale de la consulta de proyectos visibles (codesearch.Targets)
// ANTES de mirar: de los demás no se lee ni una fila, así que ni los resultados, ni las cifras, ni el «quedan más» dicen nada
// de ellos. De cada proyecto se usan el índice de palabras de símbolos (aquí no se indexa nada) y, leídos de jig de uno en uno,
// sus manifiestos y los archivos que contienen el nombre. Gasta un hueco, la memoria y la cuota de una búsqueda de texto.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/ajeno"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/deps/lockfile"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
)

const (
	maxCandidates = 40  // archivos con el nombre que se leen de cada proyecto
	maxReads      = 240 // y en toda la petición
	maxManifests  = 30  // manifiestos que se leen de cada proyecto
	manifestBytes = 256 << 10
	maxFiles      = 10 // archivos con usos que se enseñan de cada proyecto
)

// Por qué no se llegó a todos los proyectos de la tanda.
const (
	StopTime  = "tiempo"
	StopFiles = "archivos"
)

// Reader lee una versión de un archivo de jig (lo cumple *jigd.Client).
type Reader interface {
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Search es lo que hace falta para buscar.
type Search struct {
	Authz *authz.Authorizer
	Q     store.Querier
	DB    codesearch.DB
	JD    Reader

	memo    map[string]manifestList // manifiestos ya leídos en esta petición (nil: sin recordar)
	headers map[string]header       // C y C++: cabeceras ya seguidas en esta petición (nil: no se siguen)
}

type manifestList struct {
	list    []manifest
	partial bool
}

// Query es por qué símbolo se pregunta. Project ya está autorizado por quien llama.
type Query struct {
	Project store.Project
	Name    string
	Path    string // dónde se define; obligatorio si el nombre se define en varios archivos
	Line    int    // con varias en el mismo archivo, cuál
	Tx      uint64 // mirar la definición como era en ese @N; 0 es la punta
	Range   codesearch.Range
}

// ErrNoDefinition dice que no hay tal definición en la punta del proyecto.
var ErrNoDefinition = idioma.NuevoError(textos.CodigoBuscaNoDefinition)

// AmbiguousError es un nombre definido en varios archivos sin decir cuál.
type AmbiguousError struct{ Defs []symbols.Def }

func (e *AmbiguousError) Error() string { return textos.CodigoBuscaAmbiguous.En(idioma.ES) }

// Texto es el mensaje en los dos idiomas (idioma.Mensaje).
func (e *AmbiguousError) Texto() idioma.Texto { return textos.CodigoBuscaAmbiguous }

// Project son los usos hallados en otro proyecto.
type Project struct {
	Org     string
	Slug    string
	Tx      uint64 // el @N que se miró
	Files   []File
	More    int  // archivos con usos que no van en Files
	Partial bool // no se miraron todos sus archivos candidatos
	Pending int  // archivos de ese lenguaje aún sin indexar
}

// Skipped es un proyecto de la tanda que no se miró, y por qué.
type Skipped struct {
	Org, Slug, Why string // Why, en español; la web pide WhyIn
	en             string
}

// WhyIn es Why en el idioma de ctx.
func (s Skipped) WhyIn(ctx context.Context) string { return enIdioma(ctx, s.Why, s.en) }

func skipped(org, slug string, why razon) Skipped {
	return Skipped{Org: org, Slug: slug, Why: why.es, en: why.en}
}

// Pending es un proyecto al que le falta índice: quien llama lo deja a la cola.
type Pending struct {
	ID uuid.UUID
	Tx uint64
}

// Result es lo hallado. Todas sus cifras son de proyectos que quien pregunta puede leer.
type Result struct {
	Name    string
	Path    string
	Line    int
	Kind    string
	Lang    string
	Tx      uint64 // la punta del proyecto del símbolo
	Package string
	Modules []string // desde dónde consta que se publica
	Member  bool
	// Note, si no está vacía, es por qué no se puede usar desde fuera o no se analiza: entonces no se buscó.
	Note       string // en español; la web pide NoteIn
	noteEN     string
	Projects   []Project
	Unsearched []Skipped
	Searched   int
	Next       string // para seguir: el «organización/nombre» del último dado por mirado
	Stopped    string
	Index      []Pending
}

// NoteIn es Note en el idioma de ctx.
func (r Result) NoteIn(ctx context.Context) string { return enIdioma(ctx, r.Note, r.noteEN) }

func (r *Result) note(why razon) { r.Note, r.noteEN = why.es, why.en }

// origin es lo sabido del símbolo y los manifiestos con los que se analiza.
func (s Search) origin(ctx context.Context, in Query) (*Origin, Result, error) {
	p := in.Project
	res := Result{Name: in.Name, Path: in.Path, Line: in.Line}
	ctx = rls.WithOrg(ctx, p.OrgID)
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		res.note(dice(textos.CodigoBuscaProjectNotLinked))
		return nil, res, nil
	}
	st, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && st.TouchTip == 0 {
		res.note(dice(textos.CodigoBuscaProjectNotIndexed))
		return nil, res, nil
	}
	if err != nil {
		return nil, res, err
	}
	res.Tx = uint64(st.TouchTip)
	if in.Tx > 0 && in.Tx < res.Tx {
		res.Tx = in.Tx
	}
	svc := &symbols.Service{Q: s.Q}
	if in.Path == "" {
		defs, err := svc.Defs(ctx, p, res.Tx, in.Name, 100)
		if err != nil {
			return nil, res, err
		}
		if len(defs) == 0 {
			return nil, res, ErrNoDefinition
		}
		if slices.ContainsFunc(defs, func(d symbols.Def) bool { return d.Path != defs[0].Path }) {
			top := slices.DeleteFunc(slices.Clone(defs), func(d symbols.Def) bool { return d.Scope != "" })
			if len(top) != 1 {
				return nil, res, &AmbiguousError{Defs: defs}
			}
			defs = top
		}
		in.Path, res.Path = defs[0].Path, defs[0].Path
	}
	lt, err := s.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: in.Path, Tx: int64(res.Tx)})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && lt.Op == "delete" {
		return nil, res, ErrNoDefinition
	}
	if err != nil {
		return nil, res, err
	}
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(lt.Tx), in.Path, symbols.MaxBytes)
	if err != nil {
		return nil, res, err
	}
	if err := svc.IndexContent(ctx, p, in.Path, uint64(lt.Tx), data); err != nil {
		return nil, res, err
	}
	fs, err := svc.InFile(ctx, p, in.Path, uint64(lt.Tx))
	if err != nil {
		return nil, res, err
	}
	var def *symbols.Symbol
	for i := range fs.Symbols {
		sy := &fs.Symbols[i]
		if sy.Name != in.Name {
			continue
		}
		if in.Line > 0 && sy.Line == in.Line {
			def = sy
			break
		}
		if def == nil || def.Scope != "" && sy.Scope == "" {
			def = sy
		}
	}
	if def == nil {
		return nil, res, ErrNoDefinition
	}
	res.Line, res.Kind, res.Lang = def.Line, def.Kind, fs.Lang
	o := &Origin{Name: in.Name, Kind: def.Kind, Path: in.Path, Line: def.Line, Family: familyOf(in.Path), Member: def.Scope != "", scope: def.Scope, sig: def.Sig, home: p}
	res.Member = o.Member
	if o.Family == "" {
		res.note(razon{textos.CodigoBuscaOnlyAnalyzedFind.T(ctxES, Analyzed), textos.CodigoBuscaOnlyAnalyzedFind.T(ctxEN, textos.CodigoBuscaAnalyzed.En(idioma.EN))})
		return nil, res, nil
	}
	read := func(path string) string { return s.read(ctx, p, res.Tx, path) }
	manifests, _, err := s.manifests(ctx, p, o.Family)
	if err != nil {
		return nil, res, err
	}
	src := string(data)
	switch o.Family {
	case famGo:
		res.Note = goOrigin(o, goMods(manifests), src)
	case famJS:
		res.Note = jsOrigin(o, jsPkgs(manifests), src, read)
	case famPython:
		isPackage := func(dir string) bool { return s.exists(ctx, p, res.Tx, dir+"/__init__.py") }
		res.Note = pyOrigin(o, manifests, isPackage, read)
	case famRust:
		res.Note = rustOrigin(o, cargos(manifests), src, read)
	default:
		res.Note = families[o.Family].origin(o, manifests, src)
	}
	res.noteEN = o.noteEN
	if p.OriginProjectID != nil {
		o.Doubt = append(o.Doubt, dice(textos.CodigoBuscaDoubtDerived))
	}
	res.Package, res.Modules, res.Member = o.Package, o.Exact, o.Member
	return o, res, nil
}

func (s Search) exists(ctx context.Context, p store.Project, tx uint64, path string) bool {
	lt, err := s.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: path, Tx: int64(tx)})
	return err == nil && lt.Op != "delete"
}

// read es el contenido de un archivo pequeño del proyecto ("" si no está o no se puede leer).
func (s Search) read(ctx context.Context, p store.Project, tx uint64, path string) string {
	lt, err := s.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: path, Tx: int64(tx)})
	if err != nil || lt.Op == "delete" || lt.Size > manifestBytes {
		return ""
	}
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(lt.Tx), path, manifestBytes)
	if err != nil {
		return ""
	}
	return string(data)
}

var manifestNames = map[string][]string{
	famGo:     {"go.mod"},
	famJS:     {"package.json"},
	famPython: {"pyproject.toml", "setup.py", "setup.cfg"},
	famRust:   {"cargo.toml"},
}

type versionOf struct {
	path string
	tx   int64
}

func (s Search) versions(ctx context.Context, sql string, args ...any) ([]versionOf, error) {
	rows, err := s.DB.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []versionOf
	for rows.Next() {
		var v versionOf
		if err := rows.Scan(&v.path, &v.tx); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// manifests lee los manifiestos vigentes de una familia, los de más arriba primero. partial: había más o alguno no se leyó.
func (s Search) manifests(ctx context.Context, p store.Project, family string) (out []manifest, partial bool, err error) {
	defer ajeno.Red("usos.manifiestos", func(e error) { out, partial, err = nil, true, e })
	return s.manifestsHere(ctx, p, family)
}

func (s Search) manifestsHere(ctx context.Context, p store.Project, family string) (out []manifest, partial bool, err error) {
	key := p.ID.String() + " " + family
	if m, ok := s.memo[key]; ok {
		return m.list, m.partial, nil
	}
	names, like := manifestNames[family], []string{}
	if family == famPython {
		like = []string{"requirements%.txt"}
	}
	if x := families[family]; x != nil {
		names, like = x.manifests, append(like, x.like...)
	}
	list, err := s.versions(ctx, `SELECT path, tx FROM path_current
		WHERE project_id = $1 AND live AND (name_lower = ANY($2::text[]) OR (`+lockfile.PorPatron+` AND name_lower LIKE ANY($3::text[])))
		ORDER BY length(path), path LIMIT $4`, p.ID, names, like, maxManifests+1)
	if err != nil {
		return nil, false, err
	}
	if len(list) > maxManifests {
		list, partial = list[:maxManifests], true
	}
	for _, v := range list {
		data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(v.tx), v.path, manifestBytes)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			partial = true
			continue
		}
		out = append(out, manifest{Path: v.path, Src: string(data)})
	}
	if s.memo != nil {
		s.memo[key] = manifestList{out, partial}
	}
	return out, partial, nil
}

func goMods(m []manifest) []goMod {
	out := make([]goMod, len(m))
	for i, x := range m {
		out[i] = parseGoMod(x.Path, x.Src)
	}
	return out
}

func jsPkgs(m []manifest) []jsPkg {
	out := make([]jsPkg, len(m))
	for i, x := range m {
		out[i] = parsePackageJSON(x.Path, x.Src)
	}
	return out
}

func cargos(m []manifest) []cargo {
	out := make([]cargo, len(m))
	for i, x := range m {
		out[i] = parseCargo(x.Path, x.Src)
	}
	return out
}

// Find busca quién usa el símbolo en los proyectos que actor puede leer. Quien llama ya entró con codesearch.Enter y apartó la
// memoria de una búsqueda. Errores propios: ErrNoDefinition, *AmbiguousError, codesearch.ErrBusy y codesearch.ErrQuota.
func (s Search) Find(ctx context.Context, actor authz.Actor, in Query) (Result, error) {
	done, err := codesearch.Turn(ctx)
	if err != nil {
		return Result{}, err
	}
	defer done()
	wall, cancel := context.WithTimeout(ctx, codesearch.GlobalWall)
	defer cancel()
	s.memo, s.headers = map[string]manifestList{}, map[string]header{}
	o, res, err := s.origin(wall, in)
	if err != nil || o == nil || res.Note != "" {
		return res, err
	}
	targets, more, err := codesearch.Targets(wall, s.Authz, s.Q, actor, in.Range, codesearch.GlobalProjects)
	if err != nil {
		return res, err
	}
	reads, last, examined := 0, "", 0
	stop := func(why string) (Result, error) {
		res.Stopped, res.Next = why, last
		return res, nil
	}
	for _, t := range targets {
		if t.Project.ID == in.Project.ID {
			last = t.Name()
			continue
		}
		if examined > 0 { // del primero siempre se dice algo: si no, seguir desde aquí no avanzaría
			switch {
			case wall.Err() != nil:
				return stop(StopTime)
			case reads >= maxReads:
				return stop(StopFiles)
			}
		}
		hit, why, err := s.project(wall, o, t, &reads)
		switch {
		case ctx.Err() != nil:
			return res, ctx.Err()
		case err != nil && wall.Err() != nil:
			if examined > 0 {
				return stop(StopTime)
			}
			why = dice(textos.CodigoBuscaTookTooLong)
		case err != nil:
			slog.Warn("usos entre proyectos: no se pudo mirar", "proyecto", t.Name(), "error", err)
			why = dice(textos.CodigoBuscaUnreadable)
		}
		last, examined = t.Name(), examined+1
		if why.es != "" {
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, why))
			continue
		}
		res.Searched++
		if hit.Pending > 0 {
			res.Index = append(res.Index, Pending{ID: t.Project.ID, Tx: hit.Tx})
		}
		switch {
		case len(hit.Files) > 0:
			res.Projects = append(res.Projects, hit)
		case hit.Partial:
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, dice(textos.CodigoBuscaNotAllFiles)))
		case hit.Pending > 0:
			res.Unsearched = append(res.Unsearched, skipped(t.Org, t.Project.Slug, dice(textos.CodigoBuscaMissingFiles)))
		}
	}
	if more {
		res.Next = last
	}
	return res, nil
}

// project mira un proyecto ya autorizado. why dice por qué no se miró.
func (s Search) project(ctx context.Context, o *Origin, t codesearch.Target, reads *int) (Project, razon, error) {
	p := t.Project
	out := Project{Org: t.Org, Slug: p.Slug}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return out, dice(textos.CodigoBuscaNotLinked), nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	st, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && st.TouchTip == 0 {
		return out, dice(textos.CodigoBuscaNotIndexed), nil
	}
	if err != nil {
		return out, razon{}, err
	}
	out.Tx = uint64(st.TouchTip)
	if err := s.DB.QueryRow(ctx, `SELECT count(*)::int FROM path_current c
		WHERE c.project_id = $1 AND c.live AND lower(substring(c.path from '\.[^./]+$')) = ANY($2::text[])
		  AND NOT EXISTS (SELECT 1 FROM symbol_file f WHERE f.project_id = c.project_id AND f.path = c.path AND f.tx = c.tx)`,
		p.ID, familyExts(o.Family)).Scan(&out.Pending); err != nil {
		return out, razon{}, err
	}
	// Los que además nombran el paquete van primero: con un nombre corriente son los que importan.
	hint := o.hint()
	// Un archivo con las importaciones apuntadas que no importa el paquete no se lee. Y lo exportado por omisión se importa con
	// cualquier nombre: ahí basta con que importe el paquete.
	key := o.importKey()
	// byAlias: también los que no importan el paquete por su nombre, que pueden hacerlo por un alias de tsconfig.
	candidates := func(byAlias bool) ([]versionOf, error) {
		return s.versions(ctx, `SELECT f.path, f.tx FROM symbol_file f
			JOIN path_current c ON c.project_id = f.project_id AND c.path = f.path AND c.tx = f.tx AND c.live
			WHERE f.project_id = $1 AND f.lang = ANY($3::text[])
			  AND (f.words @> ARRAY[$2::text] OR ($7::bool AND f.words @> ARRAY[$6::text]))
			  AND ($9::bool OR $6::text = '' OR NOT f.words @> ARRAY[$8::text] OR f.words @> ARRAY[$6::text])
			ORDER BY (f.words @> ARRAY[$6::text]) DESC, (f.words @> ARRAY[$4::text]) DESC, f.path LIMIT $5`,
			p.ID, o.Name, familyLangs(o.Family), hint, maxCandidates+1, key, o.isDefault && key != "", symbols.ImportsKnown, byAlias)
	}
	mayAlias := o.Family == famJS
	cands, err := candidates(mayAlias)
	if err != nil {
		return out, razon{}, err
	}
	// Por un alias, lo exportado por omisión se importa sin nombrar nada: se miran los tsconfig de quien depende del paquete.
	byDefault := mayAlias && o.isDefault && key != ""
	if len(cands) == 0 {
		if !byDefault {
			return out, razon{}, nil
		}
		manifests, _, err := s.manifests(ctx, p, o.Family)
		if err != nil || !dependsJS(manifests, []string{o.Package}) {
			return out, razon{}, err
		}
	}
	// Los tsconfig solo se leen si algún archivo nombra el símbolo.
	var aliases tsProject
	if mayAlias {
		var partial bool
		if aliases, partial, err = s.projectAliases(ctx, p, []string{o.Package}, reads); err != nil {
			return out, razon{}, err
		}
		out.Partial = out.Partial || partial
		if aliases == nil {
			if cands, err = candidates(false); err != nil || len(cands) == 0 {
				return out, razon{}, err
			}
		} else if byDefault {
			more, err := s.aliasedFiles(ctx, p, aliases, []string{o.Package})
			if err != nil {
				return out, razon{}, err
			}
			cands = withFirst(more, cands)
		}
	}
	if len(cands) > maxCandidates {
		cands, out.Partial = cands[:maxCandidates], true
	}
	manifests, partial, err := s.manifests(ctx, p, o.Family)
	if err != nil {
		return out, razon{}, err
	}
	out.Partial = out.Partial || partial
	analyze, err := s.analyzer(ctx, o, p, manifests)
	if err != nil || analyze == nil {
		return out, razon{}, err
	}
	analyze = aliases.uses(analyze)
	for _, c := range cands {
		if ctx.Err() != nil || *reads >= maxReads {
			out.Partial = true
			break
		}
		*reads++
		data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(c.tx), c.path, symbols.MaxBytes)
		if err != nil {
			out.Partial = true
			continue
		}
		if f, ok := analyze(c.path, string(data)); ok {
			f.Path, f.Tx = c.path, uint64(c.tx)
			out.Files = append(out.Files, f)
		}
	}
	trimFiles(&out)
	return out, razon{}, nil
}

// trimFiles deja los seguros primero y como mucho maxFiles.
func trimFiles(out *Project) {
	slices.SortStableFunc(out.Files, func(a, b File) int {
		if a.Certainty != b.Certainty {
			return strings.Compare(b.Certainty, a.Certainty) // «seguro» va después de «posible» en el alfabeto
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(out.Files) > maxFiles {
		out.More, out.Files = len(out.Files)-maxFiles, out.Files[:maxFiles]
	}
}

// guarded es analyze con su red (internal/ajeno): el archivo con el que falla no da usos.
func guarded(analyze func(path, src string) (File, bool)) func(path, src string) (File, bool) {
	if analyze == nil {
		return nil
	}
	return func(path, src string) (f File, ok bool) {
		defer ajeno.Red("usos", func(error) { f, ok = File{}, false })
		return analyze(path, src)
	}
}

// analyzer es cómo se mira un archivo del proyecto p en busca de o, con sus manifiestos. Es nil si lo que p importa con ese
// nombre es lo suyo. ctx ya lleva la organización de p.
func (s Search) analyzer(ctx context.Context, o *Origin, p store.Project, manifests []manifest) (out func(path, src string) (File, bool), err error) {
	defer ajeno.Red("usos.manifiestos", func(e error) { out, err = nil, e })
	out, err = s.analyzerHere(ctx, o, p, manifests)
	return guarded(out), err
}

func (s Search) analyzerHere(ctx context.Context, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error) {
	switch o.Family {
	case famGo:
		mods := goMods(manifests)
		return func(path, src string) (File, bool) { return goUses(o, mods, path, src) }, nil
	case famJS:
		pkgs := jsPkgs(manifests)
		return func(path, src string) (File, bool) { return jsUses(o, pkgs, path, src) }, nil
	case famPython:
		// Un proyecto con un paquete propio de ese nombre, o que publica esa distribución, importa el suyo.
		top := o.Package
		own, err := s.versions(ctx, `SELECT path, tx FROM path_current WHERE project_id = $1 AND live AND path = ANY($2::text[]) LIMIT 1`,
			p.ID, []string{top + ".py", "src/" + top + ".py", top + "/__init__.py", "src/" + top + "/__init__.py"})
		if err != nil || len(own) > 0 {
			return nil, err
		}
		if slices.ContainsFunc(manifests, func(m manifest) bool { n := m.name(); return n != "" && pyDist(n) == o.Dist }) {
			return nil, nil
		}
		return func(_, src string) (File, bool) { return pyUses(o, manifests, src) }, nil
	case famRust:
		crates := cargos(manifests)
		return func(path, src string) (File, bool) { return rustUses(o, crates, path, src) }, nil
	}
	if x := families[o.Family]; x != nil {
		return x.analyzer(ctx, s, o, p, manifests)
	}
	return nil, nil
}
