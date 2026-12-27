package web

// Lo que en un proyecto espera respuesta de quien lo mantiene (community/esperan.go). Solo para quien lo modera.

import (
	"net/http"
	"strconv"

	"context"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

var awaitingLabels = map[string]idioma.Texto{
	"discussion":                 textos.EnjambreAgentesEsperaDiscusion,
	"issue":                      textos.EnjambreAgentesEsperaIssue,
	"proposal":                   textos.EnjambreAgentesEsperaPropuesta,
	community.AwaitingHelpOffer:  textos.EnjambreAgentesEsperaOfrecimiento,
	community.AwaitingSuggestion: textos.EnjambreAgentesEsperaSugerencia,
	community.AwaitingReport:     textos.EnjambreAgentesEsperaReporte,
	community.AwaitingAppeal:     textos.EnjambreAgentesEsperaApelacion,
	community.AwaitingHeld:       textos.EnjambreAgentesEsperaRetenido,
}

func awaitingMeta(ctx context.Context, x community.Awaiting) string {
	meta := awaitingLabels[x.Kind].T(ctx)
	if x.Number > 0 {
		meta += " " + strconv.Itoa(int(x.Number))
	}
	meta += " · " + community.AwaitingReasonIn(ctx, x.Reason)
	if x.Author != "" {
		meta += " · @" + x.Author
	}
	return meta
}

func (s *Server) awaitingReplyPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.canModerate(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.EnjambreAgentesEsperaSoloMantiene.T(ctx), textos.EnjambreAgentesEsperaQueJunta.T(ctx))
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
			s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAgentesEsperaSinLeer.T(ctx), err.Error())
			return
		}
		may.Wiki = maintains
	}
	list, more, err := s.com.AwaitingReply(ctx, viewer, ref.Project, days, may)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAgentesEsperaSinLeer.T(ctx), err.Error())
		return
	}
	vm := vbase.AwaitingReplyVM{Ref: ref, Days: days, More: more}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.EnjambreAgentesEsperan.T(ctx), vbase.Crumb{Label: textos.EnjambreAgentesComunidad.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.EnjambreAgentesEsperan.T(ctx)})
	for _, x := range list {
		vm.Rows = append(vm.Rows, vbase.AwaitingReplyRow{Awaiting: x, Href: ref.Base() + x.Path, Meta: awaitingMeta(ctx, x)})
	}
	s.render(w, r, http.StatusOK, vbase.AwaitingReplyView(vm))
}
