package copiarajustes

// Categorías de discusión, hitos abiertos, reglas de revisión y automatizaciones. Cada una pide en el destino lo mismo que
// crearla a mano y en el origen lo mismo que leerla, y ninguna pisa lo que el destino ya tiene: se añade lo que falta y las
// reglas de revisión solo se endurecen. Los tipos de issue y los tableros son de la organización: ya valen en todos sus
// proyectos y no hay nada que copiar.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// MaxMilestones es cuántos hitos abiertos puede tener el origen para copiarlos.
const MaxMilestones = 50

// reviewRules son las reglas de revisión propias de un proyecto, sin lo que exige su organización.
type reviewRules struct {
	v        proposals.ReviewSettings
	resolved bool
	labels   string
	reminder int
	stale    proposals.StaleSettings
}

// defaultStale es el cierre por falta de movimiento de un proyecto que no lo ha configurado.
var defaultStale = proposals.StaleSettings{Enabled: true, Days: proposals.DefaultStaleDays, CloseDays: proposals.DefaultStaleCloseDays}

// userMessage es el texto de un fallo de estos servicios que se le puede decir a quien pide.
func userMessage(err error) (string, bool) {
	if community.IsUser(err) || proposals.IsUserError(err) || automations.UserError(err) ||
		errors.Is(err, issues.ErrMilestoneDup) || errors.Is(err, issues.ErrMilestoneTit) || errors.Is(err, proposals.ErrAgentRelaxReview) {
		return err.Error(), true
	}
	return "", false
}

// categories son las de un proyecto. Las que nadie ha visto todavía son las de fábrica: mirar no las escribe.
func (s *Service) categories(ctx context.Context, p store.Project) ([]store.DiscussionCategory, error) {
	cs, err := s.Q.ListDiscussionCategories(ctx, p.ID)
	if err != nil || len(cs) > 0 {
		return cs, err
	}
	for _, d := range community.DefaultCategories {
		cs = append(cs, store.DiscussionCategory{Slug: d.Slug, Name: d.Name, Description: d.Description, Kind: d.Kind, Position: d.Position})
	}
	return cs, nil
}

func (s *Service) readReviews(ctx context.Context, p store.Project) (r reviewRules, err error) {
	if r.v, err = s.Proposals.ProjectReviewSettings(ctx, p); err != nil {
		return r, err
	}
	if r.resolved, err = s.Proposals.ProjectRequiresResolved(ctx, p); err != nil {
		return r, err
	}
	if r.labels, err = s.Proposals.LabelRules(ctx, p); err != nil {
		return r, err
	}
	if r.reminder, err = s.Proposals.ReviewReminderDays(ctx, p); err != nil {
		return r, err
	}
	r.stale, err = s.Proposals.StaleSettings(ctx, p)
	return r, err
}

// readMore lee del origen lo de un ajuste de este archivo, con los permisos de leerlo allí.
func (s *Service) readMore(ctx context.Context, c accounts.Caller, org store.Organization, k Kind, src *source) (notes []string, err error) {
	p := src.p
	switch k {
	case Categories:
		if s.Community == nil {
			return nil, refuse(accounts.KindConflict, "La capa de comunidad no está disponible.")
		}
		if !p.DiscussionsOn {
			return []string{"El origen tiene las discusiones apagadas: no se copian categorías."}, nil
		}
		all, err := s.categories(ctx, p)
		if err != nil {
			return nil, err
		}
		for _, x := range all {
			if !x.Archived {
				src.cats = append(src.cats, x)
			}
		}
	case Milestones:
		if s.Issues == nil {
			return nil, refuse(accounts.KindConflict, "Los issues no están disponibles.")
		}
		if p.IssuesOff {
			return []string{"El origen tiene los issues apagados: no se copian hitos."}, nil
		}
		all, err := s.Issues.Milestones(ctx, convProject(org, p))
		if err != nil {
			return nil, err
		}
		for _, m := range all {
			if m.State == "open" {
				src.miles = append(src.miles, m)
			}
		}
		if len(src.miles) > MaxMilestones {
			return nil, refuse(accounts.KindInvalid, "El origen tiene %d hitos abiertos; se copian como mucho %d.", len(src.miles), MaxMilestones)
		}
		if len(src.miles) == 0 {
			return []string{"El origen no tiene hitos abiertos."}, nil
		}
	case Reviews:
		if s.Proposals == nil {
			return nil, refuse(accounts.KindConflict, "Las propuestas no están disponibles.")
		}
		if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			return nil, refuse(accounts.KindForbidden, "Las reglas de revisión solo las ve quien administra el proyecto, y no administras %s.", p.Slug)
		}
		if src.reviews, err = s.readReviews(ctx, p); err != nil {
			return nil, err
		}
	case Automations:
		if s.Automation == nil {
			return nil, refuse(accounts.KindConflict, "Las automatizaciones no están disponibles.")
		}
		all, err := s.Automation.List(ctx, c.Actor, convProject(org, p))
		if errors.Is(err, automations.ErrForbidden) {
			return nil, refuse(accounts.KindForbidden, "Las automatizaciones solo las ve quien administra el proyecto, y no administras %s.", p.Slug)
		}
		if err != nil {
			return nil, err
		}
		off, people, broken := 0, 0, 0
		for _, r := range all {
			switch {
			case !r.Enabled:
				off++
			case r.Action == automations.ActionAssign:
				people++
			case r.Trigger == automations.TriggerLabeled && r.Label == "",
				r.Action == automations.ActionLabel && r.AddLabel == "",
				r.Action == automations.ActionMove && (r.Field == "" || r.Option == ""),
				r.Action == automations.ActionArchive && (r.Board == 0 || r.BoardTitle == ""):
				broken++
			default:
				src.rules = append(src.rules, r)
			}
		}
		if off > 0 {
			notes = append(notes, fmt.Sprintf("Automatizaciones del origen que están apagadas y no se copian: %d.", off))
		}
		if people > 0 {
			notes = append(notes, fmt.Sprintf("Automatizaciones que asignan personas y no se copian: %d. Créalas en cada proyecto.", people))
		}
		if broken > 0 {
			notes = append(notes, fmt.Sprintf("Automatizaciones que apuntan a algo que ya no existe o a un tablero que no ves: %d. No se copian.", broken))
		}
		if len(all) == 0 {
			notes = append(notes, "El origen no tiene automatizaciones.")
		}
	}
	return notes, nil
}

// actor es quien pide, como autor de lo que se escribe.
func (s *Service) actor(ctx context.Context, c accounts.Caller) (store.User, conv.Actor, error) {
	u, err := s.Q.GetUser(ctx, c.Actor.ID)
	if err != nil {
		return u, conv.Actor{}, err
	}
	if u.Kind == "agent" {
		return u, conv.Actor{Kind: "agent", UserID: &u.ID, Name: u.Handle}, nil
	}
	return u, conv.User(u.ID, u.Handle), nil
}

// copyCategories añade al final las categorías que faltan, por nombre. No renombra, ordena, archiva ni borra ninguna.
func (s *Service) copyCategories(ctx context.Context, c accounts.Caller, org store.Organization, want []store.DiscussionCategory, p store.Project, apply bool, res *Result) {
	if len(want) == 0 {
		return
	}
	// Las secciones van antes: si en esta misma copia se encienden, ya cuentan.
	if !p.DiscussionsOn && !slices.Contains(res.TurnsOn, secciones.Discussions) {
		res.Skipped = append(res.Skipped, "Categorías: las discusiones están apagadas aquí.")
		return
	}
	have, err := s.categories(ctx, p)
	if err != nil {
		res.Failed = append(res.Failed, "Categorías: "+reason(ctx, "leer las categorías", err))
		return
	}
	count := len(have)
	for _, x := range want {
		i := slices.IndexFunc(have, func(h store.DiscussionCategory) bool { return strings.EqualFold(h.Name, x.Name) })
		switch {
		case i >= 0 && (have[i].Kind != x.Kind || have[i].Archived || have[i].Description != x.Description):
			res.Skipped = append(res.Skipped, fmt.Sprintf("Categoría «%s»: aquí ya hay una con ese nombre; se queda como está.", have[i].Name))
		case i >= 0:
		case count >= community.MaxCategories:
			res.Skipped = append(res.Skipped, fmt.Sprintf("Categoría «%s»: no cabe, un proyecto admite %d.", x.Name, community.MaxCategories))
		default:
			count++
			res.step(ctx, apply, fmt.Sprintf("Categoría «%s»: nueva", x.Name), func() error {
				made, err := s.Community.CreateCategory(ctx, p.ID, x.Name, x.Description, x.Kind)
				if err != nil {
					return err
				}
				audit.New(s.Q).Log(ctx, audit.Event{OrgID: &org.ID, Action: "project.discussion.category", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.IP,
					Detail: map[string]any{"categoria": made.Slug}}.By(c.Actor))
				return nil
			})
		}
	}
}

// copyMilestones crea los hitos abiertos que faltan, por título, sin sus issues. Una fecha que ya pasó no se lleva.
func (s *Service) copyMilestones(ctx context.Context, c accounts.Caller, org store.Organization, want []issues.Milestone, p store.Project, apply bool, res *Result) {
	if len(want) == 0 {
		return
	}
	if p.IssuesOff && !slices.Contains(res.TurnsOn, secciones.Issues) {
		res.Skipped = append(res.Skipped, "Hitos: los issues están apagados aquí.")
		return
	}
	// Lo que pide crear un hito a mano.
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectLand, authz.ProjectRes(p)) {
		res.Skipped = append(res.Skipped, "Hitos: aquí no puedes crearlos (project.land).")
		return
	}
	cp := convProject(org, p)
	have, err := s.Issues.Milestones(ctx, cp)
	if err != nil {
		res.Failed = append(res.Failed, "Hitos: "+reason(ctx, "leer los hitos", err))
		return
	}
	_, by, err := s.actor(ctx, c)
	if err != nil {
		res.Failed = append(res.Failed, "Hitos: "+reason(ctx, "leer la cuenta", err))
		return
	}
	day := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Format("2006-01-02")
	}
	for _, m := range want {
		in := issues.MilestoneInput{Title: m.Title, Description: m.Description, Due: day(m.Due)}
		line := fmt.Sprintf("Hito «%s»: nuevo", m.Title)
		if m.Overdue(time.Now()) {
			in.Due = ""
			line += " (sin fecha: la del origen ya pasó)"
		} else if in.Due != "" {
			line += ", para el " + in.Due
		}
		if i := slices.IndexFunc(have, func(h issues.Milestone) bool { return strings.EqualFold(h.Title, m.Title) }); i >= 0 {
			if have[i].State != "open" || have[i].Description != m.Description || day(have[i].Due) != in.Due {
				res.Skipped = append(res.Skipped, fmt.Sprintf("Hito «%s»: aquí ya hay uno con ese título; se queda como está.", have[i].Title))
			}
			continue
		}
		res.step(ctx, apply, line, func() error {
			made, err := s.Issues.CreateMilestone(ctx, cp, by, in)
			if err != nil {
				return err
			}
			audit.New(s.Q).Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.MilestoneCreated, ResourceKind: "milestone", ResourceID: made.ID.String(), IP: c.IP}.By(c.Actor))
			return nil
		})
	}
}

// copyReviews endurece las reglas de revisión y pone lo que el destino no tiene configurado. Nunca relaja ni sustituye: lo que
// aquí ya es distinto se queda. Cada cambio pasa por el servicio que los guarda a mano, que es quien lo audita.
func (s *Service) copyReviews(ctx context.Context, c accounts.Caller, want reviewRules, p store.Project, apply bool, res *Result) {
	u, _, err := s.actor(ctx, c)
	if err != nil {
		res.Failed = append(res.Failed, "Revisión: "+reason(ctx, "leer la cuenta", err))
		return
	}
	// La misma puerta que al cambiarlas a mano: quien está bloqueado no las toca.
	if s.Community != nil {
		blocked, err := s.Community.BlockedInProject(ctx, p.ID, u)
		if err != nil {
			res.Skipped = append(res.Skipped, "Revisión: "+reason(ctx, "comprobar los bloqueos", err))
			return
		}
		if blocked {
			res.Skipped = append(res.Skipped, "Revisión: tu cuenta está bloqueada en este proyecto.")
			return
		}
		if err := s.Community.CheckOrgBlock(ctx, p, u); err != nil {
			res.Skipped = append(res.Skipped, "Revisión: "+reason(ctx, "comprobar los bloqueos", err))
			return
		}
	}
	have, err := s.readReviews(ctx, p)
	if err != nil {
		res.Failed = append(res.Failed, "Revisión: "+reason(ctx, "leer las reglas", err))
		return
	}
	ctx = audit.WithIP(ctx, c.IP)
	agent := !c.Actor.IsHuman()
	person := func(what string) {
		res.Skipped = append(res.Skipped, "Revisión: "+what+" lo pone una persona.")
	}
	next, lines := have.v, []string(nil)
	if want.v.Required && !have.v.Required {
		next.Required = true
		lines = append(lines, "Revisión: se pide visto bueno para unir")
	}
	if want.v.DismissOnPush && !have.v.DismissOnPush {
		next.DismissOnPush = true
		lines = append(lines, "Revisión: el visto bueno cae al entrar una versión nueva")
	}
	if had := max(have.v.MinApprovals, 1); want.v.Required && want.v.MinApprovals > had {
		next.MinApprovals = want.v.MinApprovals
		lines = append(lines, fmt.Sprintf("Revisión: vistos buenos para unir, de %d a %d", had, want.v.MinApprovals))
	}
	if want.v.AskOwners && !have.v.AskOwners {
		if agent {
			person("pedir revisión a los responsables")
		} else {
			next.AskOwners = true
			lines = append(lines, "Revisión: se pide a los responsables de cada ruta")
		}
	}
	if have.v.Required && !want.v.Required || have.v.DismissOnPush && !want.v.DismissOnPush || have.resolved && !want.resolved ||
		have.v.Required && have.v.MinApprovals > max(want.v.MinApprovals, 1) {
		res.Skipped = append(res.Skipped, "Revisión: aquí se pide más que en el origen; no se relaja.")
	}
	if len(lines) > 0 {
		var err error
		if apply {
			err = s.Proposals.SaveReviewSettings(ctx, p, u, next)
		}
		if err != nil {
			res.Failed = append(res.Failed, "Revisión: "+reason(ctx, "guardar las reglas", err))
		} else {
			res.Changes = append(res.Changes, lines...)
		}
	}
	if want.resolved && !have.resolved {
		res.step(ctx, apply, "Revisión: no se une con conversaciones sin resolver", func() error {
			return s.Proposals.ChangeRequireResolved(ctx, p, u, true)
		})
	}
	switch {
	case want.labels == "" || want.labels == have.labels:
	case have.labels != "":
		res.Skipped = append(res.Skipped, "Revisión: aquí ya hay reglas de etiquetas por ruta; se quedan.")
	case agent:
		person("las etiquetas por ruta")
	default:
		res.step(ctx, apply, "Revisión: etiquetas automáticas por ruta, las del origen", func() error {
			return s.Proposals.SetLabelRules(ctx, p, u, want.labels)
		})
	}
	switch {
	case want.reminder == 0 || want.reminder == have.reminder:
	case have.reminder != 0:
		res.Skipped = append(res.Skipped, fmt.Sprintf("Revisión: aquí ya se recuerda a los %d días; se queda.", have.reminder))
	case agent:
		person("el recordatorio a quien revisa")
	default:
		res.step(ctx, apply, fmt.Sprintf("Revisión: recordar a quien revisa a los %d días", want.reminder), func() error {
			return s.Proposals.SetReviewReminderDays(ctx, p, u, want.reminder)
		})
	}
	switch {
	case want.stale == have.stale:
	case have.stale != defaultStale:
		res.Skipped = append(res.Skipped, "Revisión: el cierre de propuestas sin movimiento ya está configurado aquí; se queda.")
	case agent:
		person("el cierre de propuestas sin movimiento")
	default:
		line := "Revisión: las propuestas sin movimiento no se cierran solas"
		if want.stale.Enabled {
			line = fmt.Sprintf("Revisión: aviso a las propuestas sin movimiento a los %d días y cierre %d después", want.stale.Days, want.stale.CloseDays)
		}
		res.step(ctx, apply, line, func() error {
			return s.Proposals.ChangeStaleSettings(ctx, p, u, want.stale)
		})
	}
}

// sameRule dice si dos automatizaciones hacen lo mismo cuando lo mismo.
func sameRule(a, b automations.Rule) bool {
	return a.Trigger == b.Trigger && a.Action == b.Action && a.Days == b.Days && a.Priority == b.Priority && a.Board == b.Board && a.Field == b.Field && a.Option == b.Option &&
		strings.EqualFold(a.Label, b.Label) && strings.EqualFold(a.AddLabel, b.AddLabel)
}

// copyAutomations crea las automatizaciones que faltan, a nombre de quien copia y con sus permisos, como si las creara a mano.
// Las del origen ya vienen sin las que señalan a personas. labelNames son las etiquetas que esta misma copia añade antes.
func (s *Service) copyAutomations(ctx context.Context, c accounts.Caller, org store.Organization, src source, p store.Project, apply bool, res *Result) {
	if len(src.rules) == 0 {
		return
	}
	cp := convProject(org, p)
	have, err := s.Automation.List(ctx, c.Actor, cp)
	if err != nil {
		res.Failed = append(res.Failed, "Automatizaciones: "+reason(ctx, "leer las reglas", err))
		return
	}
	own, err := s.Labels.Effective(ctx, cp)
	if err != nil {
		res.Failed = append(res.Failed, "Automatizaciones: "+reason(ctx, "leer las etiquetas", err))
		return
	}
	here := map[string]bool{}
	for _, l := range own {
		here[strings.ToLower(l.Name)] = true
	}
	coming := map[string]bool{}
	for _, l := range src.labels {
		coming[strings.ToLower(l.Name)] = true
	}
	count := len(have)
	for _, r := range src.rules {
		if slices.ContainsFunc(have, func(h automations.Rule) bool { return sameRule(h, r) }) {
			continue
		}
		what := "Automatización: cuando " + r.When() + ", " + r.Then()
		missing, pending := "", false
		for _, name := range []string{r.Label, r.AddLabel} {
			key := strings.ToLower(name)
			switch {
			case name == "" || here[key]:
			case coming[key]:
				pending = true
			default:
				missing = name
			}
		}
		if missing != "" {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s. Aquí no existe la etiqueta «%s»: copia también las etiquetas.", what, missing))
			continue
		}
		if count >= automations.MaxRules {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s. No cabe: un proyecto admite %d.", what, automations.MaxRules))
			continue
		}
		in := automations.Input{Trigger: r.Trigger, Action: r.Action, Label: r.Label, Days: r.Days, Board: r.Board, Field: r.Field, Option: r.Option, AddLabel: r.AddLabel}
		if r.Action == automations.ActionQueue {
			in.Priority = issues.PriorityLabel(r.Priority)
		}
		// El ensayo pasa por las mismas comprobaciones que crearla, salvo que falte una etiqueta que todavía no se ha copiado.
		if !apply && !pending {
			if _, err := s.Automation.Preview(ctx, c.Actor, cp, in); err != nil {
				res.Skipped = append(res.Skipped, what+". "+reason(ctx, "comprobarla", err))
				continue
			}
		}
		failed := len(res.Failed)
		res.step(ctx, apply, what, func() error {
			_, err := s.Automation.Create(automations.WithIP(ctx, c.IP), c.Actor, cp, in)
			return err
		})
		if len(res.Failed) == failed {
			count++
		}
	}
}
