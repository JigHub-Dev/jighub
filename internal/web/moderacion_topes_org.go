package web

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes de abiertos a la vez de toda la organización (community/topes_abiertos.go): un panel de su moderación. Es de personas
// que la dirigen, como el resto de la pestaña.

func (s *Server) orgOpenCapsSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.orgModerator(w, r, c, org) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	to := "/orgs/" + org.Slug + "/moderacion"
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
			s.finish(w, r, to, errString(textos.EnjambreParteTopeEsNumero.T(ctx)), "")
			return
		}
		*f.to = n
	}
	err := s.com.SetOrgOpenCaps(ctx, org.ID, u, caps)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.org.open_caps.set", ResourceKind: "organization", ResourceID: org.ID.String(),
			Detail: map[string]any{"issues": caps.Issues, "propuestas": caps.Proposals, "discusiones": caps.Discussions}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	done := textos.EnjambreParteSinTopesOrg.T(ctx)
	if caps.Any() {
		done = textos.EnjambreParteTopesValen.T(ctx)
	}
	s.finish(w, r, to, comErr(err), done)
}
