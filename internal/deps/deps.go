// Package deps lleva las dependencias de cada proyecto: qué paquetes dicen sus archivos de bloqueo, quién depende de quién, qué
// versiones tienen un fallo conocido y el SBOM (docs/diseno/DEPENDENCIAS.md). Los archivos se leen de jig como texto: aquí no se
// ejecuta nada de un proyecto, y ningún nombre ni versión sale a un servicio de fuera (internal/deps/osv consulta una base
// descargada).
//
// Ninguna función decide permisos: la lista y el SBOM son de quien lee el código, los avisos de quien puede entrar cambios y
// descartarlos de quien mantiene. Lo comprueba quien llama (internal/web, internal/api).
package deps

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/deps/lockfile"
	"jighub/internal/deps/osv"
	"jighub/internal/deps/sbom"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes. Lo que queda fuera se dice (Status.Omitted, LockFile.Truncated).
const (
	MaxLockfiles = 50
	MaxPackages  = 20000 // en todo el proyecto
	MaxReason    = 500   // letras del motivo de un descarte
	// MaxAlerts es cuántos fallos abiertos se guardan por proyecto, los más graves; Status.AlertsOmitted dice cuántos sobran.
	MaxAlerts = 5000
	// MaxEdges es cuántas relaciones «requiere» se guardan entre todos los archivos de un proyecto. Lo que sobra deja el archivo
	// marcado como recortado.
	MaxEdges = 100_000

	maxAlertRows = 20000 // filas que se leen: los abiertos, que van primero, y lo que quepa del historial
	maxChain     = 20    // paquetes de la cadena más larga que se cuenta
	maxRequires  = 500
	maxName      = 300
	maxVersion   = 128
	maxPath      = 1000
	pathPage     = 5000
	matchBatch   = 500
)

// Formatos del SBOM.
const (
	SPDX      = "spdx"
	CycloneDX = "cyclonedx"
)

var (
	ErrNotFound = errors.New("ese aviso no existe")                        // idioma: no
	ErrState    = errors.New("el aviso ya está así")                       // idioma: no
	ErrReason   = errors.New("escribe el motivo, de hasta 500 caracteres") // idioma: no
	ErrFormat   = errors.New("el formato es spdx o cyclonedx")             // idioma: no
)

// Reader lee un archivo de un @N (jigd.Client).
type Reader interface {
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Base es la base de fallos conocidos (osv.DB).
type Base interface {
	Match(ctx context.Context, ecosystem string, refs []osv.Ref) (map[osv.Ref][]osv.Vuln, error)
	Synced(ctx context.Context) (map[string]time.Time, error)
}

// Service calcula y lee las dependencias.
type Service struct {
	Q     store.Querier
	Pool  *pgxpool.Pool // para escribir en una transacción
	JD    Reader        // solo lo usa Compute
	Authz *authz.Authorizer
	Hub   *notify.Hub // nil: no se avisa
	// Base arma la base de fallos sobre unas consultas (las de la transacción); nil es osv.New.
	Base func(store.Querier) Base
	// Want pide descargar ya la base de esos ecosistemas; nil: esta instalación no descarga.
	Want func(ctx context.Context, ecosystems []string)
}

func (s *Service) base(q store.Querier) Base {
	if s.Base != nil {
		return s.Base(q)
	}
	return osv.New(q)
}

// LockFile es un archivo de bloqueo leído.
type LockFile struct {
	Path      string
	Ecosystem string
	Tx        uint64 // el último @N que lo cambió
	Packages  int
	Truncated bool
	Error     string // por qué no se pudo leer
	// El formato dice qué es directo y qué es de desarrollo (formats.go).
	KnowsDirect bool
	KnowsDev    bool
}

// Status dice hasta dónde está calculado un proyecto y con qué base.
type Status struct {
	Computed   bool
	Tx         uint64
	ComputedAt time.Time
	Omitted    int // archivos de bloqueo que pasan del tope
	// AlertsOmitted es cuántos fallos menos graves no caben en MaxAlerts. Solo para quien puede ver los avisos.
	AlertsOmitted int
	Files         []LockFile
	// Archived: ya no se recalcula. Database es entonces la descarga con la que se comparó cada ecosistema que usa, no la que
	// haya hoy.
	Archived bool
	Database map[string]time.Time // ecosistema → última descarga; vacía, no hay base
	Missing  []string             // ecosistemas que el proyecto usa sin revisar (reviewed)
}

// reviewed es la única regla de si no tener avisos de ecosystem quiere decir algo, y da la descarga con la que se cruzó el
// proyecto (mark, ver syncMark). Vivo: hay base y esa descarga todavía vale; con una vieja se enseña lo que encontró, pero
// cuenta como sin revisar hasta recalcular. Archivado: ya no se recalcula, así que vale lo que se comparó, que se enseña con su
// fecha y sin darlo por al día; no depende de la base que haya hoy.
func reviewed(mark, ecosystem string, synced map[string]time.Time, archived bool) (time.Time, bool) {
	for part := range strings.SplitSeq(mark, ";") {
		if unix, ok := strings.CutPrefix(part, ecosystem+"="); ok {
			n, err := strconv.ParseInt(unix, 10, 64)
			if err != nil {
				break
			}
			at := time.Unix(n, 0)
			if archived {
				return at, true
			}
			_, have := synced[ecosystem]
			return at, have && osv.Current(at)
		}
	}
	return time.Time{}, false
}

// Total es cuántos paquetes hay entre todos los archivos.
func (s Status) Total() int {
	n := 0
	for _, f := range s.Files {
		n += f.Packages
	}
	return n
}

// Package es un paquete en un archivo de bloqueo.
type Package struct {
	Ecosystem string
	Name      string
	Version   string
	Path      string
	Direct    *bool    // nil: el formato no lo dice
	Dev       *bool    // nil: el formato no lo dice
	Requires  []string // «nombre@versión»
	UsedBy    []string // quién lo requiere en el mismo archivo
	SinceTx   uint64
	License   string // la que escribe el archivo de bloqueo; vacía si no la dice
}

// Ref es «nombre@versión», como aparece en Requires y UsedBy.
func (p Package) Ref() string { return p.Name + "@" + p.Version }

// Status lee hasta dónde está calculado el proyecto.
func (s *Service) Status(ctx context.Context, p store.Project) (Status, error) {
	var out Status
	var mark string
	st, err := s.Q.GetDepsState(ctx, p.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return out, err
	default:
		out.Computed, out.Tx, out.ComputedAt, out.Omitted = st.Tx > 0, uint64(st.Tx), st.ComputedAt.Time, int(st.Omitted)
		out.AlertsOmitted = int(st.AlertsOmitted)
		mark = st.OsvSync
	}
	files, err := s.Q.ListDepsFiles(ctx, p.ID)
	if err != nil {
		return out, err
	}
	synced, err := s.base(s.Q).Synced(ctx)
	if err != nil {
		return out, err
	}
	out.Archived, out.Database = p.ArchivedAt.Valid, synced
	if out.Archived {
		out.Database = map[string]time.Time{}
	}
	for _, f := range files {
		out.Files = append(out.Files, LockFile{Path: f.Path, Ecosystem: f.Ecosystem, Tx: uint64(f.Tx), Packages: int(f.Packages),
			Truncated: f.Truncated, Error: f.Error, KnowsDirect: f.KnowsDirect, KnowsDev: f.KnowsDev})
		if f.Packages == 0 {
			continue
		}
		switch at, ok := reviewed(mark, f.Ecosystem, synced, out.Archived); {
		case !ok:
			if !slices.Contains(out.Missing, f.Ecosystem) {
				out.Missing = append(out.Missing, f.Ecosystem)
			}
		case out.Archived:
			out.Database[f.Ecosystem] = at
		}
	}
	slices.Sort(out.Missing)
	return out, nil
}

// Packages devuelve los paquetes de todos los archivos, ordenados por ecosistema, nombre, versión y ruta.
func (s *Service) Packages(ctx context.Context, p store.Project) ([]Package, error) {
	rows, err := s.Q.ListDepsPackages(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	files, err := s.Q.ListDepsFiles(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	declares := map[string]store.DepsFile{}
	for _, f := range files {
		declares[f.Path] = f
	}
	out := make([]Package, len(rows))
	users := map[string][]string{} // ruta y «nombre@versión» → quién lo requiere
	for i, r := range rows {
		f := declares[r.Path]
		out[i] = Package{Ecosystem: r.Ecosystem, Name: r.Name, Version: r.Version, Path: r.Path, Direct: known(r.Direct, f.KnowsDirect),
			Dev: known(r.Dev, f.KnowsDev), Requires: r.Requires, SinceTx: uint64(r.SinceTx), License: r.License}
		ref := out[i].Ref() // una sola cadena para todas las relaciones de este paquete
		for _, req := range r.Requires {
			k := r.Path + "\x00" + req
			users[k] = append(users[k], ref)
		}
	}
	for i := range out {
		out[i].UsedBy = users[out[i].Path+"\x00"+out[i].Ref()]
	}
	return out, nil
}

// Chains dice, por archivo de bloqueo, por dónde se llega a cada paquete desde una dependencia directa. Se arma una vez (un
// recorrido por archivo) y sirve para todos los avisos.
type Chains map[string]map[string]chainStep // archivo y «nombre@versión»

type chainStep struct {
	from string // el paquete anterior en el camino más corto; vacío en una directa
	n    int    // cuántos paquetes lleva la cadena hasta aquí
}

// NewChains recorre cada archivo desde sus directas, hasta maxChain paquetes.
func NewChains(pkgs []Package) Chains {
	out := Chains{}
	next := map[string]map[string][]string{} // archivo → paquete → lo que requiere
	queue := map[string][]string{}
	for _, p := range pkgs {
		if out[p.Path] == nil {
			out[p.Path], next[p.Path] = map[string]chainStep{}, map[string][]string{}
		}
		ref := p.Ref()
		for _, u := range p.UsedBy {
			next[p.Path][u] = append(next[p.Path][u], ref)
		}
		if Yes(p.Direct) {
			out[p.Path][ref] = chainStep{n: 1}
			queue[p.Path] = append(queue[p.Path], ref)
		}
	}
	for path, q := range queue {
		seen := out[path]
		for i := 0; i < len(q); i++ {
			step := seen[q[i]]
			if step.n >= maxChain {
				continue
			}
			for _, to := range next[path][q[i]] {
				if _, ok := seen[to]; !ok {
					seen[to] = chainStep{from: q[i], n: step.n + 1}
					q = append(q, to)
				}
			}
		}
	}
	return out
}

// To es la cadena más corta desde una directa hasta target dentro de un archivo, las dos incluidas. nil si ninguna directa llega
// en maxChain paquetes o el archivo no dice quién requiere a quién.
func (c Chains) To(path, target string) []string {
	seen := c[path]
	step, ok := seen[target]
	if !ok {
		return nil
	}
	chain := make([]string, step.n)
	for i := step.n - 1; i >= 0; i-- {
		chain[i] = target
		target = seen[target].from
	}
	return chain
}

// Dismissal es un descarte.
type Dismissal struct {
	At     time.Time
	By     string // usuario; vacío si su cuenta ya no existe
	Reason string
}

// Estados de un aviso.
const (
	Open      = "open"
	Dismissed = "dismissed"
	Resolved  = "resolved"
)

// Alert es un fallo conocido en una versión que el proyecto usa o usó.
type Alert struct {
	ID        uuid.UUID
	Ecosystem string
	Name      string
	Version   string
	VulnID    string
	Aliases   []string
	Summary   string
	Severity  string // critical | high | medium | low | ""
	FixedIn   string // la menor versión que arregla este fallo; "" sin arreglo publicado
	// UpgradeTo y ClosesAll van solo en los abiertos: la mayor FixedIn de los abiertos del mismo paquete y versión, y si
	// subir a ella los cubre todos (falso cuando alguno no tiene arreglo publicado).
	UpgradeTo  string
	ClosesAll  bool
	URL        string
	SinceTx    uint64 // primer @N en que jighub vio esa versión con el fallo
	FirstSeen  time.Time
	Direct     *bool    // nil: ningún formato lo aclara
	Dev        *bool    // solo de desarrollo; nil: no consta
	Paths      []string // archivos de bloqueo que la tienen
	Via        []string // de una directa hasta ella, en el primero de Paths
	Dismissed  *Dismissal
	ResolvedAt *time.Time
}

// State es open, dismissed o resolved. Uno resuelto lo es aunque además se hubiera descartado.
func (a Alert) State() string {
	switch {
	case a.ResolvedAt != nil:
		return Resolved
	case a.Dismissed != nil:
		return Dismissed
	}
	return Open
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

// SeverityName es la gravedad como se lee.
func SeverityName(s string) idioma.Texto {
	switch s {
	case "critical":
		return textos.CodigoAnalisisDepCritica
	case "high":
		return textos.CodigoAnalisisDepAlta
	case "medium":
		return textos.CodigoAnalisisDepMedia
	case "low":
		return textos.CodigoAnalisisDepBaja
	}
	return textos.CodigoAnalisisSinClasificar
}

// Alerts devuelve todos los avisos, los más graves primero y, a igual gravedad, los que llevan más tiempo.
func (s *Service) Alerts(ctx context.Context, p store.Project) ([]Alert, error) {
	pkgs, err := s.Packages(ctx, p)
	if err != nil {
		return nil, err
	}
	return s.AlertsOf(ctx, p, pkgs)
}

// AlertsOf es Alerts para quien ya leyó los paquetes.
func (s *Service) AlertsOf(ctx context.Context, p store.Project, pkgs []Package) ([]Alert, error) {
	rows, err := s.Q.ListDepsAlerts(ctx, store.ListDepsAlertsParams{ProjectID: p.ID, Lim: maxAlertRows})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	at := map[string][]Package{}
	for _, k := range pkgs {
		key := k.Ecosystem + "\x00" + k.Ref()
		at[key] = append(at[key], k)
	}
	var chains Chains // solo si algún aviso es de algo que no es directo
	out := make([]Alert, len(rows))
	for i, r := range rows {
		a := Alert{ID: r.ID, Ecosystem: r.Ecosystem, Name: r.Name, Version: r.Version, VulnID: r.VulnID, Aliases: r.Aliases,
			Summary: r.Summary, Severity: r.Severity, FixedIn: r.FixedIn, URL: r.Url, SinceTx: uint64(r.FirstTx), FirstSeen: r.FirstSeenAt.Time}
		if r.DismissedAt.Valid {
			a.Dismissed = &Dismissal{At: r.DismissedAt.Time, By: r.DismissedHandle, Reason: r.DismissReason}
		}
		if r.ResolvedAt.Valid {
			t := r.ResolvedAt.Time
			a.ResolvedAt = &t
		}
		if used := at[r.Ecosystem+"\x00"+r.Name+"@"+r.Version]; len(used) > 0 && a.ResolvedAt == nil {
			a.Direct, a.Dev = used[0].Direct, used[0].Dev
			for _, k := range used {
				a.Paths = append(a.Paths, k.Path)
				a.Direct, a.Dev = mergeAny(a.Direct, k.Direct), mergeAll(a.Dev, k.Dev)
			}
			if !Yes(a.Direct) {
				if chains == nil {
					chains = NewChains(pkgs)
				}
				a.Via = chains.To(a.Paths[0], r.Name+"@"+r.Version)
			}
		}
		out[i] = a
	}
	setUpgrades(out)
	slices.SortStableFunc(out, func(a, b Alert) int {
		if d := severityRank(b.Severity) - severityRank(a.Severity); d != 0 {
			return d
		}
		if a.SinceTx != b.SinceTx {
			if a.SinceTx < b.SinceTx {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name+"@"+a.Version+a.VulnID, b.Name+"@"+b.Version+b.VulnID)
	})
	return out, nil
}

// setUpgrades llena UpgradeTo y ClosesAll: quien sube solo a la FixedIn de un aviso puede quedarse con otro del mismo
// paquete. Los descartados y resueltos no cuentan.
func setUpgrades(alerts []Alert) {
	type target struct {
		version string
		missing bool
	}
	key := func(a Alert) string { return a.Ecosystem + "\x00" + a.Name + "\x00" + a.Version }
	at := map[string]target{}
	for _, a := range alerts {
		if a.State() != Open {
			continue
		}
		t := at[key(a)]
		switch {
		case a.FixedIn == "":
			t.missing = true
		case t.version == "":
			t.version = a.FixedIn
		default:
			c, ok := osv.Compare(a.Ecosystem, a.FixedIn, t.version)
			if !ok {
				t.missing = true // sin poder ordenarlas no se promete que una las cubra
			} else if c > 0 {
				t.version = a.FixedIn
			}
		}
		at[key(a)] = t
	}
	for i, a := range alerts {
		if a.State() == Open {
			t := at[key(a)]
			alerts[i].UpgradeTo, alerts[i].ClosesAll = t.version, !t.missing
		}
	}
}

// SBOM escribe la lista de paquetes en el formato pedido. name identifica al proyecto («organización/proyecto»).
func (s *Service) SBOM(ctx context.Context, w io.Writer, p store.Project, name, format string) error {
	if format != SPDX && format != CycloneDX {
		return ErrFormat
	}
	doc, err := s.doc(ctx, p, name)
	if err != nil {
		return err
	}
	if format == SPDX {
		return sbom.SPDX(w, doc)
	}
	return sbom.CycloneDX(w, doc)
}

// SBOMFile es el nombre con que se descarga.
func SBOMFile(slug, format string) string {
	if format == CycloneDX {
		return slug + ".cdx.json"
	}
	return slug + ".spdx.json"
}

// doc junta cada versión una sola vez, aunque salga en varios archivos.
func (s *Service) doc(ctx context.Context, p store.Project, name string) (sbom.Doc, error) {
	doc := sbom.Doc{Project: name}
	st, err := s.Q.GetDepsState(ctx, p.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return doc, err
	}
	doc.Tx, doc.Created = uint64(st.Tx), st.ComputedAt.Time
	if doc.Created.IsZero() {
		doc.Created = time.Now()
	}
	rows, err := s.Q.ListDepsPackages(ctx, p.ID)
	if err != nil {
		return doc, err
	}
	var last string
	for _, r := range rows { // vienen por ecosistema, nombre y versión
		key := r.Ecosystem + "\x00" + r.Name + "\x00" + r.Version
		if key != last {
			last = key
			doc.Packages = append(doc.Packages, lockfile.Package{Ecosystem: r.Ecosystem, Name: r.Name, Version: r.Version,
				Direct: r.Direct, Dev: r.Dev, Requires: slices.Clone(r.Requires), License: r.License})
			continue
		}
		k := &doc.Packages[len(doc.Packages)-1]
		k.Direct, k.Dev = k.Direct || r.Direct, k.Dev && r.Dev
		k.Requires = union(k.Requires, r.Requires)
		if k.License == "" {
			k.License = r.License
		}
	}
	return doc, nil
}

func union(a, b []string) []string {
	out := append(slices.Clone(a), b...)
	slices.Sort(out)
	return slices.Compact(out)
}
