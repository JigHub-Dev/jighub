// Package releases son las Versiones de jighub (las «releases» de GitHub): un marcador fijo del tronco más notas de jighub y
// archivos descargables.
//
// El marcador fijo es el `tag` (P2: hoy lo guarda jighub mientras jig no tiene marcadores propios, ver internal/trunks). Las notas
// juntan lo que el usuario escribe con un resumen generado de los cambios incluidos desde la versión anterior (agrupados por tarea y
// por etiqueta, con los agentes y las personas) que se congela al publicar. Los archivos salen de `export` del @N de la versión,
// empaquetados en tar.gz y zip con su suma SHA-256.
package releases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// MaxItems es cuántos cambios entran en el resumen de una versión; más allá se cuentan pero no se listan.
const MaxItems = 2000

// ReservedTags son las etiquetas que chocarían con las páginas de `/versiones/...`.
var ReservedTags = map[string]bool{"nueva": true, "comparar": true}

// Jig es lo que Versiones necesita de jigd.
type Jig interface {
	Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error)
	// Blobs da contenidos por la huella que da Tree (el de un enlace es su destino); StreamContent, uno por trozos.
	Blobs(ctx context.Context, project string, tx uint64, hashes []string) (map[string][]byte, error)
	StreamContent(ctx context.Context, project string, tx uint64, path string, w io.Writer) (int64, error)
}

// Storage aparta sitio para un adjunto y corre insert solo si cabe (*espacio.Service).
type Storage interface {
	ReserveStorage(ctx context.Context, q store.Querier, org uuid.UUID, add int64, insert func(context.Context, store.Querier) error) error
	// Reserve aparta sitio antes de escribir en disco; la función que devuelve lo suelta.
	Reserve(ctx context.Context, org uuid.UUID, bytes int64) (release func(), err error)
}

// unlimited es el Storage de quien no conecta ninguno.
type unlimited struct{}

func (unlimited) ReserveStorage(ctx context.Context, q store.Querier, _ uuid.UUID, _ int64, insert func(context.Context, store.Querier) error) error {
	return insert(ctx, q)
}

func (unlimited) Reserve(context.Context, uuid.UUID, int64) (func(), error) { return func() {}, nil }

// Service es el servicio de versiones.
type Service struct {
	q      store.Querier
	jig    Jig
	trunks *trunks.Service
	labels *labels.Service
	dir    string // carpeta de datos de jighub (JIGHUB_DATA_DIR): aquí viven los archivos de las versiones

	// Pool es para la papelera (papelera.go): copiar y borrar van en una transacción.
	Pool *pgxpool.Pool

	tags    [64]sync.Mutex // ver lockTag
	latest  sync.Mutex     // poner y quitar la marca de «la última»
	sources graftSources   // de dónde entró cada cambio de un tronco de versión (linea.go)
	mu      sync.Mutex
	active  map[uuid.UUID]bool // archivos en construcción en este proceso
	builds  sync.WaitGroup
	slots   chan struct{} // construcciones a la vez (SetMaxBuilds)
	now     func() time.Time
	// Storage aplica el tope de espacio del dueño a los adjuntos (internal/espacio).
	Storage Storage
	// OnPublish se llama con cada versión que se publica (también al crearla ya publicada). Nil no hace nada; los webhooks se enganchan aquí.
	OnPublish func(ctx context.Context, p store.Project, rel Release)
	// OnWithdraw se llama cuando una versión publicada se retira (restored false) o se vuelve a ofrecer; by es quien lo hizo.
	OnWithdraw func(ctx context.Context, p store.Project, rel Release, by string, restored bool)
	// OnEdit se llama cuando cambia el título, las notas, la marca de preliminar, los adjuntos o la marca de «la última» de una
	// versión ya publicada; changed dice cuáles («title», «notes», «prerelease», «assets», «latest»).
	OnEdit func(ctx context.Context, p store.Project, rel Release, by string, changed []string)
}

// New crea el servicio. dir es la carpeta de datos donde se guardan los archivos descargables.
func New(q store.Querier, jig Jig, tr *trunks.Service, ls *labels.Service, dir string) *Service {
	return &Service{Storage: unlimited{}, q: q, jig: jig, trunks: tr, labels: ls, dir: dir, active: map[uuid.UUID]bool{}, slots: make(chan struct{}, 1), now: time.Now}
}

// lockTag deja de una en una las operaciones sobre una versión (crear, publicar, editar, borrar, y guardar o quitar un adjunto): comprueban y después
// escriben, con jig o el disco en medio. Devuelve la función que suelta. Los candados son un número fijo: dos versiones distintas
// pueden esperarse, pero no crecen en memoria.
func (s *Service) lockTag(projectID uuid.UUID, tag string) func() {
	h := fnv.New32a()
	_, _ = h.Write(projectID[:])
	_, _ = h.Write([]byte(strings.ToLower(tag)))
	m := &s.tags[h.Sum32()%uint32(len(s.tags))]
	m.Lock()
	return m.Unlock
}

// Error es un fallo con un texto para la persona.
type Error struct {
	Msg       string
	Forbidden bool // la cuenta no puede: un nombre protegido (trunks.GuardName)
}

func (e *Error) Error() string { return e.Msg }

func fail(format string, a ...any) error { return &Error{Msg: fmt.Sprintf(format, a...)} }

// bad es fail de un dato que no vale: d dice cuál y qué se admite (`error.details` en la API).
func bad(d campoerr.Dato, format string, a ...any) error { return campoerr.Con(fail(format, a...), d) }

var (
	badTag   = campoerr.Dato{Field: "tag", Expected: "una etiqueta libre, válida como nombre de marcador"} // idioma: no (detalle de la API)
	badTitle = campoerr.Dato{Field: "title", Min: 1, Max: 200}
)

// IsUserError dice si el fallo es de los que se muestran tal cual.
func IsUserError(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

// IsForbidden dice si el fallo es que la cuenta no tiene permiso.
func IsForbidden(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Forbidden
}

// tagError es un fallo del marcador de una versión, con su texto para la persona.
func tagError(err error) error {
	var te *trunks.Error
	said := &Error{Msg: err.Error(), Forbidden: errors.As(err, &te) && te.Code == "Forbidden"}
	return textos.EntregaFCon(said, func(ctx context.Context) string { return textos.EntregaAMensaje(ctx, err) })
}

// ---------- resumen de cambios ----------

// Item es un cambio incluido en la versión.
type Item struct {
	Tx uint64 `json:"tx"`
	// Trunk es el tronco de Tx cuando el cambio solo existe allí; vacío: Tx es un @N de principal.
	Trunk    string   `json:"trunk,omitempty"`
	Motive   string   `json:"motive"`
	Agent    string   `json:"agent"`
	Human    string   `json:"human,omitempty"`
	Labels   []string `json:"labels,omitempty"`
	Reverted bool     `json:"reverted,omitempty"`
	// UndoneBy es el @N que lo dejó sin efecto dentro del rango (solo en Summary.Undone); UndoneByTrunk, su tronco si no es principal.
	UndoneBy      uint64 `json:"undone_by,omitempty"`
	UndoneByTrunk string `json:"undone_by_trunk,omitempty"`
	// Declared: subido con jig desde otro jig; agente, motivo y At son los del origen y aquí no se comprobó nada.
	Declared bool       `json:"declared,omitempty"`
	At       *time.Time `json:"at,omitempty"` // solo de lo declarado
}

func (it *Item) declare(r store.TrunkIndex) {
	if !r.DeclaredAt.Valid {
		return
	}
	it.Declared = true
	if r.LandedAt.Valid {
		t := r.LandedAt.Time
		it.At = &t
	}
}

// TaskGroup son los cambios de una misma tarea.
type TaskGroup struct {
	Task  string `json:"task"` // vacío: cambios sin tarea declarada
	Items []Item `json:"items"`
}

// LabelCount cuenta los cambios con una etiqueta.
type LabelCount struct {
	Name  string `json:"name"`
	Color string `json:"color"`
	Count int    `json:"count"`
}

// Contributor es un agente o una persona que entró cambios.
type Contributor struct {
	Name    string `json:"name"`
	Changes int    `json:"changes"`
}

// Summary es el resumen generado de lo que entró entre la versión anterior (excluida) y esta (incluida).
type Summary struct {
	FromTx    uint64        `json:"from_tx"`
	ToTx      uint64        `json:"to_tx"`
	Total     int           `json:"total"`
	Reverted  int           `json:"reverted"`
	Truncated bool          `json:"truncated,omitempty"`
	Tasks     []TaskGroup   `json:"tasks"`
	Labels    []LabelCount  `json:"labels"`
	Agents    []Contributor `json:"agents"`
	People    []Contributor `json:"people"`
	// Undone son los cambios del rango deshechos dentro de él: no están en la versión y no cuentan en Total.
	Undone []Item `json:"undone,omitempty"`
}

// Summarize arma el resumen de los cambios (from, to] de principal. Excluye las reversiones, las propuestas de deshacer y los
// imports; lo subido con jig cuenta, marcado como declarado. Lo deshecho dentro del rango va en `Undone`; en `Reverted` se cuenta lo revertido después del corte. Los cambios sin
// tarea van al final.
func (s *Service) Summarize(ctx context.Context, p store.Project, cp conv.Project, from, to uint64) (Summary, error) {
	return s.summarize(ctx, p, cp, span{segments: []segment{{trunk: trunks.Principal, from: from, to: to}}}, from, to)
}

// summarize es Summarize de cualquier línea; from y to son los que se apuntan en el resumen.
func (s *Service) summarize(ctx context.Context, p store.Project, cp conv.Project, sp span, from, to uint64) (Summary, error) {
	sum := Summary{FromTx: from, ToTx: to, Tasks: []TaskGroup{}, Labels: []LabelCount{}, Agents: []Contributor{}, People: []Contributor{}}
	c, err := s.gather(ctx, p, sp)
	if err != nil {
		return sum, err
	}
	sum.Truncated = c.truncated
	undo, err := s.undoingOf(ctx, p, c)
	if err != nil {
		return sum, err
	}
	reverted := map[int64]bool{}
	if len(sp.segments) == 1 && sp.segments[0].trunk == trunks.Principal {
		// En principal cuenta también lo revertido después del corte.
		if seg := sp.segments[0]; seg.to > seg.from {
			f, t := int64(seg.from), int64(seg.to)
			rev, err := s.q.RevertedInRange(ctx, store.RevertedInRangeParams{ProjectID: p.ID, OfTx: &f, OfTx_2: &t})
			if err != nil {
				return sum, err
			}
			for _, r := range rev {
				if r != nil && len(undo.killers[*r]) == 0 { // lo de dentro del rango lo dice undo
					reverted[*r] = true
				}
			}
		}
	}
	var keys []string
	var lands []store.TrunkIndex
	for i := len(c.rows) - 1; i >= 0; i-- { // del más viejo al más nuevo
		r := c.rows[i]
		if r.Kind != "land" {
			continue
		}
		// Deshacer algo del mismo rango no es una novedad; deshacer algo que ya había salido, sí.
		if of, is := undo.of[r.Tx]; is && !c.shipped[of] {
			continue
		}
		if by, dead := undo.deadBy(r.Tx); dead {
			if len(sum.Undone) < MaxItems {
				it := Item{Tx: uint64(r.Tx), Motive: r.Motive, Agent: r.Agent, UndoneBy: uint64(by)}
				if ref, mine := c.own[r.Tx]; mine {
					it.Tx, it.Trunk = ref.tx, ref.trunk
				}
				if ref, mine := c.own[by]; mine {
					it.UndoneBy, it.UndoneByTrunk = ref.tx, ref.trunk
				}
				if r.Human != nil {
					it.Human = *r.Human
				}
				it.declare(r)
				sum.Undone = append(sum.Undone, it)
			}
			continue
		}
		sum.Total++
		if reverted[r.Tx] {
			sum.Reverted++
		}
		if len(lands) < MaxItems {
			lands = append(lands, r)
			keys = append(keys, strconv.FormatInt(r.Tx, 10))
		} else {
			sum.Truncated = true
		}
	}
	lbl := map[string][]labels.Label{}
	if s.labels != nil {
		if lbl, err = s.labels.ForSubjects(ctx, cp, "land", keys); err != nil {
			return sum, err
		}
	}
	byTask := map[string]*TaskGroup{}
	var order []string
	agents, people := map[string]int{}, map[string]int{}
	labelN := map[string]*LabelCount{}
	for _, r := range lands {
		it := Item{Tx: uint64(r.Tx), Motive: r.Motive, Agent: r.Agent, Reverted: reverted[r.Tx]}
		if ref, mine := c.own[r.Tx]; mine {
			it.Tx, it.Trunk = ref.tx, ref.trunk
		}
		if r.Human != nil {
			it.Human = *r.Human
		}
		it.declare(r)
		for _, l := range lbl[strconv.FormatInt(r.Tx, 10)] {
			it.Labels = append(it.Labels, l.Name)
			c := labelN[l.Name]
			if c == nil {
				c = &LabelCount{Name: l.Name, Color: l.Color}
				labelN[l.Name] = c
			}
			c.Count++
		}
		g := byTask[r.Task]
		if g == nil {
			g = &TaskGroup{Task: r.Task}
			byTask[r.Task] = g
			order = append(order, r.Task)
		}
		g.Items = append(g.Items, it)
		agents[r.Agent]++
		if it.Human != "" {
			people[it.Human]++
		}
	}
	for _, t := range order {
		sum.Tasks = append(sum.Tasks, *byTask[t])
	}
	// Las tareas con más cambios primero; los sueltos (sin tarea) al final.
	sort.SliceStable(sum.Tasks, func(i, j int) bool {
		a, b := sum.Tasks[i], sum.Tasks[j]
		if (a.Task == "") != (b.Task == "") {
			return b.Task == ""
		}
		return len(a.Items) > len(b.Items)
	})
	for _, c := range labelN {
		sum.Labels = append(sum.Labels, *c)
	}
	sort.Slice(sum.Labels, func(i, j int) bool {
		if sum.Labels[i].Count != sum.Labels[j].Count {
			return sum.Labels[i].Count > sum.Labels[j].Count
		}
		return strings.ToLower(sum.Labels[i].Name) < strings.ToLower(sum.Labels[j].Name)
	})
	contribs := func(m map[string]int) []Contributor {
		out := make([]Contributor, 0, len(m))
		for n, c := range m {
			out = append(out, Contributor{Name: n, Changes: c})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Changes != out[j].Changes {
				return out[i].Changes > out[j].Changes
			}
			return out[i].Name < out[j].Name
		})
		return out
	}
	sum.Agents, sum.People = contribs(agents), contribs(people)
	return sum, nil
}

// ---------- versiones ----------

// reservedTags son etiquetas que chocan con direcciones fijas (/versiones/nueva, /versiones/ultima, /releases/latest).
var reservedTags = map[string]bool{"nueva": true, "ultima": true, "latest": true}

// Release es una versión.
type Release struct {
	ID    uuid.UUID
	Tag   string
	Tx    uint64 // @N de su tronco
	Trunk string
	// BaseTx es el @N de principal del que nace la línea de un tronco de versión; 0 en las de principal.
	BaseTx     uint64
	PrevTag    string
	PrevTx     uint64
	PrevTrunk  string // el tronco del @N de PrevTx
	Title      string
	NotesMD    string
	Summary    Summary
	Draft      bool
	Prerelease bool
	CreatedBy  string
	CreatedAt  time.Time
	Published  time.Time
	// MarkedLatest: alguien la marcó como «la última» (solo al leer una entera).
	MarkedLatest bool
	// PublishAt es cuándo se publica sola este borrador (cero: sin programar) y PublishError, por qué no salió la última vez
	// (programar.go). Solo al leer una entera.
	PublishAt    time.Time
	PublishError string
	// CloseMilestone: al publicarse sola cierra el hito que se llama como la etiqueta.
	CloseMilestone bool
	// Withdrawn es cuándo se retiró (cero: no lo está) y WithdrawnReason, por qué (retirar.go).
	Withdrawn       time.Time
	WithdrawnReason string
}

// Asset es un archivo descargable.
type Asset struct {
	ID      uuid.UUID
	Format  string
	Name    string
	State   string // pending | ready | failed
	Size    int64
	SHA256  string
	Error   string
	BuiltAt time.Time

	Downloads int64 // descargas completas contadas
}

func fromRow(r store.Release) Release {
	rel := Release{
		ID: r.ID, Tag: r.Tag, Tx: uint64(r.Tx), Trunk: r.Trunk, BaseTx: uint64(r.BaseTx), PrevTag: r.PrevTag, PrevTx: uint64(r.PrevTx), PrevTrunk: r.PrevTrunk, Title: r.Title, NotesMD: r.NotesMd,
		Draft: r.State == "draft", Prerelease: r.Prerelease, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.Time, Published: r.PublishedAt.Time,
		MarkedLatest: r.LatestMarkedAt.Valid, Withdrawn: r.WithdrawnAt.Time, WithdrawnReason: r.WithdrawnReason,
	}
	_ = json.Unmarshal(r.Summary, &rel.Summary)
	if rel.Draft {
		rel.PublishAt, rel.PublishError = r.PublishAt.Time, r.PublishError
		rel.CloseMilestone = r.PublishAt.Valid && r.PublishCloseMilestone
	}
	return rel
}

// ErrNotFound dice que la versión no existe.
var ErrNotFound = idioma.NuevoError(textos.EntregaCVersionNoEncontrada)

// List devuelve las versiones del proyecto, las más nuevas primero. Los borradores solo con drafts = true.
func (s *Service) List(ctx context.Context, projectID uuid.UUID, drafts bool) ([]Release, error) {
	rows, err := s.q.ListReleases(ctx, store.ListReleasesParams{ProjectID: projectID, Column2: drafts})
	if err != nil {
		return nil, err
	}
	out := make([]Release, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromRow(r))
	}
	return out, nil
}

// Heads es List sin las notas ni el resumen (NotesMD y Summary van vacíos): para quien no los enseña, no se traen.
func (s *Service) Heads(ctx context.Context, projectID uuid.UUID, drafts bool) ([]Release, error) {
	rows, err := s.q.ListReleaseHeads(ctx, store.ListReleaseHeadsParams{ProjectID: projectID, Column2: drafts})
	if err != nil {
		return nil, err
	}
	out := make([]Release, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromHead(r))
	}
	return out, nil
}

// HeadsAfter son hasta n de Heads, las que siguen a after (nil: las primeras), leídas solo esas de la base.
func (s *Service) HeadsAfter(ctx context.Context, projectID uuid.UUID, drafts bool, after *Release, n int) ([]Release, error) {
	arg := store.ListReleaseHeadsAfterParams{ProjectID: projectID, Drafts: drafts, N: int32(n)}
	if after != nil {
		at := after.Published
		if at.IsZero() { // un borrador se ordena por cuándo se creó
			at = after.CreatedAt
		}
		arg.AfterID, arg.AfterTx, arg.AfterAt = after.ID, int64(after.Tx), pgtype.Timestamptz{Time: at, Valid: true}
	}
	rows, err := s.q.ListReleaseHeadsAfter(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]Release, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromHead(store.ListReleaseHeadsRow(r)))
	}
	return out, nil
}

func fromHead(r store.ListReleaseHeadsRow) Release {
	return Release{
		ID: r.ID, Tag: r.Tag, Tx: uint64(r.Tx), Trunk: r.Trunk, BaseTx: uint64(r.BaseTx), PrevTag: r.PrevTag, PrevTx: uint64(r.PrevTx), PrevTrunk: r.PrevTrunk, Title: r.Title,
		Draft: r.State == "draft", Prerelease: r.Prerelease, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.Time, Published: r.PublishedAt.Time,
		Withdrawn: r.WithdrawnAt.Time, WithdrawnReason: r.WithdrawnReason,
	}
}

// Listed es una fila de la lista por páginas: como en Heads, sin las notas ni el resumen, y de este solo las cuentas.
type Listed struct {
	Release
	Changes, Tasks int
}

// Page son las n versiones que siguen a las skip primeras, las más nuevas primero (con oldest, las más antiguas).
func (s *Service) Page(ctx context.Context, projectID uuid.UUID, drafts, oldest bool, skip, n int) ([]Listed, error) {
	rows, err := s.q.ListReleasesPage(ctx, store.ListReleasesPageParams{ProjectID: projectID, Drafts: drafts, Oldest: oldest, Skip: int32(skip), N: int32(n)})
	if err != nil {
		return nil, err
	}
	out := make([]Listed, 0, len(rows))
	for _, r := range rows {
		out = append(out, Listed{Changes: int(r.Changes), Tasks: int(r.Tasks), Release: Release{
			ID: r.ID, Tag: r.Tag, Tx: uint64(r.Tx), Trunk: r.Trunk, BaseTx: uint64(r.BaseTx), PrevTag: r.PrevTag, PrevTx: uint64(r.PrevTx), PrevTrunk: r.PrevTrunk, Title: r.Title,
			Draft: r.State == "draft", Prerelease: r.Prerelease, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.Time, Published: r.PublishedAt.Time,
			Withdrawn: r.WithdrawnAt.Time, WithdrawnReason: r.WithdrawnReason,
		}})
	}
	return out, nil
}

// Newest son las n versiones publicadas más nuevas, con sus notas y su resumen.
func (s *Service) Newest(ctx context.Context, projectID uuid.UUID, n int) ([]Release, error) {
	rows, err := s.q.ListReleasesNewest(ctx, store.ListReleasesNewestParams{ProjectID: projectID, N: int32(n)})
	if err != nil {
		return nil, err
	}
	out := make([]Release, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromRow(r))
	}
	return out, nil
}

// Get lee una versión por su etiqueta.
func (s *Service) Get(ctx context.Context, projectID uuid.UUID, tag string) (Release, error) {
	r, err := s.q.GetRelease(ctx, store.GetReleaseParams{ProjectID: projectID, Lower: tag})
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	return fromRow(r), nil
}

// Assets lista los archivos descargables de una versión.
func (s *Service) Assets(ctx context.Context, relID uuid.UUID) ([]Asset, error) {
	var rows []store.ReleaseAsset
	var counts map[string]int64
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { rows, err = s.q.ListReleaseAssets(ctx, relID); return },
		func(ctx context.Context) error { counts = s.DownloadCounts(ctx, relID); return nil },
	); err != nil {
		return nil, err
	}
	out := make([]Asset, 0, len(rows))
	for _, a := range rows {
		out = append(out, assetFromRow(a, counts[a.Name]))
	}
	return out, nil
}

func assetFromRow(a store.ReleaseAsset, downloads int64) Asset {
	return Asset{ID: a.ID, Format: a.Format, Name: a.Name, State: a.State, Size: a.Size, SHA256: a.Sha256, Error: a.Error, BuiltAt: a.BuiltAt.Time, Downloads: downloads}
}

// FilesOf es Assets y Attachments de varias versiones a la vez, para una lista: las mismas consultas sean cuantas sean. Con
// error, los mapas traen lo que sí se pudo leer.
func (s *Service) FilesOf(ctx context.Context, relIDs []uuid.UUID) (map[uuid.UUID][]Asset, map[uuid.UUID][]Attachment, error) {
	assets, attached := map[uuid.UUID][]Asset{}, map[uuid.UUID][]Attachment{}
	if len(relIDs) == 0 {
		return assets, attached, nil
	}
	rows, assetsErr := s.q.ListAssetsOfReleases(ctx, relIDs)
	var countsErr error
	if assetsErr == nil {
		type file struct {
			rel  uuid.UUID
			name string
		}
		counts := map[file]int64{}
		n, err := s.q.DownloadCountsOfReleases(ctx, relIDs)
		countsErr = err
		for _, r := range n {
			counts[file{r.ReleaseID, r.Name}] = r.Count
		}
		for _, a := range rows {
			assets[a.ReleaseID] = append(assets[a.ReleaseID], assetFromRow(a, counts[file{a.ReleaseID, a.Name}]))
		}
	}
	att, attErr := s.q.ListAttachmentsOfReleases(ctx, relIDs)
	for _, r := range att {
		attached[r.ReleaseID] = append(attached[r.ReleaseID], s.attachmentFromRow(r.ID, r.Name, r.Mime, r.Size, r.Sha256, r.UploadedBy, r.UploadedAt.Time, r.Downloads))
	}
	err := errors.Join(assetsErr, countsErr, attErr)
	if err != nil {
		slog.ErrorContext(ctx, "versiones: no se pudieron leer los archivos de la lista", "error", err)
	}
	return assets, attached, err
}

// Input es lo que pide crear una versión.
type Input struct {
	Tag        string
	Title      string
	Notes      string
	Tx         uint64 // 0 = la punta
	Trunk      string // el tronco de Tx; vacío: principal
	Prerelease bool
	Publish    bool
	// Latest la deja marcada como «la última» aunque haya una con un número mayor (latest.go). Pide Publish.
	Latest bool
	// Imported marca una versión que ya existía en otro sistema (internal/migrate): se guarda con sus fechas de origen
	// (CreatedAt, PublishedAt; cero = ahora) y no dispara los webhooks de «versión publicada», porque no es una versión nueva.
	Imported    bool
	CreatedAt   time.Time
	PublishedAt time.Time
}

// Create crea una versión (borrador o publicada) apuntando a @tx de principal o de un tronco de versión. Al publicar crea su
// marcador fijo en ese tronco. tip es la punta de principal.
func (s *Service) Create(ctx context.Context, p store.Project, cp conv.Project, who trunks.Actor, tip uint64, in Input) (Release, error) {
	tag := strings.TrimSpace(in.Tag)
	if err := trunks.ValidMarkerName(tag); err != nil {
		// «1.0.0» es lo que se suele escribir: se dice cómo, no solo la regla.
		if tag != "" && tag[0] >= '0' && tag[0] <= '9' && trunks.ValidMarkerName("v"+tag) == nil {
			return Release{}, badEntregaA(badTag, func(ctx context.Context) string { return textos.EntregaCEtiquetaConLetra.T(ctx, tag) })
		}
		return Release{}, badEntregaA(badTag, func(ctx context.Context) string { return textos.EntregaAMensaje(ctx, err) })
	}
	if reservedTags[tag] {
		return Release{}, badEntregaA(badTag, func(ctx context.Context) string { return textos.EntregaCEtiquetaDeJighub.T(ctx, tag) })
	}
	if ReservedTags[tag] {
		return Release{}, badEntregaA(badTag, func(ctx context.Context) string { return textos.EntregaCEtiquetaDeVersiones.T(ctx, tag) })
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = tag
	}
	if len([]rune(title)) > 200 {
		return Release{}, badEntregaA(badTitle, textos.EntregaCTituloLargo.T)
	}
	if len(in.Notes) > MaxNotes {
		return Release{}, badEntregaA(campoerr.Dato{Field: "notes", Max: MaxNotes}, textos.EntregaCNotasLargas.T)
	}
	if in.Latest && (!in.Publish || in.Prerelease) {
		return Release{}, badEntregaA(campoerr.Dato{Field: "latest", Expected: "solo con publish y sin prerelease"}, textos.EntregaCSoloPublicadaEsUltima.T) // idioma: no (detalle de la API)
	}
	l, err := s.lineOf(ctx, p, in.Trunk, in.Tx, tip, true)
	if err != nil {
		return Release{}, err
	}
	trunk, tx := l[0].trunk, l[0].upper
	// Sin esto, dos altas de la misma etiqueta a la vez dejan el marcador fijo en el @N de una y la versión con el de la otra.
	defer s.lockTag(p.ID, tag)()
	if _, err := s.q.GetRelease(ctx, store.GetReleaseParams{ProjectID: p.ID, Lower: tag}); err == nil {
		return Release{}, badEntregaA(badTag, func(ctx context.Context) string { return textos.EntregaCYaHayVersion.T(ctx, tag) })
	}
	if n, err := s.q.CountReleases(ctx, p.ID); err != nil {
		return Release{}, err
	} else if n >= MaxPerProject {
		return Release{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaCTopeDeVersiones.T(ctx, MaxPerProject) })
	}
	prev, err := s.previous(ctx, p, l)
	if err != nil {
		return Release{}, err
	}
	sp, ok := spanFrom(l, prev)
	if !ok { // la anterior no está en esta línea: se cuenta entera
		prev = nil
		sp, _ = spanFrom(l, nil)
	}
	var prevTag string
	var prevTx uint64
	prevTrunk := trunks.Principal
	if prev != nil {
		prevTag, prevTx, prevTrunk = prev.Tag, prev.Tx, TrunkName(prev.Trunk)
	}
	sum, err := s.summarize(ctx, p, cp, sp, prevTx, tx)
	if err != nil {
		return Release{}, err
	}
	raw, _ := json.Marshal(sum)
	state := "draft"
	if in.Imported {
		ctx = trunks.Quiet(ctx) // el marcador de algo que ya existía no se anuncia
	}
	if in.Publish {
		state = "published"
		// Con el marcador puesto, la versión se guarda aunque la petición se corte: si no, la etiqueta queda gastada.
		var cancel context.CancelFunc
		ctx, cancel = jigd.Uncut(ctx)
		defer cancel()
		if err := s.guardWithdrawn(ctx, p, who, trunk, tx); err != nil {
			return Release{}, err
		}
		if err := s.fixTag(ctx, p, who, trunk, tag, tx); err != nil {
			return Release{}, err
		}
	}
	row, err := s.q.InsertRelease(ctx, store.InsertReleaseParams{
		ProjectID: p.ID, Trunk: trunk, Tag: tag, Tx: int64(tx), BaseTx: int64(l.base()), PrevTag: prevTag, PrevTx: int64(prevTx), PrevTrunk: prevTrunk, Title: title, NotesMd: in.Notes, Summary: raw,
		State: state, Prerelease: in.Prerelease, CreatedBy: who.Name, CreatedByID: who.ID,
	})
	if err != nil {
		return Release{}, err
	}
	if in.Imported && !in.CreatedAt.IsZero() {
		pub := in.PublishedAt
		if pub.IsZero() {
			pub = in.CreatedAt
		}
		if row, err = s.q.SetReleaseDates(ctx, store.SetReleaseDatesParams{ID: row.ID, CreatedAt: pgtype.Timestamptz{Time: in.CreatedAt, Valid: true},
			PublishedAt: pgtype.Timestamptz{Time: pub, Valid: state == "published"}}); err != nil {
			return Release{}, err
		}
	}
	rel := fromRow(row)
	if state == "published" && !in.Imported {
		rel = s.published(ctx, p, rel, in.Latest)
	}
	return rel, nil
}

// published ajusta «la última» de una versión que acaba de salir y avisa (OnPublish). Ya está guardada y con su marcador
// puesto: un fallo al mover la marca se anota y no se contesta como si no se hubiera publicado.
func (s *Service) published(ctx context.Context, p store.Project, rel Release, mark bool) Release {
	if err := s.settleLatest(ctx, p, rel, mark); err != nil {
		slog.ErrorContext(ctx, "versiones: publicada sin ajustar «la última»", "proyecto", p.Slug, "versión", rel.Tag, "error", err)
	} else {
		rel.MarkedLatest = mark
	}
	if s.OnPublish != nil {
		s.OnPublish(ctx, p, rel)
	}
	return rel
}

// Publish publica un borrador: crea el marcador fijo y vuelve a calcular el resumen con lo que haya entrado hasta su @N.
func (s *Service) Publish(ctx context.Context, p store.Project, cp conv.Project, who trunks.Actor, tag string) (Release, error) {
	defer s.lockTag(p.ID, tag)()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	if !rel.Draft {
		return Release{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaCYaPublicada.T(ctx, tag) })
	}
	return s.publish(ctx, p, cp, who, rel, nil)
}

// guardWithdrawn niega a un agente publicar otra versión en un @N que tiene una retirada: sería volver a ofrecerla.
func (s *Service) guardWithdrawn(ctx context.Context, p store.Project, who trunks.Actor, trunk string, tx uint64) error {
	if who.Kind != "agent" {
		return nil
	}
	tag, err := s.q.WithdrawnReleaseAt(ctx, store.WithdrawnReleaseAtParams{ProjectID: p.ID, Trunk: trunk, Tx: int64(tx)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	why := textos.EntregaAFrase(func(ctx context.Context) string { return textos.EntregaCRetiradaEnEseCambio.T(ctx, tx, tag) })
	return textos.EntregaFCon(&Error{Msg: why.ES(), Forbidden: true}, why)
}

// publish publica el borrador rel, con el candado de su etiqueta puesto. Con origin ya estaba publicado en otro sitio y no se
// avisa (importada.go).
func (s *Service) publish(ctx context.Context, p store.Project, cp conv.Project, who trunks.Actor, rel Release, origin *Origin) (Release, error) {
	l, err := s.lineOf(ctx, p, rel.Trunk, rel.Tx, rel.Tx, false)
	if err != nil {
		return Release{}, err
	}
	var prev *Release
	if rel.PrevTag != "" {
		x, err := s.Get(ctx, p.ID, rel.PrevTag)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Release{}, err
		}
		if err == nil {
			prev = &x
		}
	}
	sp, ok := spanFrom(l, prev)
	if !ok {
		sp, _ = spanFrom(l, nil)
	}
	sum, err := s.summarize(ctx, p, cp, sp, rel.PrevTx, rel.Tx)
	if err != nil {
		return Release{}, err
	}
	if err := s.guardWithdrawn(ctx, p, who, rel.Trunk, rel.Tx); err != nil {
		return Release{}, err
	}
	ctx, cancel := jigd.Uncut(ctx) // como al crearla ya publicada
	defer cancel()
	if err := s.fixTag(ctx, p, who, rel.Trunk, rel.Tag, rel.Tx); err != nil {
		return Release{}, err
	}
	raw, _ := json.Marshal(sum)
	row, err := s.q.PublishRelease(ctx, store.PublishReleaseParams{ID: rel.ID, Summary: raw})
	if err != nil {
		return Release{}, err
	}
	out := fromRow(row)
	if origin != nil {
		return s.settleOrigin(ctx, p, out, *origin)
	}
	return s.published(ctx, p, out, false), nil
}

// ErrNoTrunks: el marcador de una versión lo pone y lo protege el servicio de troncos; sin él no se publica, no se cambia lo
// publicado ni se borra un borrador. Es un montaje incompleto, no algo que la persona pueda arreglar.
var ErrNoTrunks = errors.New("versiones: falta el servicio de troncos") // idioma: no (error de montaje, no de la persona)

// fixTag pone el marcador fijo de una versión que se publica, en el tronco del que sale.
func (s *Service) fixTag(ctx context.Context, p store.Project, who trunks.Actor, trunk, tag string, tx uint64) error {
	if s.trunks == nil {
		return ErrNoTrunks
	}
	trunk = TrunkName(trunk)
	if trunk != trunks.Principal {
		// Cada tronco tiene sus marcadores: sin esto la etiqueta nombraría dos cosas distintas.
		ms, err := s.trunks.Markers(jigd.WithTrunk(ctx, ""), p, trunks.PrincipalState{})
		if err != nil {
			return err
		}
		for _, m := range ms {
			if strings.EqualFold(m.Name, tag) {
				if err := s.guardName(ctx, p, who, tag); err != nil {
					return err
				}
				return badEntregaA(badTag, func(ctx context.Context) string { return textos.EntregaCMarcadorDePrincipal.T(ctx, m.Name, m.Tx) })
			}
		}
	}
	err := s.trunks.EnsureFixedTag(jigd.WithTrunk(ctx, trunk), p, who, tag, tx, "Versión "+tag) // idioma: no (se guarda con el marcador)
	// Solo lo que el marcador rechaza es de la persona: un fallo al leerlo o al ponerlo no quita una publicación programada.
	if trunks.IsUserError(err) {
		return tagError(err)
	}
	return err
}

// guardName es trunks.GuardName con el rechazo dicho como lo dice este paquete.
func (s *Service) guardName(ctx context.Context, p store.Project, who trunks.Actor, tag string) error {
	if s.trunks == nil {
		return ErrNoTrunks
	}
	err := s.trunks.GuardName(ctx, p, who, tag)
	if trunks.IsUserError(err) {
		return tagError(err)
	}
	return err
}

// guardPublished es trunks.GuardName para lo que cambia una versión ya publicada (título, notas, preliminar y adjuntos): con un
// nombre protegido, solo quien mantiene. El borrador sigue pidiendo solo permiso de land. Se llama con lockTag puesto y la versión
// recién leída, para que no se publique entre la comprobación y la escritura.
func (s *Service) guardPublished(ctx context.Context, p store.Project, who trunks.Actor, rel Release) error {
	if rel.Draft {
		return nil
	}
	return s.guardName(ctx, p, who, rel.Tag)
}

type seenKey struct{}

// WithSeen ata a Update el título y las notas que tenía delante quien edita: si ya son otros, devuelve conv.ErrStale y no
// escribe nada.
func WithSeen(ctx context.Context, title, notes string) context.Context {
	return context.WithValue(ctx, seenKey{}, [2]string{title, notes})
}

// Update cambia el título, las notas y si es preliminar; lo que venga en nil se queda como está. La etiqueta y el @N no cambian
// nunca: un marcador fijo no se mueve.
func (s *Service) Update(ctx context.Context, p store.Project, who trunks.Actor, tag string, title, notes *string, pre *bool) (Release, error) {
	defer s.lockTag(p.ID, tag)()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	if err := s.guardPublished(ctx, p, who, rel); err != nil {
		return Release{}, err
	}
	// Con el candado de la etiqueta puesto: otra edición no se cuela entre mirar y escribir.
	if seen, ok := ctx.Value(seenKey{}).([2]string); ok && seen != [2]string{rel.Title, rel.NotesMD} {
		return Release{}, conv.ErrStale
	}
	if title != nil {
		t := strings.TrimSpace(*title)
		if t == "" || len([]rune(t)) > 200 {
			return Release{}, badEntregaA(badTitle, textos.EntregaCTituloObligatorio.T)
		}
		title = &t
	}
	if notes != nil && len(*notes) > MaxNotes {
		return Release{}, badEntregaA(campoerr.Dato{Field: "notes", Max: MaxNotes}, textos.EntregaCNotasLargas.T)
	}
	var changed []string
	if title != nil && *title != rel.Title {
		changed = append(changed, "title")
	}
	if notes != nil && *notes != rel.NotesMD {
		changed = append(changed, "notes")
	}
	if pre != nil && *pre != rel.Prerelease {
		changed = append(changed, "prerelease")
	}
	row, err := s.q.UpdateRelease(ctx, store.UpdateReleaseParams{ID: rel.ID, Title: title, NotesMd: notes, Prerelease: pre})
	if errors.Is(err, pgx.ErrNoRows) { // el borrador se borró entretanto
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	if pre != nil && *pre && rel.MarkedLatest { // una preliminar no es «la última»
		lost, err := s.unmarkLatest(ctx, p, tag)
		if err != nil {
			return Release{}, err
		}
		if lost {
			changed = append(changed, "latest")
		}
		row.LatestMarkedAt = pgtype.Timestamptz{}
	}
	if !rel.Draft { // lo que era al leerla: publicar lleva el mismo candado
		s.edited(ctx, p, fromRow(row), who, changed...)
	}
	return fromRow(row), nil
}

// unmarkLatest quita la marca de «la última» si la versión tag todavía la tiene: publicar otra pudo moverla desde que se leyó.
func (s *Service) unmarkLatest(ctx context.Context, p store.Project, tag string) (bool, error) {
	s.latest.Lock()
	defer s.latest.Unlock()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil || !rel.MarkedLatest {
		return false, err
	}
	return true, s.q.ClearLatestMarks(ctx, p.ID)
}

// edited avisa (OnEdit) de un cambio en una versión publicada; de un borrador no se avisa.
func (s *Service) edited(ctx context.Context, p store.Project, rel Release, who trunks.Actor, changed ...string) {
	if !rel.Draft && len(changed) > 0 && s.OnEdit != nil {
		s.OnEdit(ctx, p, rel, who.Name, changed)
	}
}

// publishedStays es la negativa a borrar una publicada, con lo que sí se puede hacer.
var publishedStays = textos.EntregaCPublicadaNoSeBorra

// DeleteDraft borra un borrador (una versión publicada no se borra: su marcador es para siempre).
func (s *Service) DeleteDraft(ctx context.Context, p store.Project, who trunks.Actor, tag string) error {
	defer s.lockTag(p.ID, tag)() // no borra un borrador que se está publicando: su marcador quedaría suelto
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return err
	}
	// El borrador de un nombre protegido lo borra quien podría publicarlo.
	if err := s.guardName(ctx, p, who, rel.Tag); err != nil {
		return err
	}
	if who.Kind == "agent" && rel.Draft { // a la papelera, con sus adjuntos; los archivos se quedan
		use, err := s.q.ReleaseAttachmentsUsage(ctx, rel.ID)
		if err != nil {
			return err
		}
		what := papelera.What{Kind: papelera.ReleaseDraft, ID: rel.ID, Org: p.OrgID, Project: p.ID, Bytes: use.Used}
		return s.trash(ctx, who, what, func(ctx context.Context, q *store.Queries) error {
			n, err := q.DeleteDraftRelease(ctx, rel.ID)
			if err == nil && n == 0 {
				return failEntregaATexto(publishedStays)
			}
			return err
		})
	}
	n, err := s.q.DeleteDraftRelease(ctx, rel.ID)
	if err != nil {
		return err
	}
	if n == 0 {
		return failEntregaATexto(publishedStays)
	}
	_ = os.RemoveAll(filepath.Join(s.dir, "releases", p.ID.String(), rel.ID.String())) // adjuntos subidos al borrador
	return nil
}
