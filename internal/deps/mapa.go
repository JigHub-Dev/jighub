package deps

// El mapa de dependencias entre los proyectos de una organización (docs/diseno/DEPENDENCIAS.md): quién usa a quién, en qué orden
// entrar un cambio que alcanza a varios y qué paquetes se declaran con versiones distintas. Se calcula al pedirlo, con lo que
// dicen los manifiestos, los archivos de bloqueo ya leídos y las importaciones del código: nada se ejecuta ni se guarda. No
// decide permisos: quien llama pasa solo los proyectos que quien mira puede leer, y de los demás no se lee ni una fila.

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/deps/lockfile"
	"jighub/internal/store"
)

// Topes del mapa.
const (
	MaxMapProjects  = 100
	MaxMapEdges     = 1000
	MaxMapVersions  = 200
	maxMapManifests = 600 // manifiestos que se leen en toda la petición
	// Lo declarado se cruza con quien publica cada nombre y se compara entre sí: sin tope, el trabajo crece al cuadrado.
	maxMapDeclared     = 30000 // formas de pedir un paquete que se apuntan en toda la petición
	maxProjectDeclared = 3000  // y de cada proyecto
	maxMapSpecs        = 4     // formas distintas de pedir un mismo paquete que se apuntan de cada proyecto
	MaxMapSpecUses     = 2000  // filas de versiones distintas, entre todos los paquetes
)

// MapMember es un proyecto que quien mira puede leer; Name, su nombre dentro de la organización.
type MapMember struct {
	Name    string
	Project store.Project
}

// MapNode es un proyecto del mapa. Level es su puesto en el orden de todo el mapa: 0, no usa a ningún otro.
type MapNode struct {
	Name      string
	Publishes []Published
	Level     int
	Cycle     bool
}

// MapUse es un paquete que un proyecto toma de otro.
type MapUse struct {
	Ecosystem string
	Name      string
	Spec      string // lo que piden los manifiestos; vacío si solo sale en un archivo de bloqueo
	Version   string // la del archivo de bloqueo; vacío si no está en ninguno
	File      string // el manifiesto que lo pide o, si no, el archivo de bloqueo
	Direct    *bool  // nil: el formato no lo dice
}

// MapEdge es «From usa a To».
type MapEdge struct {
	From, To string
	Packages []MapUse
	// Imports son algunos archivos de From que importan esos paquetes; ImportFiles, cuántos se vieron. ImportsComplete: se
	// miraron todos los archivos donde podría estar, así que cero quiere decir que no se importa.
	Imports         []string
	ImportFiles     int
	ImportsComplete bool
	Ambiguous       bool // más de un proyecto publica alguno de esos paquetes
}

// SpecUse es cómo declara un proyecto un paquete.
type SpecUse struct {
	Project  string
	Spec     string
	Version  string // la bloqueada; vacía si no consta
	Manifest string
	Dev      bool
}

// Divergence es un paquete que proyectos distintos declaran de forma distinta.
type Divergence struct {
	Ecosystem string
	Name      string
	Uses      []SpecUse
}

// MapStep es un paso del orden: lo de un nivel puede ir a la vez; Cycle, que se usan en círculo y hay que entrarlos juntos o
// romper el ciclo.
type MapStep struct {
	Level    int
	Projects []string
	Cycle    bool
}

// Map es el mapa. Partial dice qué quedó sin mirar.
type Map struct {
	Nodes    []MapNode
	Edges    []MapEdge
	Versions []Divergence
	Partial  []string
}

// Map calcula el mapa de members, que son de una sola organización y cuyo ctx ya la lleva.
func (s *Service) Map(ctx context.Context, read Reader, members []MapMember) (Map, error) {
	var out Map
	members = slices.Clone(members)
	slices.SortFunc(members, func(a, b MapMember) int { return strings.Compare(a.Name, b.Name) })
	if len(members) > MaxMapProjects {
		members = members[:MaxMapProjects]
		out.Partial = append(out.Partial, "Hay más proyectos de los que caben en el mapa: faltan los últimos por nombre.")
	}
	published := make([][]Published, len(members))
	declared := make([][]Declared, len(members))
	budget, room, cut := maxMapManifests, maxMapDeclared, false
	for i, m := range members {
		pub, decl, partial, err := s.mapManifests(ctx, read, m.Project, &budget, min(room, maxProjectDeclared))
		if err != nil {
			return Map{}, err
		}
		room -= len(decl)
		published[i], declared[i], cut = pub, decl, cut || partial
		out.Nodes = append(out.Nodes, MapNode{Name: m.Name, Publishes: pub})
	}
	if cut {
		out.Partial = append(out.Partial, "No se leyeron todos los manifiestos o todas sus dependencias: pueden faltar usos.")
	}

	providers := mapProviders(members, published)
	builder := newEdgeBuilder(members, published, providers)
	for i, m := range members {
		for _, d := range declared[i] {
			builder.declared(m.Name, d)
		}
	}
	if len(providers) > 0 {
		rows, more, err := s.Dependents(ctx, byOrgOf(members), allPublished(published))
		if err != nil {
			return Map{}, err
		}
		if more {
			out.Partial = append(out.Partial, moreLockUses)
		}
		names := map[uuid.UUID]string{}
		for _, m := range members {
			names[m.Project.ID] = m.Name
		}
		for _, r := range rows {
			builder.locked(names[r.Project], r)
		}
	}
	out.Edges = builder.edges()
	if len(out.Edges) > MaxMapEdges {
		out.Edges = out.Edges[:MaxMapEdges]
		out.Partial = append(out.Partial, "Hay más relaciones de las que caben: el mapa y el orden están incompletos.")
	}
	partial, err := s.mapImports(ctx, read, members, out.Edges)
	if err != nil {
		return Map{}, err
	}
	if partial {
		out.Partial = append(out.Partial, "No se miraron las importaciones de todo el código.")
	}

	levels := map[string]MapStep{}
	for _, step := range Order(out.Edges, nil) {
		for _, name := range step.Projects {
			levels[name] = step
		}
	}
	for i := range out.Nodes {
		step := levels[out.Nodes[i].Name]
		out.Nodes[i].Level, out.Nodes[i].Cycle = step.Level, step.Cycle
	}

	versions, more := divergences(members, declared)
	if more {
		out.Partial = append(out.Partial, "Hay más versiones distintas de las que se enseñan.")
	}
	short, err := s.lockedVersions(ctx, members, versions)
	if err != nil {
		return Map{}, err
	}
	if short && !slices.Contains(out.Partial, moreLockUses) {
		out.Partial = append(out.Partial, moreLockUses)
	}
	out.Versions = versions
	return out, nil
}

func byOrgOf(members []MapMember) map[uuid.UUID][]uuid.UUID {
	out := map[uuid.UUID][]uuid.UUID{}
	for _, m := range members {
		out[m.Project.OrgID] = append(out[m.Project.OrgID], m.Project.ID)
	}
	return out
}

func allPublished(published [][]Published) (out []Published) {
	seen := map[string]bool{}
	for _, list := range published {
		for _, p := range list {
			if k := packageKey(p.Ecosystem, p.Name); !seen[k] {
				seen[k] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// declarations junta lo que pide un proyecto: cada forma de pedirlo una vez y hasta room.
type declarations struct {
	list []Declared
	seen map[[3]string]bool
	room int
}

// add apunta x; con falso ya no cabía.
func (d *declarations) add(x Declared) bool {
	k := [3]string{x.Ecosystem, x.Name, x.Spec}
	switch {
	case d.seen[k]:
		return true
	case len(d.list) >= d.room:
		return false
	}
	if d.seen == nil {
		d.seen = map[[3]string]bool{}
	}
	d.seen[k] = true
	d.list = append(d.list, x)
	return true
}

// publishedName dice si el nombre que publica un manifiesto se puede buscar: el texto es ajeno y uno que no sea UTF-8 haría
// fallar la consulta, y con ella el mapa de toda la organización.
func publishedName(name string) bool {
	return name != "" && len(name) <= maxName && utf8.ValidString(name) && !strings.ContainsRune(name, 0)
}

// mapManifests lee una sola vez los manifiestos vigentes: qué publica el proyecto y qué pide, hasta room declaraciones.
func (s *Service) mapManifests(ctx context.Context, read Reader, p store.Project, budget *int, room int) (published []Published, declared []Declared, partial bool, err error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil, nil, false, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT path, tx, size FROM path_current
		WHERE project_id = $1 AND live AND (name_lower = ANY($2::text[]) OR name_lower LIKE ANY($3::text[]))
			AND path !~ $5
		ORDER BY length(path) - length(replace(path, '/', '')), path LIMIT $4`,
		p.ID, lockfile.Manifests, append(slices.Clone(lockfile.ManifestPatterns), "%.gemspec"), maxPublishManifests+1, lockfile.IgnoredPattern)
	if err != nil {
		return nil, nil, false, err
	}
	type manifest struct {
		path     string
		tx, size int64
	}
	var list []manifest
	defer rows.Close()
	for rows.Next() {
		var m manifest
		if err := rows.Scan(&m.path, &m.tx, &m.size); err != nil {
			return nil, nil, false, err
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	rows.Close()
	if len(list) > maxPublishManifests {
		list, partial = list[:maxPublishManifests], true
	}
	seen := map[string]bool{}
	decl := declarations{room: room}
	for _, m := range list {
		if len(m.path) > maxPath {
			continue
		}
		if m.size > maxManifestBytes || *budget <= 0 {
			partial = true
			continue
		}
		*budget--
		data, _, err := read.ReadFile(ctx, p.JigdProject, uint64(m.tx), m.path, maxManifestBytes)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, false, ctx.Err()
			}
			partial = true
			continue
		}
		if eco, name := publishedIn(m.path, data); publishedName(name) {
			if k := packageKey(eco, name); !seen[k] {
				seen[k] = true
				published = append(published, Published{Ecosystem: eco, Name: name, Manifest: m.path})
			}
		}
		if strings.HasSuffix(strings.ToLower(m.path), ".gemspec") {
			continue
		}
		found, err := lockfile.Constraints(ctx, m.path, data)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, false, ctx.Err()
			}
			partial = true
		}
		for _, c := range found {
			if !decl.add(Declared{Ecosystem: c.Ecosystem, Name: c.Name, Declaration: Declaration{Manifest: m.path, Spec: c.Spec, Dev: c.Dev}}) {
				partial = true
				break
			}
		}
	}
	return published, decl.list, partial, nil
}

// mapProviders es quién publica cada paquete. Si lo publican un proyecto y sus derivados, cuenta el que no es derivado.
func mapProviders(members []MapMember, published [][]Published) map[string][]string {
	type owner struct {
		name    string
		derived bool
	}
	all := map[string][]owner{}
	for i, m := range members {
		for _, p := range published[i] {
			k := packageKey(p.Ecosystem, p.Name)
			all[k] = append(all[k], owner{m.Name, m.Project.OriginProjectID != nil})
		}
	}
	out := make(map[string][]string, len(all))
	for k, owners := range all {
		original := slices.ContainsFunc(owners, func(o owner) bool { return !o.derived })
		for _, o := range owners {
			if !original || !o.derived {
				out[k] = append(out[k], o.name)
			}
		}
	}
	return out
}

type edgeBuilder struct {
	providers map[string][]string
	own       map[string]map[string]bool // lo que publica cada proyecto: usar lo propio no es depender de otro
	byPair    map[[2]string]*MapEdge
}

func newEdgeBuilder(members []MapMember, published [][]Published, providers map[string][]string) *edgeBuilder {
	b := &edgeBuilder{providers: providers, own: map[string]map[string]bool{}, byPair: map[[2]string]*MapEdge{}}
	for i, m := range members {
		keys := map[string]bool{}
		for _, p := range published[i] {
			keys[packageKey(p.Ecosystem, p.Name)] = true
		}
		b.own[m.Name] = keys
	}
	return b
}

// use da la fila del paquete en cada relación que abre.
func (b *edgeBuilder) use(from, ecosystem, name string, fill func(*MapUse)) {
	k := packageKey(ecosystem, name)
	if from == "" || b.own[from][k] {
		return
	}
	for _, to := range b.providers[k] {
		if to == from {
			continue
		}
		pair := [2]string{from, to}
		e := b.byPair[pair]
		if e == nil {
			e = &MapEdge{From: from, To: to}
			b.byPair[pair] = e
		}
		e.Ambiguous = e.Ambiguous || len(b.providers[k]) > 1
		i := slices.IndexFunc(e.Packages, func(u MapUse) bool { return packageKey(u.Ecosystem, u.Name) == k })
		if i < 0 {
			i = len(e.Packages)
			e.Packages = append(e.Packages, MapUse{Ecosystem: ecosystem, Name: name})
		}
		fill(&e.Packages[i])
	}
}

func (b *edgeBuilder) declared(from string, d Declared) {
	b.use(from, d.Ecosystem, d.Name, func(u *MapUse) {
		yes := true
		u.Direct = &yes
		u.Spec = addValue(u.Spec, d.Spec)
		if u.File == "" {
			u.File = d.Manifest
		}
	})
}

func (b *edgeBuilder) locked(from string, r Dependent) {
	b.use(from, r.Ecosystem, r.Name, func(u *MapUse) {
		u.Version = addValue(u.Version, r.Version)
		if u.File == "" {
			u.File = r.Path
		}
		if r.Direct != nil && (u.Direct == nil || *r.Direct) {
			u.Direct = r.Direct
		}
	})
}

// addValue junta valores distintos separados por comas, sin crecer sin fin.
func addValue(list, v string) string {
	switch {
	case v == "" || len(list) > 200 || slices.Contains(strings.Split(list, ", "), v):
		return list
	case list == "":
		return v
	}
	return list + ", " + v
}

func (b *edgeBuilder) edges() []MapEdge {
	out := make([]MapEdge, 0, len(b.byPair))
	for _, e := range b.byPair {
		slices.SortFunc(e.Packages, func(x, y MapUse) int {
			if c := strings.Compare(x.Ecosystem, y.Ecosystem); c != 0 {
				return c
			}
			return strings.Compare(x.Name, y.Name)
		})
		out = append(out, *e)
	}
	slices.SortFunc(out, func(x, y MapEdge) int {
		if c := strings.Compare(x.From, y.From); c != 0 {
			return c
		}
		return strings.Compare(x.To, y.To)
	})
	return out
}

// Order es el orden en que entrar un cambio: primero lo que se usa, después quien lo usa. Con from (los proyectos donde empieza
// el cambio) salen ellos y todo lo que los usa, directa o indirectamente; sin from, todo lo que tiene alguna relación. Los
// proyectos que se usan en círculo salen juntos y marcados.
func Order(edges []MapEdge, from []string) []MapStep {
	uses, usedBy := map[string][]string{}, map[string][]string{}
	for _, e := range edges {
		uses[e.From] = append(uses[e.From], e.To)
		usedBy[e.To] = append(usedBy[e.To], e.From)
	}
	in := map[string]bool{}
	if len(from) > 0 {
		queue := slices.Clone(from)
		for _, name := range queue {
			in[name] = true
		}
		for i := 0; i < len(queue); i++ {
			for _, next := range usedBy[queue[i]] {
				if !in[next] {
					in[next] = true
					queue = append(queue, next)
				}
			}
		}
	} else {
		for _, e := range edges {
			in[e.From], in[e.To] = true, true
		}
	}
	names := make([]string, 0, len(in))
	for name := range in {
		names = append(names, name)
	}
	slices.Sort(names)

	// Tarjan: cada grupo (componente fuertemente conexa) se cierra después de todo lo que usa, así que su nivel ya se sabe.
	index, low, onStack := map[string]int{}, map[string]int{}, map[string]bool{}
	group, levels := map[string]int{}, []int{}
	var stack []string
	var plain = map[int][]string{}
	var cycles []MapStep
	var visit func(string)
	visit = func(v string) {
		index[v] = len(index) + 1
		low[v] = index[v]
		stack, onStack[v] = append(stack, v), true
		for _, w := range uses[v] {
			switch {
			case !in[w]:
			case index[w] == 0:
				visit(w)
				low[v] = min(low[v], low[w])
			case onStack[w]:
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] != index[v] {
			return
		}
		at := slices.Index(stack, v)
		members := slices.Clone(stack[at:])
		stack = stack[:at]
		id := len(levels)
		for _, m := range members {
			onStack[m], group[m] = false, id
		}
		level := 0
		for _, m := range members {
			for _, w := range uses[m] {
				if in[w] && group[w] != id {
					level = max(level, levels[group[w]]+1)
				}
			}
		}
		levels = append(levels, level)
		if len(members) > 1 {
			slices.Sort(members)
			cycles = append(cycles, MapStep{Level: level, Projects: members, Cycle: true})
			return
		}
		plain[level] = append(plain[level], v)
	}
	for _, name := range names {
		if index[name] == 0 {
			visit(name)
		}
	}
	out := cycles
	for level, list := range plain {
		slices.Sort(list)
		out = append(out, MapStep{Level: level, Projects: list})
	}
	slices.SortFunc(out, func(a, b MapStep) int {
		if a.Level != b.Level {
			return a.Level - b.Level
		}
		if a.Cycle != b.Cycle {
			if a.Cycle {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Projects[0], b.Projects[0])
	})
	return out
}

// versionSpec dice si lo escrito pide una versión: una ruta o un enlace del propio árbol no cuentan.
func versionSpec(spec string) bool {
	if spec == "" {
		return false
	}
	for _, p := range []string{"workspace:", "file:", "link:", "portal:", ".", "/"} {
		if strings.HasPrefix(spec, p) {
			return false
		}
	}
	return true
}

// divergences son los paquetes que dos proyectos declaran de forma distinta. more: quedaron paquetes o formas sin enseñar.
func divergences(members []MapMember, declared [][]Declared) (out []Divergence, more bool) {
	type seenPackage struct {
		d     Divergence
		specs map[string][]string // proyecto → lo que pide
		cut   bool
	}
	all := map[string]*seenPackage{}
	for i, m := range members {
		for _, d := range declared[i] {
			if !versionSpec(d.Spec) {
				continue
			}
			k := packageKey(d.Ecosystem, d.Name)
			p := all[k]
			if p == nil {
				p = &seenPackage{d: Divergence{Ecosystem: d.Ecosystem, Name: d.Name}, specs: map[string][]string{}}
				all[k] = p
			}
			if !slices.Contains(p.specs[m.Name], d.Spec) {
				if len(p.specs[m.Name]) >= maxMapSpecs {
					p.cut = true
					continue
				}
				p.specs[m.Name] = append(p.specs[m.Name], d.Spec)
				p.d.Uses = append(p.d.Uses, SpecUse{Project: m.Name, Spec: d.Spec, Manifest: d.Manifest, Dev: d.Dev})
			}
		}
	}
	for _, p := range all {
		distinct := map[string]bool{}
		for _, specs := range p.specs {
			slices.Sort(specs)
			distinct[strings.Join(specs, "\x00")] = true
		}
		if len(distinct) > 1 {
			out = append(out, p.d)
			more = more || p.cut
		}
	}
	slices.SortFunc(out, func(a, b Divergence) int {
		if c := strings.Compare(a.Ecosystem, b.Ecosystem); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	if len(out) > MaxMapVersions {
		out, more = out[:MaxMapVersions], true
	}
	rows := 0
	for i, d := range out {
		if rows += len(d.Uses); rows > MaxMapSpecUses {
			return out[:i], true
		}
	}
	return out, more
}

const moreLockUses = "Hay más usos en archivos de bloqueo de los que se miran."

// lockedVersions añade la versión que dicen los archivos de bloqueo, si consta. more: había más usos de los que se miran.
func (s *Service) lockedVersions(ctx context.Context, members []MapMember, list []Divergence) (more bool, err error) {
	if len(list) == 0 {
		return false, nil
	}
	wanted := make([]Published, len(list))
	for i, d := range list {
		wanted[i] = Published{Ecosystem: d.Ecosystem, Name: d.Name}
	}
	rows, more, err := s.Dependents(ctx, byOrgOf(members), wanted)
	if err != nil {
		return false, err
	}
	names := map[uuid.UUID]string{}
	for _, m := range members {
		names[m.Project.ID] = m.Name
	}
	direct, every := map[string]string{}, map[string]string{}
	for _, r := range rows {
		k := names[r.Project] + "\x00" + packageKey(r.Ecosystem, r.Name)
		every[k] = addValue(every[k], r.Version)
		if Yes(r.Direct) {
			direct[k] = addValue(direct[k], r.Version)
		}
	}
	for i := range list {
		for j := range list[i].Uses {
			u := &list[i].Uses[j]
			k := u.Project + "\x00" + packageKey(list[i].Ecosystem, list[i].Name)
			if u.Version = direct[k]; u.Version == "" {
				u.Version = every[k]
			}
		}
	}
	return more, nil
}
