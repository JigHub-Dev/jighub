package web

// «Horario» de un agente (docs/diseno/HORARIOS-DE-AGENTES.md): en qué días y horas puede trabajar. Lo ve y lo cambia quien
// gestiona el agente (loadAgent: su responsable o quien administra la organización responsable), nunca un agente.

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	vbase.AuditLabels[audit.AgentHoursSet] = "Cambió el horario de un agente" // idioma: no (etiqueta de auditoría, en vbase)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("GET "+base+"/horario", s.acct(s.agentHoursView))
			g.HandleFunc("POST "+base+"/horario", s.acct(s.agentHoursSave))
		}
	})
}

func hoursDays(ctx context.Context, checked func(time.Weekday) bool) []vrevision.AgentHoursDay {
	var out []vrevision.AgentHoursDay
	for i := range 7 {
		d := time.Weekday((i + 1) % 7) // de lunes a domingo
		out = append(out, vrevision.AgentHoursDay{Value: strconv.Itoa(int(d)), Label: vbase.Capitalize(horario.DayName(ctx, d)), Checked: checked(d)})
	}
	return out
}

// hoursStatus es la frase de cómo está ahora.
func hoursStatus(ctx context.Context, sc *horario.Schedule, now time.Time) (string, bool) {
	if sc == nil {
		return textos.RevisionAgentesHorarioSinHorario.T(ctx), false
	}
	closed, err := sc.At(now)
	switch {
	case err != nil:
		return textos.RevisionAgentesHorarioNoSePuedeComprobar.T(ctx), true
	case closed != nil:
		return textos.RevisionAgentesHorarioFuera.T(ctx, closed.Message(ctx)), true
	}
	return textos.RevisionAgentesHorarioDentro.T(ctx, sc.Text(ctx)), false
}

// agentHoursSummary es la línea de la página del agente.
func (s *Server) agentHoursSummary(ctx context.Context, agent uuid.UUID) string {
	sc, err := horario.Load(ctx, s.q, agent)
	if err != nil {
		slog.WarnContext(ctx, "horarios: no se pudo leer", "agente", agent, "error", err)
		return textos.RevisionAgentesHorarioNoSeLeyo.T(ctx)
	}
	msg, _ := hoursStatus(ctx, sc, time.Now())
	return msg
}

func (s *Server) agentHoursVM(w http.ResponseWriter, r *http.Request, u store.User, a store.User, base string) (vrevision.AgentHoursVM, bool) {
	vm := vrevision.AgentHoursVM{Handle: a.Handle, Base: base, Page: s.pageFor(w, r, u, textos.RevisionAgentesHorarioDe.T(r.Context(), a.Handle), "ajustes",
		vbase.Crumb{Label: textos.ComunAgentes.T(r.Context()), Href: "/ajustes/agentes"}, vbase.Crumb{Label: a.Handle, Href: base}, vbase.Crumb{Label: textos.RevisionAgentesHorario.T(r.Context())})}
	sc, err := horario.Load(r.Context(), s.q, a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesHorarioNoLeimos.T(r.Context()), err.Error())
		return vm, false
	}
	vm.Status, vm.Closed = hoursStatus(r.Context(), sc, time.Now())
	if sc == nil {
		vm.Days = hoursDays(r.Context(), func(time.Weekday) bool { return false })
		return vm, true
	}
	vm.Set, vm.Zone, vm.From, vm.To = true, sc.Zone, horario.Clock(sc.From), horario.Clock(sc.To)
	vm.Days = hoursDays(r.Context(), sc.Has)
	return vm, true
}

func (s *Server) agentHoursView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	vm, ok := s.agentHoursVM(w, r, u, a, base)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vrevision.AgentHoursPage(vm))
}

func (s *Server) agentHoursSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	zone, from, to := formVal(r, "zona"), formVal(r, "desde"), formVal(r, "hasta")
	var days []time.Weekday
	for _, v := range r.PostForm["dia"] {
		n, err := strconv.Atoi(v)
		if err != nil {
			n = -1 // Parse lo rechaza
		}
		days = append(days, time.Weekday(n))
	}
	// Todo vacío es «siempre», igual que el botón de quitar.
	if formVal(r, "quitar") != "" || zone == "" && from == "" && to == "" && len(days) == 0 {
		s.finish(w, r, base+"/horario", s.putAgentHours(ctx, c, a, nil), textos.RevisionAgentesHorarioSinHorario.T(ctx))
		return
	}
	sc, err := horario.Parse(zone, days, from, to)
	if err != nil {
		vm, ok := s.agentHoursVM(w, r, u, a, base)
		if !ok {
			return
		}
		vm.Error, vm.Zone, vm.From, vm.To = vbase.Capitalize(idioma.Mensaje(ctx, err))+".", zone, from, to
		vm.Days = hoursDays(ctx, func(d time.Weekday) bool {
			return strings.Contains(strings.Join(r.PostForm["dia"], ""), strconv.Itoa(int(d)))
		})
		s.render(w, r, http.StatusUnprocessableEntity, vrevision.AgentHoursPage(vm))
		return
	}
	s.finish(w, r, base+"/horario", s.putAgentHours(ctx, c, a, &sc), textos.RevisionAgentesHorarioGuardado.T(ctx))
}

// putAgentHours pone el horario de un agente (nil lo quita) y lo apunta. Quien llama ya comprobó que c lo gestiona.
func (s *Server) putAgentHours(ctx context.Context, c accounts.Caller, a store.User, sc *horario.Schedule) error {
	event := audit.Event{OrgID: a.ResponsibleOrgID, Action: audit.AgentHoursSet, ResourceKind: "agent", ResourceID: a.Handle, IP: c.IP,
		Detail: map[string]any{"horario": "siempre"}}
	var err error
	if sc == nil {
		err = s.q.AgentHoursDelete(ctx, a.ID)
	} else {
		event.Detail = map[string]any{"horario": sc.String()}
		by := c.Actor.ID
		err = s.q.AgentHoursPut(ctx, store.AgentHoursPutParams{AgentID: a.ID, Timezone: sc.Zone, Days: int16(sc.Days), FromMin: int16(sc.From), ToMin: int16(sc.To), UpdatedBy: &by})
	}
	if err == nil {
		s.audit.Log(ctx, event.By(c.Actor))
	}
	return err
}
