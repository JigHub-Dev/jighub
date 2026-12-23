package web

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Topes de abiertos a la vez para quien no es del proyecto (community/topes_abiertos.go): un panel de la moderación del
// proyecto. Es de personas que mantienen, como el resto.

func (s *Server) openCapsSet(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
			s.finish(w, r, to, errString("Cada tope es un número; 0 o vacío es sin tope."), "")
			return
		}
		*f.to = n
	}
	err := s.com.SetOpenCaps(ctx, ref.Project, *u, caps)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.open_caps.set", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"issues": caps.Issues, "propuestas": caps.Proposals, "discusiones": caps.Discussions}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	done := "Guardado. Sin topes: quien no es del proyecto sigue con los cupos de siempre."
	if caps.Any() {
		done = "Guardado. Los topes valen para lo que se abra desde ahora; lo ya abierto se queda."
	}
	s.finish(w, r, to, comErr(err), done)
}

// capText es un tope en el formulario: vacío si no hay.
func capText(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}
