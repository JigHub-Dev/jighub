package roadmap

// Hitos de organización (docs/diseno/HITOS-DE-ORGANIZACION.md): los hitos de sus proyectos que se llaman igual se ven como uno,
// con el avance sumado, y se crean, cambian, cierran o reabren en varios a la vez. No guardan nada propio: cada hito sigue
// siendo de su proyecto. Aquí no se decide ningún permiso: quien llama pasa al leer los proyectos que quien mira puede leer, y
// al escribir solo aquellos en los que puede tocar hitos.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
)

// OrgMilestoneProject es el hito de ese nombre en un proyecto.
type OrgMilestoneProject struct {
	Project string  `json:"project"`
	ID      string  `json:"id"`
	State   string  `json:"state"`
	DueOn   *string `json:"due_on"` // AAAA-MM-DD
	Open    int     `json:"open_issues"`
	Closed  int     `json:"closed_issues"`
	Percent int     `json:"percent"`
	Overdue bool    `json:"overdue"`
	URL     string  `json:"url"`
}

// OrgMilestone junta los hitos con el mismo título (sin distinguir mayúsculas). Está abierto si lo está en algún proyecto.
type OrgMilestone struct {
	Title string `json:"title"`
	State string `json:"state"` // open | closed
	// DueOn es la primera fecha de los abiertos (si está cerrado, de todos); DueDiffers, que no todos dicen la misma.
	DueOn      *string               `json:"due_on"`
	DueDiffers bool                  `json:"due_differs"`
	Open       int                   `json:"open_issues"`
	Closed     int                   `json:"closed_issues"`
	Percent    int                   `json:"percent"`
	Overdue    bool                  `json:"overdue"`
	Projects   []OrgMilestoneProject `json:"projects"`
}

// OrgMilestoneList es la lista de una organización.
type OrgMilestoneList struct {
	Milestones []OrgMilestone `json:"milestones"`
	// Truncated dice que quedaron proyectos fuera (MaxProjects).
	Truncated bool `json:"truncated"`
}

// MilestoneLister es lo que hace falta para leerlos (*issues.Service).
type MilestoneLister interface {
	Milestones(ctx context.Context, p conv.Project) ([]issues.Milestone, error)
}

// OrgMilestones lee los hitos de los proyectos de refs y los junta por título. state: open, closed o «» (todos).
func OrgMilestones(ctx context.Context, src MilestoneLister, refs []Ref, state string, now time.Time) (OrgMilestoneList, error) {
	out := OrgMilestoneList{Milestones: []OrgMilestone{}}
	if src == nil {
		return out, nil
	}
	if len(refs) > MaxProjects {
		refs, out.Truncated = refs[:MaxProjects], true
	}
	list := make([]Project, 0, len(refs))
	for _, ref := range refs {
		p := ref.Project
		if p.IssuesOff {
			continue
		}
		ms, err := src.Milestones(ctx, conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: ref.Org, Slug: p.Slug})
		if err != nil {
			return out, err
		}
		list = append(list, Project{Org: ref.Org, Slug: p.Slug, Base: ref.Base, Milestones: ms})
	}
	out.Milestones = GroupMilestones(list, state, now)
	return out, nil
}

// GroupMilestones junta por título lo leído. Van primero los abiertos, por fecha (sin fecha al final) y título; después los
// cerrados, los de fecha más reciente primero.
func GroupMilestones(projects []Project, state string, now time.Time) []OrgMilestone {
	groups := map[string]*OrgMilestone{}
	var keys []string
	for _, p := range projects {
		for _, m := range p.Milestones {
			key := strings.ToLower(m.Title)
			g := groups[key]
			if g == nil {
				g = &OrgMilestone{Title: m.Title, State: "closed", Projects: []OrgMilestoneProject{}}
				groups[key] = g
				keys = append(keys, key)
			}
			x := OrgMilestoneProject{Project: p.Slug, ID: m.ID.String(), State: m.State, Open: m.Open, Closed: m.Closed,
				Percent: m.Percent(), Overdue: m.Overdue(now), URL: p.Base + "/hitos/" + m.ID.String()}
			if m.Due != nil {
				d := m.Due.Format(time.DateOnly)
				x.DueOn = &d
			}
			if m.State == "open" {
				g.State = "open"
			}
			g.Open += m.Open
			g.Closed += m.Closed
			g.Overdue = g.Overdue || x.Overdue
			g.Projects = append(g.Projects, x)
		}
	}
	out := []OrgMilestone{}
	for _, key := range keys {
		g := groups[key]
		if total := g.Open + g.Closed; total > 0 {
			g.Percent = g.Closed * 100 / total
		}
		slices.SortStableFunc(g.Projects, func(a, b OrgMilestoneProject) int { return strings.Compare(a.Project, b.Project) })
		g.Title = titleIn(projects, g.Projects[0])
		first := ""
		for _, x := range g.Projects {
			if dueText(x.DueOn) != dueText(g.Projects[0].DueOn) {
				g.DueDiffers = true
			}
			if d := dueText(x.DueOn); d != "" && x.State == g.State && (first == "" || d < first) {
				first = d
			}
		}
		if first != "" {
			g.DueOn = &first
		}
		if state == "" || state == g.State {
			out = append(out, *g)
		}
	}
	slices.SortStableFunc(out, func(a, b OrgMilestone) int {
		if a.State != b.State {
			if a.State == "open" {
				return -1
			}
			return 1
		}
		x, y := dueText(a.DueOn), dueText(b.DueOn)
		switch {
		case x != y && x == "":
			return 1
		case x != y && y == "":
			return -1
		case x != y && a.State == "open":
			return strings.Compare(x, y)
		case x != y:
			return strings.Compare(y, x)
		}
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	return out
}

// titleIn es el título tal como lo escribe el primer proyecto del grupo, para que no dependa del orden en que se leyeron.
func titleIn(projects []Project, x OrgMilestoneProject) string {
	for _, p := range projects {
		if p.Slug != x.Project {
			continue
		}
		for _, m := range p.Milestones {
			if m.ID.String() == x.ID {
				return m.Title
			}
		}
	}
	return ""
}

func dueText(d *string) string {
	if d == nil {
		return ""
	}
	return *d
}

// ---- escribir en varios proyectos ----

// Acciones sobre un hito de organización.
const (
	MilestoneCreate = "create"
	MilestoneEdit   = "edit"
	MilestoneClose  = "close"
	MilestoneReopen = "reopen"
)

// MilestoneActions son los valores de `action`.
var MilestoneActions = []string{MilestoneCreate, MilestoneEdit, MilestoneClose, MilestoneReopen}

var (
	ErrMilestoneAction   = idioma.NuevoError(textos.IssuesTErrMilestoneAction)
	ErrMilestoneProjects = idioma.NuevoError(textos.IssuesTErrMilestoneProjects)
	ErrMilestoneNothing  = idioma.NuevoError(textos.IssuesTErrMilestoneNothing)
)

// OrgMilestoneChange es lo que se pide. Title nombra el hito (o el nuevo, al crear). En edit, lo que sea nil se queda como
// está y una fecha vacía la quita.
type OrgMilestoneChange struct {
	Action      string
	Title       string
	NewTitle    *string
	Description *string
	DueOn       *string
}

// Check dice si lo pedido tiene sentido antes de tocar ningún proyecto.
func (c OrgMilestoneChange) Check(projects int) error {
	in := issues.MilestoneInput{Title: c.Title}
	if c.Description != nil {
		in.Description = *c.Description
	}
	if c.DueOn != nil {
		in.Due = *c.DueOn
	}
	switch c.Action {
	case MilestoneCreate:
		if projects == 0 {
			return ErrMilestoneProjects
		}
		return in.Validate()
	case MilestoneEdit:
		if c.NewTitle == nil && c.Description == nil && c.DueOn == nil {
			return ErrMilestoneNothing
		}
		if c.NewTitle != nil {
			in.Title = *c.NewTitle
		}
		return in.Validate()
	case MilestoneClose, MilestoneReopen:
		if strings.TrimSpace(c.Title) == "" {
			return issues.ErrMilestoneTit
		}
		return nil
	}
	return ErrMilestoneAction
}

// MilestoneEditor es lo que hace falta para cambiarlos (*issues.Service).
type MilestoneEditor interface {
	MilestoneLister
	CreateMilestone(ctx context.Context, p conv.Project, actor conv.Actor, in issues.MilestoneInput) (issues.Milestone, error)
	UpdateMilestone(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, in issues.MilestoneInput) error
	SetMilestoneOpen(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, open bool) error
}

// MilestoneChanged es un proyecto en el que se hizo.
type MilestoneChanged struct {
	Project string    `json:"project"`
	ID      uuid.UUID `json:"id"`
	URL     string    `json:"url,omitempty"` // la página del hito; la pone quien contesta
}

// MilestoneFailed es un proyecto en el que no se pudo y por qué.
type MilestoneFailed struct {
	Project string `json:"project"`
	Code    string `json:"code"`
	Message string `json:"message"`
	// cause es el error del que sale Message, para decirlo en el idioma de quien mira (Reason).
	cause error
}

// Reason es Message en el idioma de ctx.
func (f MilestoneFailed) Reason(ctx context.Context) string {
	if f.cause == nil {
		return f.Message
	}
	return idioma.Mensaje(ctx, f.cause)
}

// Por qué no se hizo en un proyecto, cuando no lo dice el error de los issues.
var (
	errMilestoneIssuesOff = idioma.NuevoError(textos.IssuesTIssuesOffHere)
	errMilestoneNoTitle   = idioma.NuevoError(textos.IssuesTNoSuchMilestone)
	errMilestoneNotSaved  = idioma.NuevoError(textos.IssuesTMilestoneNotChanged)
)

// MilestoneOutcome es lo que pasó en cada proyecto.
type MilestoneOutcome struct {
	Done      []MilestoneChanged `json:"done"`
	Unchanged []string           `json:"unchanged"` // ya estaba así
	Failed    []MilestoneFailed  `json:"failed"`
	// DryRun: no se escribió nada; done son los que cambiarían (sin id al crear).
	DryRun bool `json:"dry_run,omitempty"`
}

// NewMilestoneOutcome es un resultado vacío, con las listas como [] al escribirlo en JSON.
func NewMilestoneOutcome() MilestoneOutcome {
	return MilestoneOutcome{Done: []MilestoneChanged{}, Unchanged: []string{}, Failed: []MilestoneFailed{}}
}

// Fail apunta un proyecto en el que no se hizo.
func (o *MilestoneOutcome) Fail(project, code, message string) {
	o.Failed = append(o.Failed, MilestoneFailed{Project: project, Code: code, Message: message})
}

// failWith apunta un proyecto en el que no se hizo por un error que se puede enseñar.
func (o *MilestoneOutcome) failWith(project, code string, cause error) {
	o.Failed = append(o.Failed, MilestoneFailed{Project: project, Code: code, Message: cause.Error(), cause: cause})
}

// ApplyMilestone hace el cambio en cada proyecto de targets, uno a uno: lo que falla en uno no para a los demás. Con named
// (quien pide nombró los proyectos) se avisa de los que no tienen ese hito; sin él, se saltan sin decir nada. Quien llama ya
// comprobó el cambio (Check) y que puede tocar hitos en todos los de targets.
func ApplyMilestone(ctx context.Context, ed MilestoneEditor, targets []Ref, actor conv.Actor, c OrgMilestoneChange, named bool, out *MilestoneOutcome) {
	title := strings.TrimSpace(c.Title)
	for _, ref := range targets {
		p := ref.Project
		if p.IssuesOff {
			if named {
				out.failWith(p.Slug, "section_off", errMilestoneIssuesOff)
			}
			continue
		}
		cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: ref.Org, Slug: p.Slug}
		done := func(id uuid.UUID) { out.Done = append(out.Done, MilestoneChanged{Project: p.Slug, ID: id}) }
		if c.Action == MilestoneCreate {
			in := issues.MilestoneInput{Title: title}
			if c.Description != nil {
				in.Description = *c.Description
			}
			if c.DueOn != nil {
				in.Due = *c.DueOn
			}
			m, err := ed.CreateMilestone(ctx, cp, actor, in)
			switch {
			case errors.Is(err, issues.ErrMilestoneDup):
				out.Unchanged = append(out.Unchanged, p.Slug)
			case err != nil:
				failMilestone(out, p.Slug, err)
			default:
				done(m.ID)
			}
			continue
		}
		ms, err := ed.Milestones(ctx, cp)
		if err != nil {
			failMilestone(out, p.Slug, err)
			continue
		}
		i := slices.IndexFunc(ms, func(m issues.Milestone) bool { return strings.EqualFold(m.Title, title) })
		if i < 0 {
			if named {
				out.failWith(p.Slug, "not_found", errMilestoneNoTitle)
			}
			continue
		}
		m := ms[i]
		switch c.Action {
		case MilestoneClose, MilestoneReopen:
			open := c.Action == MilestoneReopen
			if open == (m.State == "open") {
				out.Unchanged = append(out.Unchanged, p.Slug)
				continue
			}
			err = ed.SetMilestoneOpen(ctx, cp, actor, m.ID, open)
		default:
			in := issues.MilestoneInput{Title: m.Title, Description: m.Description}
			if m.Due != nil {
				in.Due = m.Due.Format(time.DateOnly)
			}
			before := in
			if c.NewTitle != nil {
				in.Title = strings.TrimSpace(*c.NewTitle)
			}
			if c.Description != nil {
				in.Description = strings.TrimSpace(*c.Description)
			}
			if c.DueOn != nil {
				in.Due = strings.TrimSpace(*c.DueOn)
			}
			if in == before {
				out.Unchanged = append(out.Unchanged, p.Slug)
				continue
			}
			err = ed.UpdateMilestone(ctx, cp, actor, m.ID, in)
		}
		if err != nil {
			failMilestone(out, p.Slug, err)
			continue
		}
		done(m.ID)
	}
}

// failMilestone traduce un error del proyecto: solo lo que se puede decir a quien pide.
func failMilestone(out *MilestoneOutcome, project string, err error) {
	switch {
	case errors.Is(err, issues.ErrMilestoneDup):
		out.failWith(project, "conflict", err)
	case errors.Is(err, issues.ErrMilestone):
		out.failWith(project, "not_found", err)
	case errors.Is(err, issues.ErrMilestoneTit), errors.Is(err, issues.ErrMilestoneDue), errors.Is(err, conv.ErrTooLong):
		out.failWith(project, "invalid", err)
	default:
		out.failWith(project, "server_error", errMilestoneNotSaved)
	}
}
