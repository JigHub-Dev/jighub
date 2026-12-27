package parte

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/incidentes"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/prevision"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/vistazo"
)

const (
	// MaxProjects son los proyectos que se miran a fondo en el parte de todos; los demás se cuentan.
	MaxProjects = 30
	maxFound    = 200 // entre cuántos proyectos se eligen

	maxChanges   = 30
	maxReverts   = 20
	maxQuestions = 10
	maxQueue     = 20
	maxClashes   = 20
	maxRed       = 10
	maxSpend     = 10
	textRunes    = 300
)

// Las clases que el vistazo no tiene.
const (
	Halted        vistazo.Kind = "halted"
	AgentStopped  vistazo.Kind = "agent_stopped"
	QueueNeedsYou vistazo.Kind = "queue_needs_person"
)

var labels = map[vistazo.Kind]idioma.Texto{Halted: textos.EnjambreParteEnjambreParado, AgentStopped: textos.EnjambreParteAgenteParado, QueueNeedsYou: textos.EnjambreParteColaDeAgentes}

// Label es cómo se llama la clase en pantalla.
func Label(ctx context.Context, k vistazo.Kind) string {
	if t, ok := labels[k]; ok {
		return t.T(ctx)
	}
	return k.Label(ctx)
}

// ClashLabel dice en palabras cómo acabó un intento de entrar que no salió.
func ClashLabel(ctx context.Context, outcome string) string {
	switch outcome {
	case "conflict":
		return textos.EnjambreParteChoque.T(ctx)
	case "check_failed":
		return textos.EnjambreParteNoCompilo.T(ctx)
	}
	return textos.EnjambreParteRechazado.T(ctx)
}

// Pending es algo que requiere a una persona o está atascado ahora, con su proyecto («» si es de la cuenta).
type Pending struct {
	Project string
	vistazo.Item
}

// Question es una pregunta cuyo plazo venció sin respuesta.
type Question struct {
	ID      uuid.UUID
	Agent   string
	Text    string
	Blocked bool
	Waiting bool      // sigue esperando respuesta
	At      time.Time // cuándo venció o, si espera, cuándo vence
	// IfNoAnswer es lo que el agente anunció que haría si nadie contestaba (texto ajeno, en una línea). Vencida así, siguió
	// con ello sin que nadie lo aprobara; Corrected, una persona la corrigió después.
	IfNoAnswer string
	Corrected  bool
}

// ProceededNote es lo que se dice de una pregunta que venció con algo anunciado; vacío en las demás y mientras espera.
func (q Question) ProceededNote(ctx context.Context) string {
	if q.IfNoAnswer == "" || q.Waiting {
		return ""
	}
	note := textos.EnjambreParteSiguioAnunciado.T(ctx, q.IfNoAnswer)
	if q.Corrected {
		note += textos.EnjambreParteCorregidaDespues.T(ctx)
	}
	return note
}

// Red es un incidente que tuvo el tronco en rojo dentro del periodo.
type Red struct {
	ID           int64
	Agent        string // de quién es el cambio, si jig lo sabe
	Summary      string
	Opened       time.Time
	Closed       time.Time // cero si sigue abierto o si jig no guardó la hora
	Open         bool
	Dismissed    string // por qué se descartó, si se descartó
	RevertedByTx uint64
	// Owner es quién lo tomó; Note y NoteBy, la última nota de postmortem (texto ajeno, en una línea). rojo.go.
	Owner, Note, NoteBy string
}

// Revert es un cambio deshecho.
type Revert struct {
	Tx, OfTx uint64
	Agent    string // de quién era lo deshecho
	Motive   string // el motivo del cambio deshecho
	Why      string // el motivo de la reversión
	Tests    []string
	At       time.Time
}

// Clash es un intento de entrar que no salió.
type Clash struct {
	Agent, Task, Outcome string
	At                   time.Time
}

// Change es un cambio que entró.
type Change struct {
	Tx            uint64
	Agent, Motive string
	At            time.Time
}

// Done es una tarea de la cola de agentes que se terminó.
type Done struct {
	Number       int
	Title, Agent string
	At           time.Time
}

// Attempt es un intento de una tarea de la cola que no salió.
type Attempt struct {
	Number                            int
	Title, Agent, Outcome, Tried, Why string
	At                                time.Time
}

// Spend son los tokens que envió un agente o una persona.
type Spend struct {
	Agent  string
	Tokens int64
}

// Project es lo que pasó en un proyecto en el periodo.
type Project struct {
	Name, Path string // «org/proyecto» y «/org/proyecto»

	Expired []Question
	Red     []Red
	// Reverted son las reversiones más recientes; Reverts, cuántas hubo.
	Reverted []Revert
	Reverts  int
	Clashes  []Clash
	// ClashesSince es desde cuándo guarda jig los lotes, cuando no alcanza a todo el periodo.
	ClashesSince time.Time
	Done         []Done
	Failed       []Attempt
	// Landed son los cambios más recientes; Lands, cuántos entraron.
	Landed []Change
	Lands  int
	Spend  []Spend
	// Verify y Tasks son cuánto corrieron las pruebas del tronco y las tareas; Deploys, lo pedido o terminado de despliegues.
	Verify, Tasks Runs
	Deploys       []Deploy
	// Forecast no es del periodo sino de ahora: a qué hora se acabaría el trabajo o el presupuesto; nil, nada que decir.
	Forecast *prevision.Forecast
	Missing  []string // las fuentes que no se pudieron leer
	// SinVerde: ahora mismo las pruebas fallan y nunca hubo verde (jigd.NeverGreen). Solo lo llena Wrongs.
	SinVerde bool
}

// quiet dice si no hay nada que contar.
func (p Project) quiet() bool {
	return len(p.Expired)+len(p.Red)+len(p.Reverted)+len(p.Clashes)+len(p.Done)+len(p.Failed)+len(p.Landed)+len(p.Spend)+len(p.Missing) == 0 &&
		p.Lands+p.Reverts+p.Verify.Count+p.Tasks.Count+len(p.Deploys) == 0 && !p.Forecast.HasTime()
}

// Report es el parte: lo que requiere a una persona, lo atascado y lo que pasó en cada proyecto.
type Report struct {
	Period   Period
	Needs    []Pending
	Stuck    []Pending
	Projects []Project
	Quiet    []string // proyectos sin nada que contar
	// ProjectIDs es el id de cada proyecto mirado, por su «org/proyecto».
	ProjectIDs map[string]uuid.UUID
	Omitted    int // proyectos que no se miraron
}

// Sources son de dónde sale el parte: las del vistazo.
type Sources struct {
	vistazo.Sources
	// Keep, si está, deja en el parte de todos solo los proyectos que dice (los que la persona eligió para su correo).
	Keep func(store.Project) bool
}

// One es el parte de un proyecto. Es de miembros: a quien no lo es le llega ok a false.
func (s Sources) One(ctx context.Context, actor authz.Actor, p store.Project, per Period) (Report, bool, error) {
	out := Report{Period: per}
	if actor.IsAnonymous() || !s.Authz.Member(ctx, actor, authz.ProjectRes(p)) {
		return out, false, nil
	}
	org, err := s.Q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return out, false, err
	}
	if err := s.add(ctx, actor, &out, p, org.Slug); err != nil {
		return out, false, err
	}
	out.sort()
	return out, true, nil
}

// Wrongs es solo lo que salió mal en projects, de los que actor es miembro: el tronco en rojo, lo revertido, los
// despliegues y los intentos sin salir. No lee nada más: es para quien no enseña el resto (Inicio). orgs da el identificador
// de la organización de cada proyecto, por su id.
func (s Sources) Wrongs(ctx context.Context, actor authz.Actor, projects []store.Project, orgs map[uuid.UUID]string, per Period) (Report, error) {
	out := Report{Period: per}
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	rows, err := s.Q.ReportWrongProjects(ctx, store.ReportWrongProjectsParams{ProjectIds: ids, Since: stamp(per.Since), Until: stamp(per.Until)})
	if err != nil {
		return out, err
	}
	some := map[uuid.UUID]store.ReportWrongProjectsRow{}
	for _, r := range rows {
		some[r.ProjectID] = r
	}
	// La marca de todos los diarios va en una pregunta: al proyecto que no se movió no se le vuelve a preguntar por sus pruebas
	// ni su cola. Si jig no contesta o no las da, se pregunta a cada uno, que es donde se dice qué faltó.
	var marks map[string]jigd.DiaryMarks
	if len(projects) > 0 {
		marks, _, _ = s.JD.DiaryMarks(ctx)
	}
	found := make([]Project, len(projects))
	g, gctx := errgroup.WithContext(db.Sola(ctx)) // quien llama puede estar juntando lecturas: a otras goroutines no se reparte
	g.SetLimit(allWorkers)
	for i, p := range projects {
		g.Go(func() (err error) {
			defer func() {
				// Fuera de la goroutine de la petición nadie más recoge un pánico.
				if v := recover(); v != nil {
					err = fmt.Errorf("lo que salió mal en %s/%s: %v", orgs[p.ID], p.Slug, v) // idioma: no (va al registro)
				}
			}()
			found[i], err = s.wrong(gctx, p, orgs[p.ID], per, some[p.ID], marks[p.JigdProject][jigd.Principal])
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return out, err
	}
	for _, p := range found {
		if !p.quiet() || p.SinVerde {
			out.Projects = append(out.Projects, p)
		}
	}
	out.sort()
	return out, nil
}

func (s Sources) wrong(ctx context.Context, p store.Project, org string, per Period, has store.ReportWrongProjectsRow, mark jigd.DiaryMark) (Project, error) {
	name := org + "/" + p.Slug
	g := &one{Sources: s, ctx: ctx, p: p, cp: conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org, Slug: p.Slug}, per: per,
		out: Project{Name: name, Path: "/" + name}, reverts: map[uint64][]string{}}
	if v, err := g.JD.VerifyFullAt(ctx, p.JigdProject, mark); err != nil {
		g.missing(textos.EnjambreParteVerificacion.T(ctx), err)
	} else {
		g.verification(&v)
		g.out.SinVerde = v.NeverGreen()
	}
	if q, err := g.JD.QueueAt(ctx, p.JigdProject, mark); err != nil {
		g.missing(textos.EnjambreParteColaDeLand.T(ctx), err)
	} else {
		g.clashes(&q)
	}
	if has.Reverted {
		if err := g.reverted(); err != nil {
			return g.out, err
		}
	}
	if g.out.Reverts = len(g.out.Reverted); g.out.Reverts == maxReverts { // puede haber más de las que se leyeron
		counts, err := g.Q.ReportCounts(ctx, store.ReportCountsParams{ProjectID: p.ID, Since: stamp(per.Since), Until: stamp(per.Until)})
		if err != nil {
			return g.out, err
		}
		g.out.Reverts = int(counts.Reverts)
	}
	if has.Failed && !secciones.Off(p, secciones.Issues) {
		if err := g.failed(); err != nil {
			return g.out, err
		}
	}
	var err error
	if has.Deployed {
		g.out.Deploys, err = g.deploys(nil)
	}
	return g.out, err
}

// All es el parte de todos los proyectos de los que actor es miembro, y de sus agentes parados.
func (s Sources) All(ctx context.Context, actor authz.Actor, per Period) (Report, error) {
	out := Report{Period: per}
	if actor.IsAnonymous() {
		return out, nil
	}
	users := []uuid.UUID{actor.ID}
	if actor.IsHuman() {
		mine, err := s.Q.ListAgentsOfUser(ctx, &actor.ID)
		if err != nil {
			return out, err
		}
		for _, a := range mine {
			users = append(users, a.ID)
			out.account(ctx, a)
		}
	} else {
		me, err := s.Q.GetUser(ctx, actor.ID)
		if err != nil {
			return out, err
		}
		if me.ResponsibleUserID != nil {
			users = append(users, *me.ResponsibleUserID)
		}
		out.account(ctx, me)
	}
	projects, err := s.mine(ctx, actor, users, per)
	if err != nil {
		return out, err
	}
	if len(projects) > MaxProjects {
		out.Omitted = len(projects) - MaxProjects
		projects = projects[:MaxProjects]
	}
	orgs, slugs := map[uuid.UUID]string{}, make([]string, len(projects))
	for i, p := range projects {
		slug, ok := orgs[p.OrgID]
		if !ok {
			org, err := s.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return out, err
			}
			slug, orgs[p.OrgID] = org.Slug, org.Slug
		}
		slugs[i] = slug
	}
	// Cada proyecto son una docena de llamadas a jig: varios a la vez, cada uno en su parte, y se juntan en orden.
	parts := make([]Report, len(projects))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(allWorkers)
	for i, p := range projects {
		g.Go(func() (err error) {
			defer func() {
				// Fuera de la goroutine de la petición nadie más recoge un pánico.
				if v := recover(); v != nil {
					err = fmt.Errorf("parte de %s/%s: %v", slugs[i], p.Slug, v) // idioma: no (va al registro)
				}
			}()
			parts[i] = Report{Period: per}
			return s.add(gctx, actor, &parts[i], p, slugs[i])
		})
	}
	if err := g.Wait(); err != nil {
		return out, err
	}
	for _, part := range parts {
		out.merge(part)
	}
	out.sort()
	return out, nil
}

// allWorkers son los proyectos que el parte de todos lee a la vez.
const allWorkers = 6

// merge añade a r lo que se sacó de otros proyectos.
func (r *Report) merge(o Report) {
	r.Needs = append(r.Needs, o.Needs...)
	r.Stuck = append(r.Stuck, o.Stuck...)
	r.Projects = append(r.Projects, o.Projects...)
	r.Quiet = append(r.Quiet, o.Quiet...)
	for name, id := range o.ProjectIDs {
		if r.ProjectIDs == nil {
			r.ProjectIDs = map[string]uuid.UUID{}
		}
		r.ProjectIDs[name] = id
	}
}

// mine son los proyectos de los que actor es miembro, primero aquellos en que más entró en el periodo.
func (s Sources) mine(ctx context.Context, actor authz.Actor, users []uuid.UUID, per Period) ([]store.Project, error) {
	rows, err := s.Q.ResumeProjects(ctx, store.ResumeProjectsParams{Users: users, MaxRows: maxFound})
	if err != nil {
		return nil, err
	}
	ids, direct := make([]uuid.UUID, len(rows)), map[uuid.UUID]bool{}
	for i, r := range rows {
		ids[i], direct[r.ID] = r.ID, r.Direct
	}
	visible, err := s.Authz.VisibleAmong(ctx, actor, ids)
	if err != nil {
		return nil, err
	}
	out := visible[:0:0]
	for _, p := range visible {
		if p.JigdUnlinkedName == nil && !p.ArchivedAt.Valid && (s.Keep == nil || s.Keep(p)) && s.Authz.Member(ctx, actor, authz.ProjectRes(p)) {
			out = append(out, p)
		}
	}
	kept := make([]uuid.UUID, len(out))
	for i, p := range out {
		kept[i] = p.ID
	}
	activity, err := s.Q.ReportActivity(ctx, store.ReportActivityParams{Projects: kept, Since: stamp(per.Since), Until: stamp(per.Until)})
	if err != nil {
		return nil, err
	}
	changes := map[uuid.UUID]int{}
	for _, a := range activity {
		changes[a.ProjectID] = int(a.Changes)
	}
	rank := func(p store.Project) int {
		n := changes[p.ID] * 2
		if direct[p.ID] {
			n++
		}
		return n
	}
	slices.SortFunc(out, func(a, b store.Project) int { return cmp.Or(rank(b)-rank(a), strings.Compare(a.Slug, b.Slug)) })
	return out, nil
}

// account anota un agente parado o en pausa: no es de ningún proyecto.
func (r *Report) account(ctx context.Context, a store.User) {
	var reason, title string
	var at time.Time
	switch {
	case a.HaltedAt.Valid:
		title, reason, at = textos.EnjambreParteAgenteEstaParado.T(ctx, a.Handle), a.HaltReason, a.HaltedAt.Time
	case a.PausedAt.Valid:
		title, reason, at = textos.EnjambreParteAgenteEstaEnPausa.T(ctx, a.Handle), a.PauseReason, a.PausedAt.Time
	default:
		return
	}
	if reason != "" {
		title += ": " + reason
	}
	r.Needs = append(r.Needs, Pending{Item: vistazo.Item{Kind: AgentStopped, ID: a.Handle, Agent: a.Handle, Title: Line(title), Since: at, Path: "/agentes/" + a.Handle + "/informe"}})
}

// Line deja un texto ajeno en una línea, sin caracteres que no se ven y recortado.
func Line(s string) string {
	s, _ = issues.VisibleLine(claves.Redact(s)) // antes de recortar: media clave ya no se reconoce
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > textRunes {
		return string(r[:textRunes-1]) + "…"
	}
	return s
}

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// one reúne lo de un proyecto.
type one struct {
	Sources
	ctx     context.Context
	p       store.Project
	cp      conv.Project
	per     Period
	out     Project
	needs   []vistazo.Item
	reverts map[uint64][]string // las pruebas que fallaron, por el @N de la reversión
	only    string              // si no está vacío, de los intentos sin salir solo interesan los de este agente
}

// add suma al parte un proyecto del que actor ya se sabe miembro.
func (s Sources) add(ctx context.Context, actor authz.Actor, r *Report, p store.Project, org string) error {
	name := org + "/" + p.Slug
	if r.ProjectIDs == nil {
		r.ProjectIDs = map[string]uuid.UUID{}
	}
	r.ProjectIDs[name] = p.ID
	g := &one{Sources: s, ctx: ctx, p: p, cp: conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org, Slug: p.Slug}, per: r.Period,
		out: Project{Name: name, Path: "/" + name}, reverts: map[uint64][]string{}}

	folders, err := s.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		g.missing(textos.EnjambreParteCarpetas.T(ctx), err)
	}
	now := s.Sources.Load(ctx, actor, p, g.cp, g.out.Path, folders.Folders)
	for _, m := range now.Missing {
		g.note(m)
	}
	g.needs = now.Waiting

	if !now.VerifyFailed {
		g.verification(now.Verify)
	}
	if !now.QueueFailed {
		g.clashes(now.Queue)
	}
	if err := g.trunk(); err != nil {
		return err
	}
	if err := g.ran(); err != nil {
		return err
	}
	if err := g.halt(); err != nil {
		return err
	}
	if !secciones.Off(p, secciones.Issues) {
		if err := g.queue(); err != nil {
			return err
		}
	}

	if f, err := s.Sources.Forecast(ctx, actor, p, g.cp); err != nil {
		slog.WarnContext(ctx, "parte: previsión sin calcular", "proyecto", p.Slug, "error", err)
		g.note(textos.EnjambrePartePrevision.T(ctx))
	} else {
		g.out.Forecast = f
	}

	for _, i := range g.needs {
		r.Needs = append(r.Needs, Pending{Project: name, Item: i})
	}
	for _, i := range now.Stuck {
		r.Stuck = append(r.Stuck, Pending{Project: name, Item: i})
	}
	switch {
	case !g.out.quiet():
		r.Projects = append(r.Projects, g.out)
	case len(g.needs)+len(now.Stuck) == 0:
		r.Quiet = append(r.Quiet, name)
	}
	return nil
}

func (g *one) note(what string) {
	if !slices.Contains(g.out.Missing, what) {
		g.out.Missing = append(g.out.Missing, what)
	}
}

// missing anota una fuente de jig que falló; lo que este jig no sabe hacer no es un fallo.
func (g *one) missing(what string, err error) {
	var je *jigd.Error
	if errors.As(err, &je) && (je.Code == jigd.CodeOutdated || je.Code == "Unsupported") {
		return
	}
	slog.WarnContext(g.ctx, "parte: fuente sin leer", "fuente", what, "proyecto", g.p.Slug, "error", err)
	g.note(what)
}

// verification saca los incidentes que tuvieron el tronco en rojo dentro del periodo. read es lo que ya leyó el vistazo.
func (g *one) verification(read *jigd.VerifyFull) {
	if read == nil {
		v, err := g.JD.VerifyFull(g.ctx, g.p.JigdProject)
		if err != nil {
			g.missing(textos.EnjambreParteVerificacion.T(g.ctx), err)
			return
		}
		read = &v
	}
	g.red(*read)
	g.redPeople()
}

// red apunta de v las pruebas que cayeron por cada reversión y los incidentes del periodo; con only, solo los de ese agente.
func (g *one) red(v jigd.VerifyFull) {
	for _, rv := range v.Reverts {
		g.reverts[rv.RevertTx] = rv.Tests
	}
	add := func(in jigd.Incident, red Red) {
		red.ID, red.Opened = in.ID, time.UnixMilli(in.OpenedMs).UTC()
		if red.Opened.After(g.per.Until) || len(g.out.Red) >= maxRed {
			return
		}
		if !red.Open && (red.Closed.IsZero() && red.Opened.Before(g.per.Since) || !red.Closed.IsZero() && red.Closed.Before(g.per.Since)) {
			return
		}
		red.Summary = Line(cmp.Or(in.Summary, incidentes.Razon(in.Reason), textos.EnjambrePartePruebasFallan.T(g.ctx)))
		if in.Responsible != nil {
			red.Agent = in.Responsible.Agent
		}
		if g.only != "" && !laneOf(red.Agent, g.only) {
			return
		}
		g.out.Red = append(g.out.Red, red)
	}
	open := v.Incident
	if open != nil {
		add(*open, Red{Open: true})
	}
	for _, h := range v.History {
		if open != nil && h.ID == open.ID {
			continue
		}
		var red Red
		if h.ClosedMs > 0 {
			red.Closed = time.UnixMilli(h.ClosedMs).UTC()
		}
		if h.Dismissed != nil {
			red.Dismissed = Line(cmp.Or(h.Dismissed.Reason, textos.EnjambreParteSinMotivo.T(g.ctx)))
		}
		if h.RevertTx != nil {
			red.RevertedByTx = *h.RevertTx
		}
		add(h.Incident, red)
	}
}

// clashes saca de los lotes que jig guarda los intentos de entrar que no salieron.
func (g *one) clashes(q *jigd.Queue) {
	if q == nil {
		read, err := g.JD.Queue(g.ctx, g.p.JigdProject)
		if err != nil {
			g.missing(textos.EnjambreParteColaDeLand.T(g.ctx), err)
			return
		}
		q = &read
	}
	var oldest time.Time
	for _, b := range q.Recent {
		if at := time.UnixMilli(b.StartedMs).UTC(); oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		at := time.UnixMilli(b.StartedMs + b.TookMs).UTC()
		if at.Before(g.per.Since) || at.After(g.per.Until) {
			continue
		}
		for _, m := range b.Members {
			if g.only != "" && !laneOf(m.Agent, g.only) {
				continue
			}
			switch m.Outcome {
			case "conflict", "check_failed", "refused":
				if len(g.out.Clashes) < maxClashes {
					g.out.Clashes = append(g.out.Clashes, Clash{Agent: m.Agent, Task: Line(m.Task), Outcome: m.Outcome, At: at})
				}
			}
		}
	}
	if oldest.After(g.per.Since) {
		g.out.ClashesSince = oldest
	}
}

// trunk saca lo que entró, lo que se deshizo y el gasto.
// reverted son las reversiones del periodo, las más recientes primero.
func (g *one) reverted() error {
	since, until := stamp(g.per.Since), stamp(g.per.Until)
	reverts, err := g.Q.ReportReverts(g.ctx, store.ReportRevertsParams{ProjectID: g.p.ID, Since: since, Until: until, MaxRows: maxReverts})
	if err != nil {
		return err
	}
	for _, x := range reverts {
		rv := Revert{Tx: uint64(x.Tx), OfTx: uint64(x.OfTx), Agent: x.Agent, Motive: Line(mensaje.Titulo(x.Motive)), Why: Line(mensaje.Titulo(x.Why)), At: x.LandedAt.Time}
		for _, t := range g.reverts[rv.Tx] {
			rv.Tests = append(rv.Tests, Line(t))
		}
		g.out.Reverted = append(g.out.Reverted, rv)
	}
	return nil
}

func (g *one) trunk() error {
	since, until := stamp(g.per.Since), stamp(g.per.Until)
	counts, err := g.Q.ReportCounts(g.ctx, store.ReportCountsParams{ProjectID: g.p.ID, Since: since, Until: until})
	if err != nil {
		return err
	}
	g.out.Lands, g.out.Reverts = int(counts.Lands), int(counts.Reverts)
	changes, err := g.Q.ReportChanges(g.ctx, store.ReportChangesParams{ProjectID: g.p.ID, Since: since, Until: until, MaxRows: maxChanges})
	if err != nil {
		return err
	}
	for _, c := range changes {
		g.out.Landed = append(g.out.Landed, Change{Tx: uint64(c.Tx), Agent: c.Agent, Motive: Line(mensaje.Titulo(c.Motive)), At: c.LandedAt.Time})
	}
	// Lo unido desde una propuesta se cuenta a quien la propuso.
	autoria.Firmar(g.ctx, g.Q, g.p.ID, g.out.Landed, func(c *Change) uint64 { return c.Tx }, func(c *Change, f autoria.Firma) { c.Agent = f.Autor })
	if err := g.reverted(); err != nil {
		return err
	}
	spend, err := g.Q.ReportSpend(g.ctx, store.ReportSpendParams{ProjectID: g.p.ID, Since: since, Until: until, MaxRows: maxSpend})
	if err != nil {
		return err
	}
	for _, x := range spend {
		g.out.Spend = append(g.out.Spend, Spend{Agent: x.Agent, Tokens: x.Tokens})
	}
	return nil
}

// halt pone entre lo que requiere a una persona el enjambre parado: solo ella lo reanuda.
func (g *one) halt() error {
	h, err := g.Q.GetProjectHalt(g.ctx, g.p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	title := textos.EnjambreParteEnjambreEstaParado.T(g.ctx)
	if h.ByHandle != "" {
		title += textos.EnjambreParteLoParo.T(g.ctx, h.ByHandle)
	}
	if h.Reason != "" {
		title += ": " + h.Reason
	}
	g.needs = append(g.needs, vistazo.Item{Kind: Halted, ID: "enjambre", Title: Line(title), Since: h.HaltedAt.Time, Path: g.out.Path + "/enjambre"})
	return nil
}

// queue saca de la cola de agentes lo terminado, lo que se intentó sin salir y lo que espera a una persona; y las preguntas
// que vencieron. Todo ello va con la sección Issues.
// failed son los intentos de la cola de agentes que no salieron en el periodo.
func (g *one) failed() error {
	since, until := stamp(g.per.Since), stamp(g.per.Until)
	attempts, err := g.Q.ReportQueueAttempts(g.ctx, store.ReportQueueAttemptsParams{ProjectID: g.p.ID, Since: since, Until: until, Agent: "", MaxRows: maxQueue})
	if err != nil {
		return err
	}
	for _, a := range attempts {
		g.out.Failed = append(g.out.Failed, Attempt{Number: int(a.Number), Title: Line(a.Title), Agent: a.Agent, Outcome: a.Outcome,
			Tried: Line(a.Tried), Why: Line(a.Why), At: a.EndedAt.Time})
	}
	return nil
}

func (g *one) queue() error {
	since, until := stamp(g.per.Since), stamp(g.per.Until)
	expired, err := g.Q.ReportExpiredQuestions(g.ctx, store.ReportExpiredQuestionsParams{ProjectID: g.p.ID, Since: since, Until: until, MaxRows: maxQuestions})
	if err != nil {
		return err
	}
	for _, q := range expired {
		g.out.Expired = append(g.out.Expired, Question{ID: q.ID, Agent: q.Agent, Text: Line(q.Question), Blocked: q.Blocked, At: q.ExpiresAt.Time,
			IfNoAnswer: Line(q.Fallback), Corrected: q.Corrected})
	}
	done, err := g.Q.ReportQueueDone(g.ctx, store.ReportQueueDoneParams{ProjectID: g.p.ID, Since: since, Until: until, MaxRows: maxQueue})
	if err != nil {
		return err
	}
	for _, d := range done {
		g.out.Done = append(g.out.Done, Done{Number: int(d.Number), Title: Line(d.Title), Agent: d.Agent, At: d.DoneAt.Time})
	}
	if err := g.failed(); err != nil {
		return err
	}
	if g.Issues == nil {
		return nil
	}
	limits, err := g.Issues.QueueLimits(g.ctx, g.cp)
	if err != nil {
		return err
	}
	if w := limits.Pause; w.On() {
		title := textos.EnjambreParteRepartoPausado.T(g.ctx)
		if w.Reason != "" {
			title += ": " + w.Reason
		}
		g.needs = append(g.needs, vistazo.Item{Kind: QueueNeedsYou, ID: "reparto", Title: Line(title), Since: w.At, Path: g.out.Path + "/issues/cola"})
	}
	items, err := g.Issues.Queue(g.ctx, g.cp)
	if err != nil {
		return err
	}
	for _, i := range items {
		if !i.Changed && !i.Exhausted() {
			continue
		}
		n := strconv.Itoa(i.Number)
		g.needs = append(g.needs, vistazo.Item{Kind: QueueNeedsYou, ID: "#" + n, Title: Line("#" + n + " " + i.Title + ": " + i.Waiting()), Since: i.AddedAt,
			Path: g.out.Path + "/issues/" + n})
	}
	return nil
}

// sort deja primero lo que más lleva esperando y, de lo atascado, el tronco en rojo y después quien dice estarlo.
func (r *Report) sort() {
	slices.SortStableFunc(r.Needs, func(a, b Pending) int { return a.Since.Compare(b.Since) })
	red := func(p Pending) int {
		switch p.Kind {
		case vistazo.Red:
			return 0
		case vistazo.SaysStuck:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(r.Stuck, func(a, b Pending) int { return cmp.Or(red(a)-red(b), a.Since.Compare(b.Since)) })
}
