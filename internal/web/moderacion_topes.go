package web

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Topes de abiertos a la vez para quien no es del proyecto (community/topes_abiertos.go): un panel de la moderación del
// proyecto. Es de personas que mantienen, como el resto.

func (s *Server) openCapsSet(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	var caps community.OpenCaps
	for _, f := range []struct {
		name string
		to   *int
	}{{"issues", &caps.Issues}, {"propuestas", &caps.Proposals}, {"discusiones", &caps.Discussions}} {
		text := strings.TrimSpace(formVal(r, f.name))
		if text == "" {
			continue // vacío: sin tope
		}
		n, err := strconv.Atoi(text)
		if err != nil {
			s.finish(w, r, to, comTextErr{errString(textos.OrgETopeNumero.En(idioma.ES)), textos.OrgETopeNumero}, "")
			return
		}
		*f.to = n
	}
	err := s.com.SetOpenCaps(ctx, ref.Project, *u, caps)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.open_caps.set", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"issues": caps.Issues, "propuestas": caps.Proposals, "discusiones": caps.Discussions}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	done := textos.OrgESinTopes.T(r.Context())
	if caps.Any() {
		done = textos.OrgEConTopes.T(r.Context())
	}
	s.finish(w, r, to, comErr(err), done)
}
