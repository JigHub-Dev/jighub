package web

// Cambiar el nombre de una organización, de la propia cuenta o de un proyecto (docs/diseno/renombrar.md) y seguir las
// direcciones de antes hasta las nuevas.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/nombre", s.acct(s.orgRename))
		g.HandleFunc("POST /orgs/{org}/nombre", s.acct(s.orgRenamePost))
		g.HandleFunc("GET /ajustes/nombre", s.acct(s.accountRename))
		g.HandleFunc("POST /ajustes/nombre", s.acct(s.accountRenamePost))
		p.HandleFunc("GET /{org}/{proj}/ajustes/nombre", s.project(s.projectRename))
		p.HandleFunc("POST /{org}/{proj}/ajustes/nombre", s.project(s.projectRenamePost))
	})
}

// ---- organización ----

func (s *Server) orgRename(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	preview, err := s.accounts.PreviewOrgRename(r.Context(), c, org)
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoAjustesRenCambiaDueno.T(r.Context()), textos.ProyectoAjustesRenPideDueno.T(r.Context(), org.Slug))
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesRenNoCargar.T(r.Context()), textos.ProyectoAjustesExtMiraRegistro.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vbase.OrgRenamePage(vbase.OrgRenameVM{OrgVM: s.orgBase(w, r, u, c, org, role, "nombre", textos.ComunNombre.T(r.Context())), Preview: preview}))
}

func (s *Server) orgRenamePost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	out, err := s.accounts.RenameOrg(r.Context(), c, org, formVal(r, "nombre"), formVal(r, "confirmar"))
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/nombre", err, "")
		return
	}
	s.cache.drop("")
	s.finish(w, r, "/orgs/"+out.Slug+"/nombre", nil, textos.ProyectoAjustesRenOrgAhora.T(r.Context(), out.Slug))
}

// ---- cuenta ----

func (s *Server) accountRename(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	preview, err := s.accounts.PreviewAccountRename(r.Context(), c)
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoAjustesRenNoSeCambia.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesRenNoCargar.T(r.Context()), textos.ProyectoAjustesExtMiraRegistro.T(r.Context()))
		return
	}
	vm := vbase.AccountRenameVM{Page: s.pageFor(w, r, u, textos.ProyectoAjustesRenUsuario.T(r.Context()), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.ProyectoAjustesRenUsuario.T(r.Context())}),
		Account: u, Preview: preview}
	s.render(w, r, http.StatusOK, vbase.AccountRenamePage(vm))
}

func (s *Server) accountRenamePost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	out, err := s.accounts.RenameAccount(r.Context(), c, formVal(r, "nombre"), formVal(r, "confirmar"))
	if err != nil {
		s.finish(w, r, "/ajustes/nombre", err, "")
		return
	}
	s.cache.drop("")
	s.finish(w, r, "/ajustes/nombre", nil, textos.ProyectoAjustesRenUsuarioAhora.T(r.Context(), out.Handle))
}

// ---- proyecto ----

func (s *Server) projectRename(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "avanzado", textos.ProyectoAjustesRenDireccion.T(r.Context()))
	if !ok {
		return
	}
	preview, err := s.accounts.PreviewProjectRename(r.Context(), c, ref.Project)
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoAjustesRenDirDueno.T(r.Context()), textos.ProyectoAjustesRenPideDueno.T(r.Context(), ref.Org.Slug))
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesRenNoCargar.T(r.Context()), textos.ProyectoAjustesExtMiraRegistro.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vbase.ProjectRenamePage(vbase.ProjectRenameVM{ProjectSettingsVM: base, Preview: preview}))
}

func (s *Server) projectRenamePost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	p, err := s.accounts.RenameProject(r.Context(), c, ref.Project, formVal(r, "nombre"), formVal(r, "confirmar"))
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/nombre", err, "")
		return
	}
	s.cache.drop("")
	next := vbase.ProjectRef{Org: ref.Org, Project: p}
	s.finish(w, r, next.Base(), nil, textos.ProyectoAjustesRenProyectoAhora.T(r.Context(), ref.Org.Slug, p.Slug))
}

// ---- direcciones de antes ----

// followRenamed lleva una lectura de /{org}…, /orgs/{org}… o /u/{cuenta}… con un nombre de antes a la dirección de ahora,
// solo a quien puede ver el destino: a los demás los deja seguir y reciben lo mismo que por un nombre que no existe. Devuelve
// si respondió.
func (s *Server) followRenamed(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	segs := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	at := 0
	switch {
	case len(segs) >= 2 && (segs[0] == "orgs" || segs[0] == "u"):
		at = 1
	case segs[0] == "" || reserved[segs[0]]:
		return false
	}
	old, err := url.PathUnescape(segs[at])
	if err != nil || old == "" {
		return false
	}
	var now string
	if segs[0] == "u" && at == 1 {
		old, feed := strings.CutSuffix(old, ".atom")
		who, ok := accounts.FormerUser(r.Context(), s.q, old)
		if !ok || !s.com.CanSeeProfile(r.Context(), actorOf(s.personOrNil(r)), who) {
			return false
		}
		now = who.Handle
		if feed {
			now += ".atom"
		}
	} else {
		org, ok := accounts.FormerOrg(r.Context(), s.q, old)
		if !ok || !s.seesRenamed(r, org, segs, at) {
			return false
		}
		now = org.Slug
	}
	segs[at] = url.PathEscape(now)
	target := "/" + strings.Join(segs, "/")
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "no-store") // el nombre puede volver a ser el de antes
	http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	return true
}

// personOrNil es la persona de la sesión, o nil.
func (s *Server) personOrNil(r *http.Request) *store.User {
	if u, ok := s.currentUser(r); ok {
		return &u
	}
	return nil
}

// seesRenamed dice si quien pide ve lo que hay al otro lado: el proyecto que nombra la dirección o, si es de la
// organización, la organización.
func (s *Server) seesRenamed(r *http.Request, org store.Organization, segs []string, at int) bool {
	viewer := s.personOrNil(r)
	ctx := rls.WithOrg(r.Context(), org.ID)
	if at == 0 && len(segs) >= 2 && segs[1] != "" && segs[1] != "tarjeta.png" {
		slug, err := url.PathUnescape(segs[1])
		if err != nil {
			return false
		}
		return s.seesProjectAt(ctx, org, slug, viewer)
	}
	return s.orgShown(ctx, org, viewer)
}

func (s *Server) seesProjectAt(ctx context.Context, org store.Organization, slug string, viewer *store.User) bool {
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) { // además cambió de dirección o se traspasó
		_, _, visible := accounts.MovedProject(ctx, s.q, s.authz, org.ID, slug, actorOf(viewer))
		return visible
	}
	return err == nil && s.canViewThere(ctx, p, viewer)
}
