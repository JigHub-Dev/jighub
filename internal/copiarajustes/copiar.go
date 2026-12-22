// Package copiarajustes aplica ajustes de un proyecto a otros de la misma organización (docs/diseno/copiar-ajustes.md):
// etiquetas, secciones encendidas, referencias automáticas y valores de propiedades. No escribe nada por su cuenta: usa el
// servicio de cada ajuste, con los permisos de quien lo pide en cada proyecto, comprobados al aplicar.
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
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/secciones"
	"jighub/internal/store"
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
)

// Kinds son todos, en el orden en que se muestran y se aplican.
var Kinds = []Kind{Labels, Sections, Autolinks, Properties}

// Name es cómo se llama en pantalla.
func (k Kind) Name() string {
	switch k {
	case Labels:
		return "Etiquetas de issue"
	case Sections:
		return "Secciones encendidas y apagadas"
	case Autolinks:
		return "Referencias automáticas"
	case Properties:
		return "Valores de las propiedades"
	}
	return string(k)
}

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
	// Error es por qué no se tocó el proyecto.
	Error string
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
}

var errNoProject = &accounts.Error{Kind: accounts.KindNotFound, Msg: "No existe ese proyecto o no tienes acceso."}

func refuse(kind accounts.Kind, format string, a ...any) error {
	return &accounts.Error{Kind: kind, Msg: fmt.Sprintf(format, a...)}
}

// member dice si quien pide es una persona de la organización. A quien no lo es no se le dice ni que exista.
func (s *Service) member(ctx context.Context, c accounts.Caller, org store.Organization) error {
	role, err := s.Authz.OrgRole(ctx, c.Actor, org.ID)
	if err != nil {
		return err
	}
	if c.Actor.IsAnonymous() || role == authz.RoleNone {
		return refuse(accounts.KindNotFound, "No existe esa organización o no tienes acceso.")
	}
	if !c.Actor.IsHuman() {
		return refuse(accounts.KindForbidden, "Los ajustes los copia una persona, no un agente.")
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
	p      store.Project
	labels []labels.Label
	links  []store.ListProjectAutolinksRow
	props  []store.OrgProperty
	values map[uuid.UUID]string
}

func convProject(org store.Organization, p store.Project) conv.Project {
	return conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}
}

func (s *Service) readSource(ctx context.Context, c accounts.Caller, org store.Organization, slug string, kinds []Kind) (source, []string, error) {
	var src source
	var notes []string
	p, err := s.project(ctx, c, org, slug)
	if err != nil {
		return src, nil, err
	}
	if p.JigdDoubtMs != nil {
		return src, nil, refuse(accounts.KindConflict, "En el proyecto de origen falta decidir qué proyecto de jig es.")
	}
	src.p = p
	for _, k := range kinds {
		switch k {
		case Labels:
			if src.labels, err = s.Labels.Effective(ctx, convProject(org, p)); err != nil {
				return src, nil, err
			}
			if len(src.labels) > MaxLabels {
				return src, nil, refuse(accounts.KindInvalid, "El origen tiene %d etiquetas; se copian como mucho %d.", len(src.labels), MaxLabels)
			}
			if len(src.labels) == 0 {
				notes = append(notes, "El origen no tiene etiquetas.")
			}
		case Autolinks:
			if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
				return src, nil, refuse(accounts.KindForbidden, "Las referencias automáticas solo las ve quien administra el proyecto, y no administras %s.", p.Slug)
			}
			if src.links, err = s.Accounts.ProjectAutolinks(ctx, c, p); err != nil {
				return src, nil, err
			}
			if len(src.links) == 0 {
				notes = append(notes, "El origen no tiene referencias automáticas.")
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
				notes = append(notes, "El origen no tiene valores de propiedades.")
			}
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
	var kinds []Kind
	for _, k := range Kinds {
		if slices.Contains(req.Kinds, k) {
			kinds = append(kinds, k)
		}
	}
	for _, k := range req.Kinds {
		if !slices.Contains(Kinds, k) {
			return rep, refuse(accounts.KindInvalid, "«%s» no es un ajuste que se pueda copiar.", k)
		}
	}
	if len(kinds) == 0 {
		return rep, refuse(accounts.KindInvalid, "Elige al menos qué copiar.")
	}
	var targets []string
	for _, t := range req.Targets {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" && !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return rep, refuse(accounts.KindInvalid, "Elige al menos un proyecto de destino.")
	}
	if len(targets) > MaxProjects {
		return rep, refuse(accounts.KindInvalid, "Como mucho %d proyectos a la vez; elegiste %d. Repite con el resto.", MaxProjects, len(targets))
	}
	src, notes, err := s.readSource(ctx, c, org, strings.ToLower(strings.TrimSpace(req.Source)), kinds)
	if err != nil {
		return rep, err
	}
	rep.Source, rep.Notes = src.p.Slug, notes
	for _, slug := range targets {
		rep.Results = append(rep.Results, s.one(ctx, c, org, src, slug, kinds, req.TurnOn[slug], apply))
	}
	return rep, nil
}

var openness = map[string]int{authz.VisPrivate: 0, authz.VisInternal: 1, authz.VisPublic: 2}

func (s *Service) one(ctx context.Context, c accounts.Caller, org store.Organization, src source, slug string, kinds []Kind, announced []secciones.Section, apply bool) Result {
	res := Result{Slug: slug}
	p, err := s.project(ctx, c, org, slug)
	if err != nil {
		res.Error = reason(ctx, "leer el proyecto", err)
		return res
	}
	res.Slug, res.Name = p.Slug, p.Name
	switch {
	case p.ID == src.p.ID:
		res.Error = "Es el proyecto de origen."
	case !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)):
		res.Error = "No administras este proyecto: hace falta el rol de mantenedor."
	case p.ArchivedAt.Valid:
		res.Error = "Está archivado: es de solo lectura."
	case p.JigdDoubtMs != nil:
		res.Error = "Falta decidir qué proyecto de jig es: entra en su página."
	}
	if res.Error != "" {
		return res
	}
	if openness[p.Visibility] > openness[src.p.Visibility] && (slices.Contains(kinds, Labels) || slices.Contains(kinds, Autolinks)) {
		res.Warning = "Lo ve más gente que el origen: los nombres de etiquetas y las direcciones de las referencias que se copien se verán aquí."
	}
	for _, k := range kinds {
		switch k {
		case Labels:
			s.copyLabels(ctx, convProject(org, p), src.labels, apply, &res)
		case Sections:
			s.copySections(ctx, c, src.p, p, announced, apply, &res)
		case Autolinks:
			s.copyAutolinks(ctx, c, p, src.links, apply, &res)
		case Properties:
			s.copyProperties(ctx, c, org, src, p, apply, &res)
		}
	}
	// Cada servicio audita lo suyo como a mano; las etiquetas no dejan rastro a mano, y esto dice además de dónde vino.
	if apply && len(res.Changes) > 0 {
		audit.New(s.Q).Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.ProjectSettingsCopied, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"origen": src.p.Slug, "cambios": res.Changes}}.By(c.Actor))
	}
	return res
}

// step anota un cambio; al aplicar, primero lo hace.
func (res *Result) step(ctx context.Context, apply bool, what string, do func() error) {
	if apply {
		if err := do(); err != nil {
			res.Failed = append(res.Failed, what+". "+reason(ctx, "cambiarlo", err))
			return
		}
	}
	res.Changes = append(res.Changes, what)
}

// reason es lo que se le dice a la persona de un fallo; lo que no sea suyo va al registro del servidor.
func reason(ctx context.Context, what string, err error) string {
	var ae *accounts.Error
	if errors.As(err, &ae) {
		return ae.Msg
	}
	for _, known := range []error{labels.ErrTaken, labels.ErrName, labels.ErrColor, labels.ErrDesc, labels.ErrNotFound} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	slog.ErrorContext(ctx, "copiar ajustes", "paso", what, "error", err)
	return "Fallo interno al " + what + ". Compruébalo antes de repetirlo."
}

// copyLabels añade las que faltan y pone color y descripción del origen a las que se llaman igual. No borra ninguna.
func (s *Service) copyLabels(ctx context.Context, dst conv.Project, want []labels.Label, apply bool, res *Result) {
	have, err := s.Labels.Effective(ctx, dst)
	if err != nil {
		res.Failed = append(res.Failed, "Etiquetas: "+reason(ctx, "leer las etiquetas", err))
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
		var diff []string
		if found && !strings.EqualFold(cur.Color, l.Color) {
			diff = append(diff, fmt.Sprintf("color #%s → #%s", cur.Color, l.Color))
		}
		if found && cur.Description != l.Description {
			diff = append(diff, fmt.Sprintf("descripción «%s» → «%s»", cur.Description, l.Description))
		}
		switch {
		case !found:
			res.step(ctx, apply, fmt.Sprintf("Etiqueta «%s»: nueva, color #%s", l.Name, l.Color), create)
		case len(diff) == 0:
		case cur.Inherited && cur.Uses > 0:
			// Una propia con el mismo nombre taparía la de la organización, y lo ya etiquetado dejaría de salir con ella.
			res.Skipped = append(res.Skipped, fmt.Sprintf("Etiqueta «%s»: es la de la organización y aquí está puesta %d veces; una propia la separaría de lo ya etiquetado.", cur.Name, cur.Uses))
		case cur.Inherited:
			res.step(ctx, apply, fmt.Sprintf("Etiqueta «%s»: propia del proyecto en lugar de la de la organización (%s)", l.Name, strings.Join(diff, ", ")), create)
		default:
			in.Name = cur.Name
			res.step(ctx, apply, fmt.Sprintf("Etiqueta «%s»: %s", cur.Name, strings.Join(diff, ", ")), func() error {
				_, err := s.Labels.Update(ctx, dst, cur.ID, in)
				return err
			})
		}
	}
}

// copySections deja encendidas y apagadas las mismas secciones que el origen. Apagar no borra nada. Al aplicar, una que aquí
// está apagada solo se enciende si estaba entre las avisadas.
func (s *Service) copySections(ctx context.Context, c accounts.Caller, from, p store.Project, announced []secciones.Section, apply bool, res *Result) {
	list := []secciones.Section{secciones.Issues, secciones.Wiki, secciones.Discussions}
	var lines []string
	var turnsOn []secciones.Section
	off := map[secciones.Section]bool{} // cómo queda cada una
	for _, sec := range list {
		was, want := secciones.Off(p, sec), secciones.Off(from, sec)
		off[sec] = want
		switch {
		case was == want:
		case want:
			lines = append(lines, "Sección "+sec.Name()+": se apaga (no se borra nada)")
		case apply && !slices.Contains(announced, sec):
			off[sec] = true
			res.Skipped = append(res.Skipped, "Sección "+sec.Name()+": sigue apagada. Encenderla no estaba avisado (si algo cambió desde la vista previa, vuelve a ver qué cambia).")
		default:
			lines = append(lines, "Sección "+sec.Name()+": se enciende")
			turnsOn = append(turnsOn, sec)
		}
	}
	if len(lines) == 0 {
		return
	}
	if apply {
		if _, err := s.Accounts.SetProjectSections(ctx, c, p, !off[secciones.Issues], !off[secciones.Wiki], !off[secciones.Discussions]); err != nil {
			res.Failed = append(res.Failed, "Secciones: "+reason(ctx, "cambiar las secciones", err))
			return
		}
	}
	res.Changes = append(res.Changes, lines...)
	res.TurnsOn = turnsOn
}

// copyAutolinks añade las referencias que faltan y cambia la dirección de las que usan el mismo prefijo. No quita ninguna.
func (s *Service) copyAutolinks(ctx context.Context, c accounts.Caller, p store.Project, want []store.ListProjectAutolinksRow, apply bool, res *Result) {
	if len(want) == 0 {
		return
	}
	have, err := s.Accounts.ProjectAutolinks(ctx, c, p)
	if err != nil {
		res.Failed = append(res.Failed, "Referencias automáticas: "+reason(ctx, "leer las referencias", err))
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
			res.Skipped = append(res.Skipped, fmt.Sprintf("Referencia %s: no cabe, el proyecto ya tiene %d, que son el máximo.", l.Prefix, md.MaxAutolinks))
		case i < 0:
			count++
			res.step(ctx, apply, fmt.Sprintf("Referencia %s: nueva, hacia %s", l.Prefix, l.UrlTemplate), add)
		case have[i].UrlTemplate == l.UrlTemplate:
		default:
			old := have[i]
			// Se cambia como a mano: se quita y se añade. Si la nueva no entra, vuelve la que había.
			res.step(ctx, apply, fmt.Sprintf("Referencia %s: cambia de %s a %s", l.Prefix, old.UrlTemplate, l.UrlTemplate), func() error {
				if err := s.Accounts.RemoveProjectAutolink(ctx, c, p, old.ID); err != nil {
					return err
				}
				err := add()
				if err == nil {
					return nil
				}
				if _, back := s.Accounts.AddProjectAutolink(ctx, c, p, old.Prefix, old.UrlTemplate); back != nil {
					slog.ErrorContext(ctx, "copiar ajustes: no se pudo reponer una referencia", "proyecto", p.Slug, "prefijo", old.Prefix, "error", back)
					return refuse(accounts.KindConflict, "Se quitó la que había (%s) y no se pudo poner ninguna: añádela en los ajustes del proyecto.", old.UrlTemplate)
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
		res.Failed = append(res.Failed, "Propiedades: "+reason(ctx, "leer las propiedades", err))
		return
	}
	changes := map[uuid.UUID]string{}
	var lines []string
	for _, d := range src.props {
		v, old := src.values[d.ID], all[p.ID][d.ID]
		if v == "" || v == old {
			continue
		}
		changes[d.ID] = v
		if old == "" {
			lines = append(lines, fmt.Sprintf("Propiedad «%s»: «%s»", d.Name, v))
		} else {
			lines = append(lines, fmt.Sprintf("Propiedad «%s»: «%s» → «%s»", d.Name, old, v))
		}
	}
	if len(changes) == 0 {
		return
	}
	if apply {
		if err := s.Accounts.SetProjectProperties(ctx, c, p, changes); err != nil {
			res.Failed = append(res.Failed, "Propiedades: "+reason(ctx, "poner las propiedades", err))
			return
		}
	}
	res.Changes = append(res.Changes, lines...)
}
