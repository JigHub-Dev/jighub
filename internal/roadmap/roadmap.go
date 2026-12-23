// Package roadmap es la hoja de ruta de un proyecto o de una organización (docs/diseno/HOJA-DE-RUTA.md): los hitos en el
// tiempo, con su avance y los vencidos, y lo que entró en cada versión, contado desde el tronco (@N).
//
// No guarda nada: se arma al leer con los hitos (internal/issues) y las versiones publicadas (internal/releases). Quien llama
// pasa solo los proyectos que quien mira puede leer; aquí no se decide ningún permiso.
package roadmap

import (
	"context"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Topes. Al cortar se dice en Truncated.
const (
	// MaxProjects es cuántos proyectos entran en la hoja de ruta de una organización.
	MaxProjects = 60
	// MaxVersions y MaxOrgVersions son cuántas versiones publicadas por proyecto, las más recientes.
	MaxVersions    = 12
	MaxOrgVersions = 5
	// MaxClosed es cuántos hitos cerrados por proyecto, los últimos en cerrarse.
	MaxClosed = 12
	// MaxTaskNames es cuántas tareas se nombran por versión.
	MaxTaskNames = 5
	// maxPaced es de cuántos hitos abiertos se calcula el ritmo (una consulta cada uno).
	maxPaced = 100
)

// RoadmapMilestone es un hito puesto en el tiempo.
type RoadmapMilestone struct {
	Org     string     `json:"org"`
	Project string     `json:"project"`
	ID      string     `json:"id"`
	Title   string     `json:"title"`
	DueOn   *string    `json:"due_on"` // AAAA-MM-DD
	State   string     `json:"state"`  // open | closed
	Open    int        `json:"open_issues"`
	Closed  int        `json:"closed_issues"`
	Percent int        `json:"percent"`
	Overdue bool       `json:"overdue"`
	Due     *time.Time `json:"-"`
	// ForecastOn (AAAA-MM-DD) es cuándo quedaría sin abiertas al ritmo de las últimas semanas; Late, que eso es después de
	// su fecha.
	ForecastOn *string    `json:"forecast_on,omitempty"`
	Late       bool       `json:"late"`
	Forecast   *time.Time `json:"-"`
	// ClosedAt es cuándo se cerró; vacío si está abierto.
	ClosedAt time.Time `json:"closed_at,omitzero"`
	// Version es la etiqueta de la versión publicada que se llama como el hito, si la hay.
	Version    string `json:"version,omitempty"`
	VersionURL string `json:"version_url,omitempty"`
	URL        string `json:"url"`
}

// RoadmapVersion es una versión publicada y lo que entró con ella.
type RoadmapVersion struct {
	Org         string    `json:"org"`
	Project     string    `json:"project"`
	Tag         string    `json:"tag"`
	Title       string    `json:"title"`
	Tx          uint64    `json:"tx"`
	PrevTag     string    `json:"prev_tag,omitempty"`
	PrevTx      uint64    `json:"prev_tx,omitempty"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Changes     int       `json:"changes"`
	Tasks       int       `json:"tasks"`
	// TaskNames son las primeras tareas que entraron (solo en la de un proyecto).
	TaskNames []string `json:"task_names,omitempty"`
	URL       string   `json:"url"`
}

// RoadmapPending es lo que ya está en el tronco y ninguna versión publicada lleva todavía.
type RoadmapPending struct {
	Org       string   `json:"org"`
	Project   string   `json:"project"`
	SinceTag  string   `json:"since_tag"`
	SinceTx   uint64   `json:"since_tx"`
	Changes   int      `json:"changes"`
	Tasks     int      `json:"tasks"`
	TaskNames []string `json:"task_names,omitempty"`
	URL       string   `json:"url"`
}

// RoadmapMonth es un mes de la línea de tiempo.
type RoadmapMonth struct {
	Month      string             `json:"month"` // AAAA-MM
	Milestones []RoadmapMilestone `json:"milestones"`
	Versions   []RoadmapVersion   `json:"versions"`
}

// Label es el mes en palabras: «enero de 2027».
func (m RoadmapMonth) Label() string {
	t, err := time.Parse("2006-01", m.Month)
	if err != nil {
		return m.Month
	}
	return monthNames[t.Month()-1] + " de " + t.Format("2006")
}

var monthNames = [...]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}

// Roadmap es la hoja de ruta: lo vencido, lo que viene por meses, lo que no tiene fecha, lo que está en camino sin versión y lo
// entregado, del mes más reciente al más antiguo.
type Roadmap struct {
	Overdue   []RoadmapMilestone `json:"overdue"`
	Upcoming  []RoadmapMonth     `json:"upcoming"`
	Undated   []RoadmapMilestone `json:"undated"`
	Pending   []RoadmapPending   `json:"pending"`
	Delivered []RoadmapMonth     `json:"delivered"`
	// Truncated dice que algo quedó fuera por los topes.
	Truncated bool `json:"truncated"`
}

// Empty dice que no hay nada que enseñar.
func (r Roadmap) Empty() bool {
	return len(r.Overdue)+len(r.Upcoming)+len(r.Undated)+len(r.Pending)+len(r.Delivered) == 0
}

// Project es lo leído de un proyecto, ya con sus direcciones.
type Project struct {
	Org, Slug string
	// Base es la dirección de la página del proyecto (ruta o URL completa), sin barra final.
	Base       string
	Milestones []issues.Milestone
	// Recent es cuántas issues de cada hito abierto se cerraron en los últimos issues.PaceDays.
	Recent    map[uuid.UUID]int
	Versions  []releases.Listed // publicadas, las más nuevas primero
	TaskNames map[string][]string
	Pending   *RoadmapPending
}

// Build coloca en el tiempo lo leído. now es el día de quien mira.
func Build(projects []Project, now time.Time) Roadmap {
	out := Roadmap{Overdue: []RoadmapMilestone{}, Upcoming: []RoadmapMonth{}, Undated: []RoadmapMilestone{}, Pending: []RoadmapPending{}, Delivered: []RoadmapMonth{}}
	upcoming, delivered := map[string]*RoadmapMonth{}, map[string]*RoadmapMonth{}
	month := func(in map[string]*RoadmapMonth, at time.Time) *RoadmapMonth {
		key := at.UTC().Format("2006-01")
		if in[key] == nil {
			in[key] = &RoadmapMonth{Month: key, Milestones: []RoadmapMilestone{}, Versions: []RoadmapVersion{}}
		}
		return in[key]
	}
	for _, p := range projects {
		versionURL := func(tag string) string { return p.Base + "/versiones/" + url.PathEscape(tag) }
		var closed []RoadmapMilestone
		for _, m := range p.Milestones {
			x := RoadmapMilestone{Org: p.Org, Project: p.Slug, ID: m.ID.String(), Title: m.Title, State: m.State, Open: m.Open, Closed: m.Closed,
				Percent: m.Percent(), Overdue: m.Overdue(now), Due: m.Due, URL: p.Base + "/hitos/" + m.ID.String()}
			if m.Due != nil {
				d := m.Due.Format(time.DateOnly)
				x.DueOn = &d
			}
			if m.ClosedAt != nil {
				x.ClosedAt = m.ClosedAt.UTC()
			}
			if m.State == "open" {
				if at := issues.Forecast(m.Open, p.Recent[m.ID], now); at != nil {
					on := at.Format(time.DateOnly)
					x.Forecast, x.ForecastOn = at, &on
					x.Late = m.Due != nil && at.After(*m.Due)
				}
			}
			for _, v := range p.Versions {
				if strings.EqualFold(v.Tag, m.Title) || strings.EqualFold(v.Title, m.Title) {
					x.Version, x.VersionURL = v.Tag, versionURL(v.Tag)
					break
				}
			}
			switch {
			case m.State == "closed":
				closed = append(closed, x)
			case x.Overdue:
				out.Overdue = append(out.Overdue, x)
			case m.Due == nil:
				out.Undated = append(out.Undated, x)
			default:
				mm := month(upcoming, *m.Due)
				mm.Milestones = append(mm.Milestones, x)
			}
		}
		slices.SortStableFunc(closed, func(a, b RoadmapMilestone) int { return closedOn(b).Compare(closedOn(a)) })
		if len(closed) > MaxClosed {
			closed, out.Truncated = closed[:MaxClosed], true
		}
		for _, x := range closed {
			// Un hito cerrado sin ninguna fecha (importado) no tiene dónde ir en el tiempo.
			if at := closedOn(x); !at.IsZero() {
				mm := month(delivered, at)
				mm.Milestones = append(mm.Milestones, x)
			}
		}
		for _, v := range p.Versions {
			mm := month(delivered, v.Published)
			mm.Versions = append(mm.Versions, RoadmapVersion{Org: p.Org, Project: p.Slug, Tag: v.Tag, Title: v.Title, Tx: v.Tx, PrevTag: v.PrevTag,
				PrevTx: v.PrevTx, Prerelease: v.Prerelease, PublishedAt: v.Published.UTC(), Changes: v.Changes, Tasks: v.Tasks,
				TaskNames: p.TaskNames[v.Tag], URL: versionURL(v.Tag)})
		}
		if p.Pending != nil && p.Pending.Changes > 0 {
			out.Pending = append(out.Pending, *p.Pending)
		}
	}
	byDue := func(a, b RoadmapMilestone) int {
		if a.Due != nil && b.Due != nil {
			return a.Due.Compare(*b.Due)
		}
		return 0
	}
	slices.SortStableFunc(out.Overdue, byDue)
	for _, k := range sortedKeys(upcoming) {
		slices.SortStableFunc(upcoming[k].Milestones, byDue)
		out.Upcoming = append(out.Upcoming, *upcoming[k])
	}
	keys := sortedKeys(delivered)
	slices.Reverse(keys)
	for _, k := range keys {
		slices.SortStableFunc(delivered[k].Versions, func(a, b RoadmapVersion) int { return b.PublishedAt.Compare(a.PublishedAt) })
		slices.SortStableFunc(delivered[k].Milestones, func(a, b RoadmapMilestone) int { return closedOn(b).Compare(closedOn(a)) })
		out.Delivered = append(out.Delivered, *delivered[k])
	}
	return out
}

// closedOn es el día en que un hito cerrado entra en la línea: cuando se cerró, o su vencimiento si no consta.
func closedOn(m RoadmapMilestone) time.Time {
	if !m.ClosedAt.IsZero() {
		return m.ClosedAt
	}
	if m.Due != nil {
		return *m.Due
	}
	return time.Time{}
}

func sortedKeys(in map[string]*RoadmapMonth) []string {
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Milestones es lo que la hoja de ruta lee de los hitos (*issues.Service).
type Milestones interface {
	Milestones(ctx context.Context, p conv.Project) ([]issues.Milestone, error)
	RecentlyClosed(ctx context.Context, projectID, id uuid.UUID, now time.Time) (int, error)
}

// Releases es lo que lee de las versiones (*releases.Service).
type Releases interface {
	Page(ctx context.Context, projectID uuid.UUID, drafts, oldest bool, skip, n int) ([]releases.Listed, error)
	Get(ctx context.Context, projectID uuid.UUID, tag string) (releases.Release, error)
	Latest(ctx context.Context, projectID uuid.UUID) (*releases.Release, error)
	SummaryBetween(ctx context.Context, p store.Project, cp conv.Project, from, to releases.Release) (releases.Summary, error)
}

// Source es de dónde se lee. Lo que sea nil no sale.
type Source struct {
	Milestones Milestones
	Releases   Releases
}

// Ref es un proyecto que quien mira puede leer, con la dirección de su página.
type Ref struct {
	Org     string
	Project store.Project
	Base    string
}

// Load lee y arma la hoja de ruta. detail (la de un proyecto) nombra las tareas de cada versión y dice lo que está en camino.
func Load(ctx context.Context, src Source, refs []Ref, detail bool, now time.Time) (Roadmap, error) {
	cut := false
	if len(refs) > MaxProjects {
		refs, cut = refs[:MaxProjects], true
	}
	versions := MaxOrgVersions
	if detail {
		versions = MaxVersions
	}
	list := make([]Project, 0, len(refs))
	paced := 0
	for _, ref := range refs {
		p := ref.Project
		cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: ref.Org, Slug: p.Slug}
		x := Project{Org: ref.Org, Slug: p.Slug, Base: ref.Base}
		if src.Milestones != nil && !p.IssuesOff { // sección apagada: ni se lee
			ms, err := src.Milestones.Milestones(ctx, cp)
			if err != nil {
				return Roadmap{}, err
			}
			x.Milestones = ms
			x.Recent = map[uuid.UUID]int{}
			for _, m := range ms {
				if m.State != "open" || m.Open == 0 || m.Closed == 0 || paced >= maxPaced {
					continue
				}
				paced++
				n, err := src.Milestones.RecentlyClosed(ctx, p.ID, m.ID, now)
				if err != nil {
					return Roadmap{}, err
				}
				x.Recent[m.ID] = n
			}
		}
		if src.Releases != nil {
			page, err := src.Releases.Page(ctx, p.ID, false, false, 0, versions+1)
			if err != nil {
				return Roadmap{}, err
			}
			page = slices.DeleteFunc(page, func(v releases.Listed) bool { return v.Draft })
			if len(page) > versions {
				page, cut = page[:versions], true
			}
			x.Versions = page
			if detail {
				if err := addDetail(ctx, src.Releases, p, cp, ref, &x); err != nil {
					return Roadmap{}, err
				}
			}
		}
		list = append(list, x)
	}
	out := Build(list, now)
	out.Truncated = out.Truncated || cut
	return out, nil
}

func addDetail(ctx context.Context, rels Releases, p store.Project, cp conv.Project, ref Ref, x *Project) error {
	x.TaskNames = map[string][]string{}
	for _, v := range x.Versions {
		full, err := rels.Get(ctx, p.ID, v.Tag)
		if err != nil {
			return err
		}
		x.TaskNames[v.Tag] = taskNames(full.Summary)
	}
	latest, err := rels.Latest(ctx, p.ID)
	// De una cortada en un tronco de versión, lo pendiente en principal es lo posterior al @N del que nació.
	if err != nil || latest == nil || latest.Position() == 0 {
		return err
	}
	since := latest.Position()
	// Con la versión entera y no con su @N: lo que ya se llevó a su tronco no está pendiente.
	sum, err := rels.SummaryBetween(ctx, p, cp, *latest, releases.Release{Trunk: trunks.Principal, Tx: math.MaxInt64})
	if err != nil {
		return err
	}
	x.Pending = &RoadmapPending{Org: ref.Org, Project: p.Slug, SinceTag: latest.Tag, SinceTx: since, Changes: sum.Total,
		Tasks: namedTasks(sum), TaskNames: taskNames(sum), URL: ref.Base + "/tronco"}
	return nil
}

// taskNames son las primeras tareas con nombre de un resumen.
func taskNames(s releases.Summary) []string {
	var out []string
	for _, g := range s.Tasks {
		if g.Task != "" && len(out) < MaxTaskNames {
			out = append(out, g.Task)
		}
	}
	return out
}

func namedTasks(s releases.Summary) int {
	n := 0
	for _, g := range s.Tasks {
		if g.Task != "" {
			n++
		}
	}
	return n
}
