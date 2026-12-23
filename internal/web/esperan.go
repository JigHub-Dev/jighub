package web

// Lo que en un proyecto espera respuesta de quien lo mantiene (community/esperan.go). Solo para quien lo modera.

import (
	"net/http"
	"strconv"

	"jighub/internal/community"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// AwaitingReplyVM es la página «Esperan respuesta».
type AwaitingReplyVM struct {
	Page
	Ref  ProjectRef
	Days int
	Rows []AwaitingReplyRow
	More bool
}

// AwaitingReplyRow es una cosa que espera.
type AwaitingReplyRow struct {
	community.Awaiting
	Href, Meta string // Meta: qué es, por qué espera y de quién
}

var awaitingLabels = map[string]string{
	"discussion":                 "Discusión",
	"issue":                      "Issue",
	"proposal":                   "Propuesta",
	community.AwaitingHelpOffer:  "Ofrecimiento de ayuda",
	community.AwaitingSuggestion: "Sugerencia a la wiki",
	community.AwaitingReport:     "Reporte",
	community.AwaitingAppeal:     "Apelación",
	community.AwaitingHeld:       "Texto retenido",
}

func awaitingMeta(x community.Awaiting) string {
	meta := awaitingLabels[x.Kind]
	if x.Number > 0 {
		meta += " " + strconv.Itoa(int(x.Number))
	}
	meta += " · " + community.AwaitingReason(x.Reason)
	if x.Author != "" {
		meta += " · @" + x.Author
	}
	return meta
}

func (s *Server) awaitingReplyPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.canModerate(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, "Esta lista es de quien mantiene", "Junta lo que espera respuesta de quien mantiene el proyecto.")
		return
	}
	days := community.DefaultAwaitingDays
	if n, err := strconv.Atoi(r.URL.Query().Get("dias")); err == nil && n >= 1 && n <= community.MaxAwaitingDays {
		days = n
	}
	viewer, ok := ctxActor(ctx)
	if !ok {
		viewer = actorOf(u)
	}
	may := community.AwaitingMay{Account: u, Person: true} // canModerate ya dejó fuera a los agentes
	if !secciones.Off(ref.Project, secciones.Wiki) {
		maintains, err := s.wiki.Maintains(ctx, ref.Project, wikiWho(u))
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo que espera respuesta", err.Error())
			return
		}
		may.Wiki = maintains
	}
	list, more, err := s.com.AwaitingReply(ctx, viewer, ref.Project, days, may)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo que espera respuesta", err.Error())
		return
	}
	vm := AwaitingReplyVM{Ref: ref, Days: days, More: more}
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Esperan respuesta", Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, Crumb{Label: "Esperan respuesta"})
	for _, x := range list {
		vm.Rows = append(vm.Rows, AwaitingReplyRow{Awaiting: x, Href: ref.Base() + x.Path, Meta: awaitingMeta(x)})
	}
	s.render(w, r, http.StatusOK, awaitingReplyView(vm))
}
