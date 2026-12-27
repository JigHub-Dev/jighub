// Package copiarajustes aplica ajustes de un proyecto a otros de la misma organización (docs/diseno/copiar-ajustes.md):
// etiquetas, secciones encendidas, referencias automáticas, valores de propiedades, participación (topes de abiertos y apartar
// tareas), categorías de discusión, hitos abiertos, reglas de revisión y automatizaciones (mas.go) y el enjambre (enjambre.go). No escribe nada por su cuenta: usa el servicio de cada ajuste, con los permisos de quien lo pide en cada proyecto,
// comprobados al aplicar.
//
// Un agente los copia con un token que lleve project.settings, si él y quien responde por él lo tienen en el origen y en todos
// los destinos; lo que solo cambia una persona (las secciones sin su permiso, la participación, el enjambre) no se le copia.
package copiarajustes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/atasco"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/proposals"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Kind es un ajuste que se puede copiar. Lo que no está aquí (secretos, tokens, webhooks, miembros, permisos, visibilidad,
// zonas protegidas) no se copia.
type Kind string

// Los ajustes que se copian.
const (
	Labels     Kind = "labels"
	Sections   Kind = "sections"
	Autolinks  Kind = "autolinks"
	Properties Kind = "properties"
	// Participation son los topes de abiertos para quien no es del proyecto y apartar tareas. Los ponen personas.
	Participation Kind = "participation"
	// Categories son las categorías de discusión y Milestones, los hitos abiertos (sin sus issues).
	Categories Kind = "categories"
	Milestones Kind = "milestones"
	// Reviews son las reglas de revisión de las propuestas: en el destino solo se endurecen.
	Reviews Kind = "reviews"
	// Automations son las automatizaciones que no señalan a personas.
	Automations Kind = "automations"
)

// Kinds son todos, en el orden en que se muestran y se aplican.
var Kinds = []Kind{Labels, Sections, Autolinks, Properties, Participation, Categories, Milestones, Reviews, Automations,
	QueueLimits, QueueClash, QuestionLimits, StallAlerts}

// nombres es cómo se llama en pantalla cada ajuste.
var nombres = map[Kind]idioma.Texto{
	Labels: textos.ProyectoBaseACopEtiquetas, Sections: textos.ProyectoBaseACopSecciones, Autolinks: textos.ProyectoBaseACopReferencias,
	Properties: textos.ProyectoBaseACopPropiedades, Participation: textos.ProyectoBaseACopParticipacion,
	Categories: textos.ProyectoBaseACopCategorias, Milestones: textos.ProyectoBaseACopHitos, Reviews: textos.ProyectoBaseACopRevisiones,
	Automations: textos.ProyectoBaseACopAutomatizacion, QueueLimits: textos.ProyectoBaseACopColaTopes,
	QueueClash: textos.ProyectoBaseACopColaChoque, QuestionLimits: textos.ProyectoBaseACopPreguntas, StallAlerts: textos.ProyectoBaseACopAtascos,
}

// Name es cómo se llama, en español.
func (k Kind) Name() string { return k.NameIn(enEspanol) }

// NameIn es cómo se llama en pantalla, en el idioma de ctx.
func (k Kind) NameIn(ctx context.Context) string {
	if t, ok := nombres[k]; ok {
		return t.T(ctx)
	}
	return string(k)
}

// enEspanol es el idioma de lo que no se pide traducido: lo que dan la API y jh y lo que queda en la auditoría.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// hablar es el contexto en cuyo idioma se escribe el resultado para quien pide en ctx.
func hablar(ctx context.Context) context.Context {
	return idioma.Con(context.Background(), string(idioma.Actual(ctx)))
}

// frase es un texto con sus datos, todavía sin idioma.
type frase func(context.Context) string

// Topes.
const (
	// MaxProjects es cuántos proyectos de destino entran en una vez.
	MaxProjects = 30
	// MaxLabels es cuántas etiquetas puede tener el origen para copiarlas.
	MaxLabels = 200
)

// Request es lo que se pide: de qué proyecto (su nombre corto), a cuáles y qué.
type Request struct {
	Source  string
	Targets []string
	Kinds   []Kind
	// TurnOn es, por proyecto de destino, qué secciones apagadas se avisó que se encenderían (la vista previa). Al aplicar no
	// se enciende ninguna otra: si algo cambió entre medias, se queda apagada y el resultado lo dice. Sin efecto al mirar.
	TurnOn map[string][]secciones.Section
	// Traducir pide el resultado en el idioma de ctx (la web); sin él sale en español, que es lo que dan la API y jh.
	Traducir bool
}

// Result es lo que pasa (o pasaría) en un proyecto de destino.
type Result struct {
	Slug string
	Name string // vacío si quien pide no puede verlo
	// Changes es lo que se cambia; al aplicar, solo lo que de verdad se cambió.
	Changes []string
	// Skipped es lo que se deja como está aunque el origen sea distinto, con su motivo.
	Skipped []string
	// Failed es lo que se intentó y no salió.
	Failed []string
	// TurnsOn son las secciones que aquí están apagadas y se encienden (al aplicar, las que se encendieron). Va aparte de
	// Changes para que la vista previa y la confirmación lo digan sin mezclarlo con lo demás.
	TurnsOn []secciones.Section
	// Warning avisa de que el destino se ve más que el origen.
	Warning string
	// Parts cuenta lo anterior por ajuste, en el orden en que se aplican; solo los que tienen algo que contar.
	Parts []Part
	// Error es por qué no se tocó el proyecto.
	Error string

	lengua  context.Context // en qué idioma se escribe; nil: español
	anotado []string        // Changes en español, para la auditoría
}

// en es el contexto del idioma en que se escribe este resultado.
func (x Result) en() context.Context {
	if x.lengua == nil {
		return enEspanol
	}
	return x.lengua
}

// cambia anota cambios como se leen y, para la auditoría, en español.
func (x *Result) cambia(lines ...frase) {
	for _, l := range lines {
		x.Changes = append(x.Changes, l(x.en()))
		x.anotado = append(x.anotado, l(enEspanol))
	}
}

// falla anota lo que no salió del ajuste de.
func (x *Result) falla(de idioma.Texto, motivo string) {
	x.Failed = append(x.Failed, de.T(x.en())+": "+motivo)
}

// Part es la cuenta de un ajuste en un destino.
type Part struct {
	Kind Kind
	// Changed es lo copiado (sin aplicar, lo que se copiaría).
	Changed int
	Skipped int
	Failed  int
}

// Summary es la cuenta por ajuste en una línea.
func (x Result) Summary(applied bool) string {
	en := x.en()
	done := textos.ProyectoBaseACopPorCopiar
	if applied {
		done = textos.ProyectoBaseACopCopiados
	}
	var all []string
	for _, p := range x.Parts {
		var n []string
		if p.Changed > 0 {
			n = append(n, done.T(en, p.Changed))
		}
		if p.Skipped > 0 {
			n = append(n, textos.ProyectoBaseACopDejados.T(en, p.Skipped))
		}
		if p.Failed > 0 {
			n = append(n, textos.ProyectoBaseACopFallidos.T(en, p.Failed))
		}
		all = append(all, p.Kind.NameIn(en)+": "+strings.Join(n, ", "))
	}
	return strings.Join(all, "; ")
}

// Report es el resultado entero.
type Report struct {
	Source  string
	Applied bool
	// Notes son avisos del origen (no tiene nada de algo de lo pedido).
	Notes   []string
	Results []Result
}

// Changed es en cuántos proyectos hay algún cambio.
func (r Report) Changed() int {
	n := 0
	for _, x := range r.Results {
		if len(x.Changes) > 0 {
			n++
		}
	}
	return n
}

// TurnsOnAny dice si en algún proyecto se enciende una sección apagada.
func (r Report) TurnsOnAny() bool {
	return slices.ContainsFunc(r.Results, func(x Result) bool { return len(x.TurnsOn) > 0 })
}

// Service copia ajustes.
type Service struct {
	Q        store.Querier
	Authz    *authz.Authorizer
	Accounts *accounts.Service
	Labels   *labels.Service
	// Community lee y guarda la participación y las categorías. nil: no se pueden copiar.
	Community Community
	// Los hitos, las reglas de revisión y las automatizaciones usan cada uno su servicio; nil: esa parte no se puede copiar.
	// Issues lleva además lo de la cola y las preguntas.
	Issues     *issues.Service
	Proposals  *proposals.Service
	Automation *automations.Service
}

// Community es lo que se usa de internal/community.
type Community interface {
	OpenCapsOf(ctx context.Context, projectID uuid.UUID) (community.OpenCaps, error)
	SetOpenCaps(ctx context.Context, p store.Project, by store.User, in community.OpenCaps) error
	ClaimSettingsOf(ctx context.Context, projectID uuid.UUID) (community.ClaimSettings, error)
	SetClaimSettings(ctx context.Context, p store.Project, by store.User, in community.ClaimSettings) error
	CreateCategory(ctx context.Context, projectID uuid.UUID, name, help, kind string) (store.DiscussionCategory, error)
	BlockedInProject(ctx context.Context, projectID uuid.UUID, u store.User) (bool, error)
	CheckOrgBlock(ctx context.Context, p store.Project, u store.User) error
}

var errNoProject = negar(accounts.KindNotFound, textos.ProyectoBaseACopSinProyecto)

// negar es un rechazo sin datos: su mensaje y Error() siguen en español y la web lo enseña traducido.
func negar(kind accounts.Kind, t idioma.Texto) error {
	return textos.ProyectoBaseAConTexto(&accounts.Error{Kind: kind, Msg: t.En(idioma.ES)}, t)
}

// refuse es un rechazo con datos, con el mensaje ya escrito en el idioma de quien lo va a leer.
func refuse(kind accounts.Kind, msg string) error { return &accounts.Error{Kind: kind, Msg: msg} }

// member dice si quien pide es de la organización, persona o agente con token. A quien no lo es no se le dice ni que exista.
func (s *Service) member(ctx context.Context, c accounts.Caller, org store.Organization) error {
	role, err := s.Authz.OrgRole(ctx, c.Actor, org.ID)
	if err != nil {
		return err
	}
	if c.Actor.IsAnonymous() || role == authz.RoleNone {
		return negar(accounts.KindNotFound, textos.ProyectoBaseACopSinOrg)
	}
	if !c.Actor.IsHuman() && c.Actor.Token == nil {
		return negar(accounts.KindForbidden, textos.ProyectoBaseACopAgenteToken)
	}
	return nil
}

// agentMay niega la petición entera de un agente si en el origen o en algún destino no puede él o no puede quien responde
// por él. Un destino que no ve responde igual que uno donde no puede.
func (s *Service) agentMay(ctx, en context.Context, c accounts.Caller, org store.Organization, source string, targets []string) error {
	for i, slug := range append([]string{source}, targets...) {
		p, err := s.project(ctx, c, org, slug)
		if i == 0 && err != nil {
			return err
		}
		if err != nil && !errors.Is(err, errNoProject) {
			return err
		}
		if err != nil || !s.Authz.CanBacked(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			return refuse(accounts.KindForbidden, textos.ProyectoBaseACopNadaCopiado.T(en, slug))
		}
	}
	return nil
}

// Projects son los proyectos de org entre los que quien pide puede elegir: de origen, los que puede leer; de destino, los
// que administra y no están archivados.
func (s *Service) Projects(ctx context.Context, c accounts.Caller, org store.Organization) (sources, targets []store.Project, err error) {
	if err := s.member(ctx, c, org); err != nil {
		return nil, nil, err
	}
	visible, err := s.Authz.VisibleProjects(ctx, c.Actor)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range visible {
		if p.OrgID != org.ID || p.JigdDoubtMs != nil {
			continue
		}
		sources = append(sources, p)
		if !p.ArchivedAt.Valid && s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			targets = append(targets, p)
		}
	}
	bySlug := func(l []store.Project) {
		sort.Slice(l, func(i, j int) bool { return l[i].Slug < l[j].Slug })
	}
	bySlug(sources)
	bySlug(targets)
	return sources, targets, nil
}

// project es un proyecto de org que quien pide puede leer; el que no existe y el que no ve responden igual.
func (s *Service) project(ctx context.Context, c accounts.Caller, org store.Organization, slug string) (store.Project, error) {
	p, err := s.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Project{}, errNoProject
	}
	if err != nil {
		return store.Project{}, err
	}
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return store.Project{}, errNoProject
	}
	return p, nil
}

// source es lo leído del proyecto de origen, una sola vez para todos los destinos.
type source struct {
	en     context.Context // en qué idioma se escribe lo que se le dice a quien pide
	p      store.Project
	labels []labels.Label
	links  []store.ListProjectAutolinksRow
	props  []store.OrgProperty
	values map[uuid.UUID]string
	caps   community.OpenCaps
	claims community.ClaimSettings
	// Lo de mas.go.
	cats    []store.DiscussionCategory
	miles   []issues.Milestone
	reviews reviewRules
	rules   []automations.Rule
	// Lo del enjambre.
	queue     issues.QueueLimits
	questions issues.QuestionLimits
	stalls    atasco.Settings
}

func convProject(org store.Organization, p store.Project) conv.Project {
	return conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}
}

func (s *Service) readSource(ctx, en context.Context, c accounts.Caller, org store.Organization, slug string, kinds []Kind) (source, []string, error) {
	src := source{en: en}
	var notes []string
	p, err := s.project(ctx, c, org, slug)
	if err != nil {
		return src, nil, err
	}
	if p.JigdDoubtMs != nil {
		return src, nil, negar(accounts.KindConflict, textos.ProyectoBaseACopOrigenEnDuda)
	}
	src.p = p
	if err := s.readSwarm(ctx, c, org, &src, kinds); err != nil {
		return src, nil, err
	}
	for _, k := range kinds {
		switch k {
		case Labels:
			if src.labels, err = s.Labels.Effective(ctx, convProject(org, p)); err != nil {
				return src, nil, err
			}
			if len(src.labels) > MaxLabels {
				return src, nil, refuse(accounts.KindInvalid, textos.ProyectoBaseACopMuchasEtiq.T(en, len(src.labels), MaxLabels))
			}
			if len(src.labels) == 0 {
				notes = append(notes, textos.ProyectoBaseACopSinEtiquetas.T(en))
			}
		case Autolinks:
			if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
				return src, nil, refuse(accounts.KindForbidden, textos.ProyectoBaseACopVerReferencias.T(en, p.Slug))
			}
			if src.links, err = s.Accounts.ProjectAutolinks(ctx, c, p); err != nil {
				return src, nil, err
			}
			if len(src.links) == 0 {
				notes = append(notes, textos.ProyectoBaseACopSinReferencias.T(en))
			}
		case Properties:
			if src.props, err = s.Q.ListOrgProperties(ctx, org.ID); err != nil {
				return src, nil, err
			}
			all, err := accounts.ProjectPropertyValues(ctx, s.Q, org.ID, []uuid.UUID{p.ID})
			if err != nil {
				return src, nil, err
			}
			src.values = all[p.ID]
			if len(src.values) == 0 {
				notes = append(notes, textos.ProyectoBaseACopSinValores.T(en))
			}
		case Participation:
			if s.Community == nil {
				return src, nil, negar(accounts.KindConflict, textos.ProyectoBaseACopSinComunidad)
			}
			if src.caps, err = s.Community.OpenCapsOf(ctx, p.ID); err != nil {
				return src, nil, err
			}
			if src.claims, err = s.Community.ClaimSettingsOf(ctx, p.ID); err != nil {
				return src, nil, err
			}
		case Categories, Milestones, Reviews, Automations:
			more, err := s.readMore(ctx, c, org, k, &src)
			if err != nil {
				return src, nil, err
			}
			notes = append(notes, more...)
		}
	}
	return src, notes, nil
}

// Run dice qué cambiaría en cada destino y, con apply, lo cambia. Lo que se ve antes no se guarda: al aplicar se vuelve a
// leer todo y a comprobar los permisos. El fallo de un proyecto no para a los demás. El error devuelto es de la petición
// entera, y entonces no se tocó nada.
func (s *Service) Run(ctx context.Context, c accounts.Caller, org store.Organization, req Request, apply bool) (Report, error) {
	rep := Report{Applied: apply}
	if err := s.member(ctx, c, org); err != nil {
		return rep, err
	}
	en := enEspanol
	if req.Traducir {
		en = hablar(ctx)
	}
	var kinds []Kind
	for _, k := range Kinds {
		if slices.Contains(req.Kinds, k) {
			kinds = append(kinds, k)
		}
	}
	for _, k := range req.Kinds {
		if !slices.Contains(Kinds, k) {
			return rep, refuse(accounts.KindInvalid, textos.ProyectoBaseACopNoEsAjuste.T(en, string(k)))
		}
	}
	if len(kinds) == 0 {
		return rep, negar(accounts.KindInvalid, textos.ProyectoBaseACopEligeQue)
	}
	var targets []string
	for _, t := range req.Targets {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" && !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return rep, negar(accounts.KindInvalid, textos.ProyectoBaseACopEligeDestino)
	}
	if len(targets) > MaxProjects {
		return rep, refuse(accounts.KindInvalid, textos.ProyectoBaseACopMuchosDestinos.T(en, MaxProjects, len(targets)))
	}
	from := strings.ToLower(strings.TrimSpace(req.Source))
	var excluded []string
	if !c.Actor.IsHuman() {
		if err := s.agentMay(ctx, en, c, org, from, targets); err != nil {
			return rep, err
		}
		if i := slices.Index(kinds, Sections); i >= 0 && !c.Actor.Token.Permissions[authz.ProjectSections] {
			kinds = slices.Delete(kinds, i, i+1)
			excluded = append(excluded, textos.ProyectoBaseACopSinSecciones.T(en))
		}
		if i := slices.Index(kinds, Participation); i >= 0 {
			kinds = slices.Delete(kinds, i, i+1)
			excluded = append(excluded, textos.ProyectoBaseACopTopesPersonas.T(en))
		}
	}
	if !inSession(c) && slices.ContainsFunc(kinds, Kind.Swarm) {
		kinds = slices.DeleteFunc(kinds, Kind.Swarm)
		excluded = append(excluded, textos.ProyectoBaseACopEnjambreWeb.T(en))
	}
	src, notes, err := s.readSource(ctx, en, c, org, from, kinds)
	if err != nil {
		return rep, err
	}
	rep.Source, rep.Notes = src.p.Slug, append(excluded, notes...)
	for _, slug := range targets {
		rep.Results = append(rep.Results, s.one(ctx, c, org, src, slug, kinds, req.TurnOn[slug], apply))
	}
	return rep, nil
}

var openness = map[string]int{authz.VisPrivate: 0, authz.VisInternal: 1, authz.VisPublic: 2}

func (s *Service) one(ctx context.Context, c accounts.Caller, org store.Organization, src source, slug string, kinds []Kind, announced []secciones.Section, apply bool) Result {
	res := Result{Slug: slug, lengua: src.en}
	p, err := s.project(ctx, c, org, slug)
	if err != nil {
		res.Error = reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerProyecto, err)
		return res
	}
	res.Slug, res.Name = p.Slug, p.Name
	switch {
	case p.ID == src.p.ID:
		res.Error = textos.ProyectoBaseACopEsElOrigen.T(res.en())
	case !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)):
		res.Error = textos.ProyectoBaseACopNoAdministras.T(res.en())
	case p.ArchivedAt.Valid:
		res.Error = textos.ProyectoBaseACopArchivado.T(res.en())
	case p.JigdDoubtMs != nil:
		res.Error = textos.ProyectoBaseACopDestinoEnDuda.T(res.en())
	}
	if res.Error != "" {
		return res
	}
	named := func(k Kind) bool { return k == Labels || k == Autolinks || k == Categories || k == Milestones }
	if openness[p.Visibility] > openness[src.p.Visibility] && slices.ContainsFunc(kinds, named) {
		res.Warning = textos.ProyectoBaseACopSeVeMas.T(res.en())
	}
	for _, k := range kinds {
		changed, skipped, failed := len(res.Changes), len(res.Skipped), len(res.Failed)
		switch k {
		case Labels:
			s.copyLabels(ctx, convProject(org, p), src.labels, apply, &res)
		case Sections:
			s.copySections(ctx, c, src.p, p, announced, apply, &res)
		case Autolinks:
			s.copyAutolinks(ctx, c, p, src.links, apply, &res)
		case Properties:
			s.copyProperties(ctx, c, org, src, p, apply, &res)
		case Participation:
			s.copyParticipation(ctx, c, org, src, p, apply, &res)
		case Categories:
			s.copyCategories(ctx, c, org, src.cats, p, apply, &res)
		case Milestones:
			s.copyMilestones(ctx, c, org, src.miles, p, apply, &res)
		case Reviews:
			s.copyReviews(ctx, c, src.reviews, p, apply, &res)
		case Automations:
			s.copyAutomations(ctx, c, org, src, p, apply, &res)
		case QueueLimits:
			s.copyQueue(ctx, c, org, src, p, kinds, apply, &res)
		case QueueClash: // con el plazo y los topes va en la misma escritura
			if !slices.Contains(kinds, QueueLimits) {
				s.copyQueue(ctx, c, org, src, p, kinds, apply, &res)
			}
		case QuestionLimits:
			s.copyQuestions(ctx, c, org, src, p, apply, &res)
		case StallAlerts:
			s.copyStalls(ctx, c, org, src, p, apply, &res)
		}
		part := Part{Kind: k, Changed: len(res.Changes) - changed, Skipped: len(res.Skipped) - skipped, Failed: len(res.Failed) - failed}
		if part.Changed+part.Skipped+part.Failed > 0 {
			res.Parts = append(res.Parts, part)
		}
	}
	// Cada servicio audita lo suyo como a mano; las etiquetas no dejan rastro a mano, y esto dice además de dónde vino.
	if apply && len(res.Changes) > 0 {
		audit.New(s.Q).Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.ProjectSettingsCopied, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"origen": src.p.Slug, "cambios": res.anotado}}.By(c.Actor))
	}
	return res
}

// step anota un cambio; al aplicar, primero lo hace.
func (res *Result) step(ctx context.Context, apply bool, what frase, do func() error) {
	if apply {
		if err := do(); err != nil {
			res.Failed = append(res.Failed, what(res.en())+". "+reason(ctx, res.en(), textos.ProyectoBaseACopAlCambiarlo, err))
			return
		}
	}
	res.cambia(what)
}

// reason es lo que se le dice a la persona, en el idioma de en, de un fallo; lo que no sea suyo va al registro del servidor.
func reason(ctx, en context.Context, what idioma.Texto, err error) string {
	var ae *accounts.Error
	if errors.As(err, &ae) {
		var traducido interface{ Texto() idioma.Texto }
		if errors.As(err, &traducido) {
			return traducido.Texto().T(en)
		}
		return ae.Msg
	}
	if msg, ok := userMessage(en, err); ok {
		return msg
	}
	for _, known := range []error{labels.ErrTaken, labels.ErrName, labels.ErrColor, labels.ErrDesc, labels.ErrNotFound} {
		if errors.Is(err, known) {
			return enSuIdioma(en, known)
		}
	}
	slog.ErrorContext(ctx, "copiar ajustes", "paso", what.En(idioma.ES), "error", err)
	return textos.ProyectoBaseACopFalloAl.T(en, what.T(en))
}

// enSuIdioma es err como se enseña en el idioma de en; en español, su mensaje entero.
func enSuIdioma(en context.Context, err error) string {
	if idioma.Actual(en) == idioma.ES {
		return err.Error()
	}
	return idioma.Mensaje(en, err)
}

// copyLabels añade las que faltan y pone color y descripción del origen a las que se llaman igual. No borra ninguna.
func (s *Service) copyLabels(ctx context.Context, dst conv.Project, want []labels.Label, apply bool, res *Result) {
	have, err := s.Labels.Effective(ctx, dst)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDeEtiquetas, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerEtiquetas, err))
		return
	}
	byName := map[string]labels.Label{}
	for _, l := range have {
		byName[strings.ToLower(l.Name)] = l
	}
	for _, l := range want {
		in := labels.Input{Name: l.Name, Color: l.Color, Description: l.Description}
		create := func() error {
			_, err := s.Labels.Create(ctx, dst, false, in)
			return err
		}
		cur, found := byName[strings.ToLower(l.Name)]
		var diff []frase
		if found && !strings.EqualFold(cur.Color, l.Color) {
			diff = append(diff, func(en context.Context) string { return textos.ProyectoBaseACopColor.T(en, cur.Color, l.Color) })
		}
		if found && cur.Description != l.Description {
			diff = append(diff, func(en context.Context) string {
				return textos.ProyectoBaseACopDescripcion.T(en, cur.Description, l.Description)
			})
		}
		junto := func(en context.Context) string {
			parts := make([]string, len(diff))
			for i, d := range diff {
				parts[i] = d(en)
			}
			return strings.Join(parts, ", ")
		}
		switch {
		case !found:
			res.step(ctx, apply, func(en context.Context) string { return textos.ProyectoBaseACopEtiqNueva.T(en, l.Name, l.Color) }, create)
		case len(diff) == 0:
		case cur.Inherited && cur.Uses > 0:
			// Una propia con el mismo nombre taparía la de la organización, y lo ya etiquetado dejaría de salir con ella.
			res.Skipped = append(res.Skipped, textos.ProyectoBaseACopEtiqDeOrg.T(res.en(), cur.Name, int(cur.Uses)))
		case cur.Inherited:
			res.step(ctx, apply, func(en context.Context) string { return textos.ProyectoBaseACopEtiqPropia.T(en, l.Name, junto(en)) }, create)
		default:
			in.Name = cur.Name
			res.step(ctx, apply, func(en context.Context) string { return textos.ProyectoBaseACopEtiqCambia.T(en, cur.Name, junto(en)) }, func() error {
				_, err := s.Labels.Update(ctx, dst, cur.ID, in)
				return err
			})
		}
	}
}

// seccion es cómo se llama una sección en el idioma de ctx.
func seccion(ctx context.Context, sec secciones.Section) string {
	switch sec {
	case secciones.Issues:
		return textos.ProyectoBaseACopSeccionIssues.T(ctx)
	case secciones.Wiki:
		return textos.ProyectoBaseACopSeccionWiki.T(ctx)
	case secciones.Discussions:
		return textos.ProyectoBaseACopSeccionDiscus.T(ctx)
	}
	return sec.Name()
}

// copySections deja encendidas y apagadas las mismas secciones que el origen. Apagar no borra nada. Al aplicar, una que aquí
// está apagada solo se enciende si estaba entre las avisadas.
func (s *Service) copySections(ctx context.Context, c accounts.Caller, from, p store.Project, announced []secciones.Section, apply bool, res *Result) {
	list := []secciones.Section{secciones.Issues, secciones.Wiki, secciones.Discussions}
	agent := !c.Actor.IsHuman()
	if agent && !s.Authz.Can(ctx, c.Actor, authz.ProjectSections, authz.ProjectRes(p)) {
		res.Skipped = append(res.Skipped, textos.ProyectoBaseACopSeccionesPoder.T(res.en()))
		return
	}
	var lines []frase
	var turnsOn []secciones.Section
	linea := func(t idioma.Con1[string], sec secciones.Section) frase {
		return func(en context.Context) string { return t.T(en, seccion(en, sec)) }
	}
	off := map[secciones.Section]bool{} // cómo queda cada una
	for _, sec := range list {
		was, want := secciones.Off(p, sec), secciones.Off(from, sec)
		off[sec] = want
		switch {
		case was == want:
		case want:
			lines = append(lines, linea(textos.ProyectoBaseACopSeApaga, sec))
		case apply && !slices.Contains(announced, sec):
			off[sec] = true
			res.Skipped = append(res.Skipped, linea(textos.ProyectoBaseACopSigueSinAviso, sec)(res.en()))
		default:
			if agent {
				hidden, err := s.Accounts.HasHiddenContent(ctx, p, sec)
				if err != nil {
					res.falla(textos.ProyectoBaseACopDeSecciones, reason(ctx, res.en(), textos.ProyectoBaseACopAlMirarSeccion, err))
					return
				}
				if hidden {
					off[sec] = true
					res.Skipped = append(res.Skipped, linea(textos.ProyectoBaseACopSigueConCosas, sec)(res.en()))
					continue
				}
			}
			lines = append(lines, linea(textos.ProyectoBaseACopSeEnciende, sec))
			turnsOn = append(turnsOn, sec)
		}
	}
	// La solo lectura también se copia: se compara aparte, porque no enciende ni apaga nada.
	for _, l := range []struct {
		sec       secciones.Section
		was, want bool
	}{{secciones.Wiki, p.WikiReadOnly, from.WikiReadOnly}, {secciones.Discussions, p.DiscussionsReadOnly, from.DiscussionsReadOnly}} {
		switch {
		case l.was == l.want:
		case l.want:
			lines = append(lines, linea(textos.ProyectoBaseACopSoloLectura, l.sec))
		default:
			lines = append(lines, linea(textos.ProyectoBaseACopVuelveAEscribir, l.sec))
		}
	}
	if len(lines) == 0 {
		return
	}
	if apply {
		if _, err := s.Accounts.SaveProjectSections(ctx, c, p, !off[secciones.Issues], !off[secciones.Wiki], !off[secciones.Discussions],
			from.WikiReadOnly, from.DiscussionsReadOnly); err != nil {
			res.falla(textos.ProyectoBaseACopDeSecciones, reason(ctx, res.en(), textos.ProyectoBaseACopAlCambiarSecc, err))
			return
		}
	}
	res.cambia(lines...)
	res.TurnsOn = turnsOn
}

// copyAutolinks añade las referencias que faltan y cambia la dirección de las que usan el mismo prefijo. No quita ninguna.
func (s *Service) copyAutolinks(ctx context.Context, c accounts.Caller, p store.Project, want []store.ListProjectAutolinksRow, apply bool, res *Result) {
	if len(want) == 0 {
		return
	}
	have, err := s.Accounts.ProjectAutolinks(ctx, c, p)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDeReferencias, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerReferencias, err))
		return
	}
	count := len(have)
	for _, l := range want {
		i := slices.IndexFunc(have, func(x store.ListProjectAutolinksRow) bool { return x.Prefix == l.Prefix })
		add := func() error {
			_, err := s.Accounts.AddProjectAutolink(ctx, c, p, l.Prefix, l.UrlTemplate)
			return err
		}
		switch {
		case i < 0 && count >= md.MaxAutolinks:
			res.Skipped = append(res.Skipped, textos.ProyectoBaseACopRefNoCabe.T(res.en(), l.Prefix, md.MaxAutolinks))
		case i < 0:
			count++
			res.step(ctx, apply, func(en context.Context) string { return textos.ProyectoBaseACopRefNueva.T(en, l.Prefix, l.UrlTemplate) }, add)
		case have[i].UrlTemplate == l.UrlTemplate:
		default:
			old := have[i]
			// Se cambia como a mano: se quita y se añade. Si la nueva no entra, vuelve la que había.
			cambio := func(en context.Context) string {
				return textos.ProyectoBaseACopRefCambia.T(en, l.Prefix, old.UrlTemplate, l.UrlTemplate)
			}
			res.step(ctx, apply, cambio, func() error {
				if err := s.Accounts.RemoveProjectAutolink(ctx, c, p, old.ID); err != nil {
					return err
				}
				err := add()
				if err == nil {
					return nil
				}
				if _, back := s.Accounts.AddProjectAutolink(ctx, c, p, old.Prefix, old.UrlTemplate); back != nil {
					slog.ErrorContext(ctx, "copiar ajustes: no se pudo reponer una referencia", "proyecto", p.Slug, "prefijo", old.Prefix, "error", back)
					return refuse(accounts.KindConflict, textos.ProyectoBaseACopRefPerdida.T(res.en(), old.UrlTemplate))
				}
				return err
			})
		}
	}
}

// copyProperties pone los valores que tiene el origen. Lo que el origen no tiene se deja como está en el destino.
func (s *Service) copyProperties(ctx context.Context, c accounts.Caller, org store.Organization, src source, p store.Project, apply bool, res *Result) {
	if len(src.values) == 0 {
		return
	}
	all, err := accounts.ProjectPropertyValues(ctx, s.Q, org.ID, []uuid.UUID{p.ID})
	if err != nil {
		res.falla(textos.ProyectoBaseACopDePropiedades, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerPropiedades, err))
		return
	}
	changes := map[uuid.UUID]string{}
	var lines []frase
	for _, d := range src.props {
		v, old := src.values[d.ID], all[p.ID][d.ID]
		if v == "" || v == old {
			continue
		}
		changes[d.ID] = v
		if old == "" {
			lines = append(lines, func(en context.Context) string { return textos.ProyectoBaseACopPropNueva.T(en, d.Name, v) })
		} else {
			lines = append(lines, func(en context.Context) string { return textos.ProyectoBaseACopPropCambia.T(en, d.Name, old, v) })
		}
	}
	if len(changes) == 0 {
		return
	}
	if apply {
		if err := s.Accounts.SetProjectProperties(ctx, c, p, changes); err != nil {
			res.falla(textos.ProyectoBaseACopDePropiedades, reason(ctx, res.en(), textos.ProyectoBaseACopAlPonerPropied, err))
			return
		}
	}
	res.cambia(lines...)
}

// copyParticipation deja los topes de abiertos y apartar tareas como en el origen. Quitar un tope o apagar no borra nada.
// Solo llega aquí una persona con los ajustes del destino; se audita como a mano.
func (s *Service) copyParticipation(ctx context.Context, c accounts.Caller, org store.Organization, src source, p store.Project, apply bool, res *Result) {
	caps, err := s.Community.OpenCapsOf(ctx, p.ID)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDeTopes, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerTopes, err))
		return
	}
	claims, err := s.Community.ClaimSettingsOf(ctx, p.ID)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDeApartar, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerAjustes, err))
		return
	}
	by, err := s.Q.GetUser(ctx, c.Actor.ID)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDeParticipacion, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerCuenta, err))
		return
	}
	log := func(action string, detail map[string]any) {
		audit.New(s.Q).Log(ctx, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), IP: c.IP, Detail: detail}.By(c.Actor))
	}
	if want := src.caps; want != caps {
		line := func(en context.Context) string {
			text := func(n int) string {
				if n == 0 {
					return textos.ProyectoBaseACopSinTope.T(en)
				}
				return fmt.Sprint(n)
			}
			return textos.ProyectoBaseACopTopesAbiertos.T(en, text(int(want.Issues)), text(int(want.Proposals)), text(int(want.Discussions)))
		}
		res.step(ctx, apply, line, func() error {
			if err := s.Community.SetOpenCaps(ctx, p, by, want); err != nil {
				return err
			}
			log("moderation.open_caps.set", map[string]any{"issues": want.Issues, "propuestas": want.Proposals, "discusiones": want.Discussions})
			return nil
		})
	}
	// Apagado en los dos, los días y el tope dan igual.
	if want := src.claims; want != claims && (want.Enabled || claims.Enabled) {
		line := frase(textos.ProyectoBaseACopApartarApagado.T)
		if want.Enabled {
			line = func(en context.Context) string {
				return textos.ProyectoBaseACopApartarEncendido.T(en, int(want.Days), int(want.PerPerson))
			}
		}
		res.step(ctx, apply, line, func() error {
			if err := s.Community.SetClaimSettings(ctx, p, by, want); err != nil {
				return err
			}
			log("issue.claim.settings", map[string]any{"activo": want.Enabled, "dias": want.Days, "tope": want.PerPerson})
			return nil
		})
	}
}
