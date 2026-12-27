package web

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Traspasar un proyecto a otra dueña (docs/diseno/traspaso-de-proyecto.md) y seguir la dirección vieja hasta la nueva.

func (s *Server) transferPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "avanzado", textos.CuentasEmpresaTraspasarCrumb.T(r.Context()))
	if !ok {
		return
	}
	ctx := r.Context()
	preview, err := s.accounts.PreviewTransfer(ctx, c, ref.Project)
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.fail(w, r, http.StatusForbidden, textos.CuentasEmpresaTraspasarSoloDueno.T(r.Context()), textos.CuentasEmpresaTraspasarPideselo.T(r.Context(), ref.Org.Slug))
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaTraspasoNoCargado.T(r.Context()), textos.CuentasEmpresaTraspasoFalloLog.T(r.Context()))
		return
	}
	vm := vcuentas.TransferVM{ProjectSettingsVM: base, Preview: preview, Archived: ref.Project.ArchivedAt.Valid}
	for _, o := range s.derivableOrgs(ctx, *u) {
		if o.ID == ref.Org.ID {
			continue
		}
		if ok, err := s.accounts.CanReceive(ctx, c, o.ID); err == nil && ok {
			vm.Targets = append(vm.Targets, o)
		}
	}
	s.render(w, r, http.StatusOK, vcuentas.TransferPage(vm))
}

func (s *Server) transferPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) || !s.requireConfirmed(w, r, *u) {
		return
	}
	back := ref.Base() + "/ajustes/traspasar"
	dest, err := s.q.GetOrgBySlug(r.Context(), formVal(r, "destino"))
	if err != nil {
		s.avisoSet(w, "aviso", textos.CuentasEmpresaTraspasoElige.T(r.Context()))
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	p, err := s.accounts.TransferProject(r.Context(), c, ref.Project, dest, formVal(r, "confirmar"), allowedSecrets(r)...)
	if s.claveStop(w, r, ref, u, err, textos.CuentasEmpresaTraspasarProyecto.T(r.Context()), back) {
		return
	}
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.cache.drop("")
	msg := textos.CuentasEmpresaTraspasoAhoraEs.T(r.Context(), p.Name, dest.Slug)
	if p.Visibility != ref.Project.Visibility {
		msg += " " + textos.CuentasEmpresaTraspasoEraInterno.T(r.Context())
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, vbase.ProjectRef{Org: dest, Project: p}.Base(), http.StatusSeeOther)
}

// movedProject manda la dirección de antes de un proyecto traspasado a la de ahora, solo a quien puede verlo: a los demás no
// se les dice que existe. Solo lecturas; una escritura a la dirección vieja no se repite sola en otro sitio. Devuelve si
// respondió.
func (s *Server) movedProject(w http.ResponseWriter, r *http.Request, org store.Organization, actor authz.Actor) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p, _, ok := accounts.MovedProject(r.Context(), s.q, s.authz, org.ID, r.PathValue("proj"), actor)
	if !ok {
		return false
	}
	dest, err := s.q.GetOrg(r.Context(), p.OrgID) // las organizaciones son de la instalación
	if err != nil {
		return false
	}
	target := "/" + dest.Slug + "/" + p.Slug
	// «/{org}/{proj}/resto»: se conserva el resto tal como llegó.
	if parts := strings.SplitN(r.URL.EscapedPath(), "/", 4); len(parts) == 4 {
		target += "/" + parts[3]
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "no-store") // puede volver a su dueña de antes, y entonces la dirección vieja es la buena
	http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	return true
}
