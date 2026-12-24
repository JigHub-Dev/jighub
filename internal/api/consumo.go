package api

// Cuánto lleva una cuenta de sus topes, cuánto le queda y cuándo se libera. Cada línea sale del contador que decide el 429 o el
// 409 (accounts, proposals, community, issues, espacio y los cubos de la API): aquí no se cuenta nada por segunda vez, y
// preguntar no gasta más que una petición. Tres vistas, y en ninguna sale lo de otra cuenta u organización:
//   - GET /user/consumption: lo de quien llama (un agente gasta de la cuenta de su responsable, y lo dice).
//   - GET /projects/{org}/{project}/consumption: los topes que le tocan a quien llama en ese proyecto.
//   - GET /orgs/{org}/consumption: lo que cuenta contra la organización; solo quienes la dirigen.

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/espacio"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// ConsumptionTools son los contadores que la API no tiene ya por otra vía.
type ConsumptionTools struct {
	Text  *accounts.TextLimit // nil: no salen los topes de texto
	Space *espacio.Service    // nil: no sale el espacio
}

// SetConsumption conecta los contadores de texto y de espacio.
func (a *API) SetConsumption(t ConsumptionTools) { a.consumption = t }

func (a *API) registerConsumption() {
	a.handle("GET /api/v1/user/consumption", a.need(a.userConsumption))
	a.handle("GET /api/v1/projects/{org}/{project}/consumption", a.need(a.projectConsumption))
	a.handle("GET /api/v1/orgs/{org}/consumption", a.need(a.orgConsumption))
}

type consumptionJSON struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Limit 0 es sin tope, y entonces Remaining también es 0.
	Limit     int64  `json:"limit"`
	Used      int64  `json:"used"`
	Remaining int64  `json:"remaining"`
	Unit      string `json:"unit,omitempty"` // bytes
	// WindowSeconds es cada cuánto cuenta un tope por tiempo; falta en los que no se liberan solos.
	WindowSeconds int `json:"window_seconds,omitempty"`
	// FreesAt es cuándo vuelve a haber sitio, o cuándo se libera lo primero gastado.
	FreesAt *time.Time `json:"frees_at,omitempty"`
	Frees   string     `json:"frees,omitempty"` // cómo se libera lo que no se libera solo
}

type consumptionListJSON struct {
	// CountsAgainst es contra quién cuenta: you, your_responsible (un agente), organization u organization_agents.
	CountsAgainst string `json:"counts_against"`
	// Partial: faltan los topes de la cuenta (agentes, invitaciones, espacio), que piden un token con user.read sin acotar.
	Partial bool              `json:"partial,omitempty"`
	Data    []consumptionJSON `json:"data"`
}

func consumptionView(against string, lines []tope.Consumo) consumptionListJSON {
	out := consumptionListJSON{CountsAgainst: against, Data: []consumptionJSON{}}
	for _, l := range lines {
		j := consumptionJSON{Key: l.Key, Label: l.Label, Limit: l.Limit, Used: l.Used, Remaining: l.Remaining(), Unit: l.Unit,
			WindowSeconds: int(l.Window / time.Second), Frees: l.Frees}
		if !l.FreesAt.IsZero() {
			at := l.FreesAt.UTC()
			j.FreesAt = &at
		}
		out.Data = append(out.Data, j)
	}
	return out
}

func countsAgainst(c caller) string {
	switch {
	case c.payerOrg:
		return "organization"
	case c.payer != c.actor.ID:
		return "your_responsible"
	}
	return "you"
}

// tagged distingue las líneas de un mismo contador que llevan topes distintos.
func tagged(lines []tope.Consumo, key, label string) []tope.Consumo {
	for i := range lines {
		lines[i].Key += key
		lines[i].Label += label
	}
	return lines
}

// accountDetail: lo que es solo de la cuenta pide un token suyo, con user.read y sin acotar (como las cifras de uso, uso.go).
func (a *API) accountDetail(r *http.Request, c caller) bool {
	t := c.actor.Token
	bounded := t == nil || len(t.ProjectIDs) > 0 || len(t.OrgIDs) > 0 || t.Only != nil || t.PerProject != nil
	return c.token != nil && c.token.App == uuid.Nil && !bounded && a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID))
}

func perMinute(key, label string, w rateWindowJSON) tope.Consumo {
	out := tope.Consumo{Key: key, Label: label, Limit: int64(w.Limit), Used: int64(w.Used), Window: time.Minute}
	if w.Used > 0 {
		out.FreesAt = time.Unix(w.Reset, 0)
	}
	return out
}

// commitUsage son los envíos de archivos de payer en la ventana, del mismo cubo que mira POST …/commits.
func (a *API) commitUsage(payer uuid.UUID) (tope.Consumo, bool) {
	if a.commitLim == nil {
		return tope.Consumo{}, false
	}
	rem, reset := a.commitLim.peek(payer.String(), commitMax)
	out := tope.Consumo{Key: "commits_10m", Label: "Envíos de archivos por la API cada 10 minutos", Limit: commitMax,
		Used: int64(commitMax - rem), Window: commitWindow}
	if out.Used > 0 {
		out.FreesAt = reset
	}
	return out, true
}

func failConsumption(w http.ResponseWriter) {
	fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el consumo.")
}

func (a *API) userConsumption(w http.ResponseWriter, r *http.Request, c caller) {
	lines, partial, err := a.ownConsumption(r, c)
	if err != nil {
		failConsumption(w)
		return
	}
	out := consumptionView(countsAgainst(c), lines)
	out.Partial = partial
	ok(w, out)
}

func (a *API) ownConsumption(r *http.Request, c caller) (lines []tope.Consumo, partial bool, err error) {
	ctx := r.Context()
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return nil, false, err
	}
	// add junta lo de un contador; el primer fallo se queda en err.
	add := func(more []tope.Consumo, e error) {
		if err == nil {
			err = e
		}
		lines = append(lines, more...)
	}

	_, win := a.ownWindows(c)
	switch {
	case win.Agent != nil:
		lines = append(lines, perMinute("requests_minute_agent", "Peticiones por minuto de este agente", *win.Agent),
			perMinute("requests_minute", "Peticiones por minuto de los agentes de la organización", *win.OrgAgents))
	case win.Core.Limit > 0:
		lines = append(lines, perMinute("requests_minute", "Peticiones por minuto", win.Core))
	}
	if c.token != nil && !c.payerOrg {
		lines = append(lines, perMinute("requests_minute_account", "Peticiones por minuto de la cuenta, con todos sus tokens y agentes", a.window(rateKey(c.payer), a.accountLimit())))
	}
	if l, yes := a.commitUsage(c.payer); yes {
		lines = append(lines, l)
	}
	if a.agentLimits != nil && c.actor.Kind == "agent" {
		st, e := a.agentLimits.State(ctx, c.actor.ID, c.actor.Handle, a.agentLimits.Clock())
		if e != nil {
			return nil, false, e
		}
		if st.PerHour > 0 {
			lines = append(lines, tope.Consumo{Key: "agent_lands_hour", Label: "Cambios que entra este agente por hora",
				Limit: int64(st.PerHour), Used: int64(st.LastHour), Window: time.Hour, FreesAt: st.Until})
		}
		if st.MaxFiles > 0 {
			lines = append(lines, tope.Counted("agent_files_per_change", "Archivos por cambio de este agente", int64(st.MaxFiles), 0, "Es por cada cambio."))
		}
	}
	if a.d.Accounts != nil && a.d.Accounts.Daily != nil {
		l, yes, e := a.d.Accounts.Daily.Usage(ctx, c.actor.ID)
		if yes {
			add([]tope.Consumo{l}, e)
		} else {
			add(nil, e)
		}
	}
	if t := a.consumption.Text; t != nil {
		add(t.Usage(ctx, a.d.Q, c.actor.ID, true))
		outside, e := t.Usage(ctx, a.d.Q, c.actor.ID, false)
		add(tagged(outside, "_outside", " (donde no tienes rol)"), e)
	}
	if a.prop.Props != nil {
		add(a.prop.Props.AccountUsage(ctx, u))
	}
	if a.com.Com != nil {
		add(a.com.Com.Usage(ctx, u))
	}
	if err != nil || !c.actor.IsHuman() {
		return lines, false, err
	}
	if !a.accountDetail(r, c) {
		return lines, true, nil
	}
	if a.d.Accounts != nil {
		add(a.d.Accounts.Usage(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}))
	}
	if a.consumption.Space != nil {
		l, yes, e := a.consumption.Space.Usage(ctx, espacio.Person(c.actor.ID))
		if yes {
			add([]tope.Consumo{l}, e)
		} else {
			add(nil, e)
		}
	}
	return lines, false, err
}

func (a *API) projectConsumption(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	var p store.Project
	if err == nil {
		p, err = a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		failConsumption(w)
		return
	}
	if err != nil || !a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		failConsumption(w)
		return
	}
	var lines []tope.Consumo
	add := func(more []tope.Consumo, e error) {
		if err == nil {
			err = e
		}
		lines = append(lines, more...)
	}
	member := false
	if t := a.consumption.Text; t != nil {
		member = t.HasRole != nil && t.HasRole(ctx, u, p.ID)
		add(t.Usage(ctx, a.d.Q, c.actor.ID, member))
		add(t.OpenUsage(ctx, a.d.Q, p.ID, c.actor.ID))
	}
	if a.prop.Props != nil {
		add(a.prop.Props.ProjectUsage(ctx, p, u))
	}
	// Las preguntas son de los agentes: a una persona sin rol aquí no le toca ninguna.
	if agent := ""; a.iss.Issues != nil && (member || c.actor.Kind == "agent") {
		if c.actor.Kind == "agent" {
			agent = c.actor.Handle
		}
		add(a.iss.Issues.QuestionUsage(ctx, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}, c.payer, agent))
	}
	if err != nil {
		failConsumption(w)
		return
	}
	ok(w, consumptionView(countsAgainst(c), lines))
}

func (a *API) orgConsumption(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	role, err := a.d.Authz.OrgRole(ctx, c.actor, org.ID)
	if err != nil {
		failConsumption(w)
		return
	}
	if role == authz.RoleNone { // una organización pública se lee desde fuera; su consumo, no
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	if !role.AtLeast(authz.RoleOwner) {
		a.deny(w, r, c, authz.OrgSettings, "organization", org.ID.String())
		return
	}
	var lines []tope.Consumo
	add := func(more []tope.Consumo, e error) {
		if err == nil {
			err = e
		}
		lines = append(lines, more...)
	}
	one := func(l tope.Consumo, yes bool, e error) {
		if yes {
			add([]tope.Consumo{l}, e)
		} else {
			add(nil, e)
		}
	}
	add(a.planConsumption(r, org))
	if acc := a.d.Accounts; acc != nil {
		l, e := acc.PendingInvitesUsage(ctx, org.ID)
		one(l, e == nil, e)
		one(acc.Daily.OrgUsage(ctx, org.ID))
	}
	if t := a.consumption.Text; t != nil {
		add(t.OrgUsage(ctx, a.d.Q, org.ID))
	}
	if a.prop.Props != nil {
		add(a.prop.Props.OrgUsage(ctx, org.ID))
	}
	if limit := a.orgLimit(); limit > 0 {
		lines = append(lines, perMinute("org_requests_minute", "Peticiones por minuto a la organización, de todos sus miembros", a.window("org:"+org.ID.String(), limit)))
	}
	if limit := a.orgAgentsLimit(); limit > 0 {
		lines = append(lines, perMinute("org_agents_requests_minute", "Peticiones por minuto de los agentes de la organización", a.window(rateKey(org.ID), limit)))
	}
	one(a.orgCommits(org.ID))
	if s := a.consumption.Space; s != nil && err == nil {
		o, e := s.OwnerOf(ctx, org.ID)
		if e != nil {
			err = e
		} else if !o.Person || o.ID == c.actor.ID {
			// Si el espacio es de la persona que creó la organización, el total suma sus otras organizaciones: solo lo ve ella.
			one(s.Usage(ctx, o))
		}
	}
	if err != nil {
		failConsumption(w)
		return
	}
	ok(w, consumptionView("organization_agents", lines))
}

func (a *API) orgCommits(org uuid.UUID) (tope.Consumo, bool, error) {
	l, yes := a.commitUsage(org)
	l.Label = "Envíos de archivos de los agentes de la organización cada 10 minutos"
	return l, yes, nil
}

// planConsumption son los topes del plan, con el mismo recuento que quota.Check. El espacio va aparte.
func (a *API) planConsumption(r *http.Request, org store.Organization) ([]tope.Consumo, error) {
	if a.d.Quota == nil {
		return nil, nil
	}
	sum, err := a.d.Quota.SummarizeOrg(r.Context(), org.ID)
	if err != nil || !sum.Enforced {
		return nil, err
	}
	var out []tope.Consumo
	for _, ln := range sum.Lines {
		// Un límite 0 del plan no se enseña: aquí 0 es «sin tope».
		if ln.Limit == nil || *ln.Limit <= 0 || (ln.Resource != quota.Members && ln.Resource != quota.Projects && ln.Resource != quota.Agents) {
			continue
		}
		label := "Del plan: " + ln.Resource.Label()
		if ln.Resource == quota.Members {
			label += " (con las invitaciones pendientes)"
		}
		out = append(out, tope.Counted("plan_"+string(ln.Resource), label, int64(*ln.Limit), int64(ln.Used), "No se libera solo."))
	}
	return out, nil
}
