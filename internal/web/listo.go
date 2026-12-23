package web

// «¿Listo para esta noche?» ({proyecto}/enjambre/listo): qué va a parar al enjambre antes de la mañana (internal/listo, lo
// mismo que la API). Solo lee; cada cosa enlaza a donde se arregla. Es de los miembros.

import (
	"net/http"
	"strconv"

	"jighub/internal/listo"
	"jighub/internal/store"
)

// SwarmReadyVM es el dato de la pantalla.
type SwarmReadyVM struct {
	Page
	R     listo.Report
	Base  string // la dirección de esta pantalla, sin consulta
	Error string // las horas pedidas no valían
}

// readyHours son los plazos que ofrece la pantalla.
var readyHours = []int{8, listo.DefaultHours, 14, 24}

func readyHoursLabel(n int) string { return strconv.Itoa(n) + " horas" }

// readyOf separa lo de un peso, en su orden.
func readyOf(r listo.Report, level listo.Level) []listo.Item {
	var out []listo.Item
	for _, i := range r.Items {
		if i.Level == level {
			out = append(out, i)
		}
	}
	return out
}

func (s *Server) swarmReady(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	actor, token := ctxActor(ctx)
	if !token {
		actor = actorOf(u)
	}
	vm := SwarmReadyVM{Base: ref.Base() + "/enjambre/listo"}
	hours, err := listo.ParseHours(r.URL.Query().Get("horas"))
	if err != nil {
		vm.Error = "Las horas van de 1 a 48: se miran las de siempre."
	}
	sources := listo.Sources{Sources: s.swarmVistaSources(), Freeze: s.freeze, MailOn: s.vivo.mail}
	vm.R, err = sources.Load(ctx, actor, ref.Project, convProject(ref), ref.Base(), hours)
	if err != nil { // solo listo.ErrNotMember
		s.notFound(w, r)
		return
	}
	page, err := s.dbPage(ctx, ref, u, "enjambre", "¿Listo para esta noche?",
		Crumb{Label: "Enjambre", Href: ref.Base() + "/enjambre"}, Crumb{Label: "¿Listo para esta noche?"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page = page
	s.render(w, r, http.StatusOK, swarmReadyPage(vm))
}
