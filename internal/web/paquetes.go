package web

// Las pantallas de Paquetes (docs/diseno/paquetes.md) y su conexión con auditoría, webhooks y borrado. Publicar e instalar
// van por los registros (paquetes_registro.go).

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/packages"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func init() {
	avisoDeIssues("paquete-retirado", "ok", textos.EntregaDPkgRetractedFlash)
	avisoDeIssues("paquete-ajustes", "ok", textos.EntregaDPkgSettingSaved)
	vbase.AuditText("package.published", textos.EntregaDAuditPkgPublished)
	vbase.AuditText("package.retracted", textos.EntregaDAuditPkgRetracted)
	vbase.AuditText("package.restored", textos.EntregaDAuditPkgRestored)
	vbase.AuditText("package.tagged", textos.EntregaDAuditPkgTagged)
	vbase.AuditText("package.settings", textos.EntregaDAuditPkgSettings)
}

// wirePaquetes crea el servicio y lo conecta con la auditoría y los webhooks. Va después de wireWebhooks.
func (s *Server) wirePaquetes() {
	s.pkgs = packages.New(s.pool, s.cfg.DataDir)
	s.pkgs.Storage = s.space
	s.pkgs.OnPublish = func(ctx context.Context, p store.Project, pkg packages.Package, v packages.Version) {
		full := s.packageName(ctx, p, pkg)
		s.auditPackage(ctx, p, "package.published", full+"@"+v.Version, map[string]any{"formato": pkg.Format, "tx": v.Tx})
		s.bridge.PackagePublished(ctx, p, full, pkg.Format, v.Version, v.Tx, v.PublishedBy)
	}
	s.pkgs.OnRetract = func(ctx context.Context, p store.Project, pkg packages.Package, version, by string) {
		full := s.packageName(ctx, p, pkg)
		s.auditPackage(ctx, p, "package.retracted", full+"@"+version, map[string]any{"formato": pkg.Format, "quién": by}) // idioma: no, clave de auditoría
		s.bridge.PackageRetracted(ctx, p, full, pkg.Format, version, by)
	}
}

func (s *Server) packageName(ctx context.Context, p store.Project, pkg packages.Package) string {
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return pkg.Name
	}
	return pkgFullName(pkg.Format, org.Slug, pkg.Name)
}

// pkgFullName es como se nombra al usarlo: en npm y en archivos, con @, que es el ámbito de npm; en los demás, `org/nombre`.
func pkgFullName(format, org, name string) string {
	if format != packages.NPM && format != packages.Generic {
		return org + "/" + name
	}
	return "@" + org + "/" + name
}

// apiPaquetes es lo que la API toma de la web.
func (s *Server) apiPaquetes() api.PackageTools {
	return api.PackageTools{
		Pkgs: s.pkgs,
		MayPublish: func(ctx context.Context, actor authz.Actor, p store.Project) error {
			_, err := s.mayPublish(ctx, actor, p)
			return err
		},
		MayRetract: s.mayRetract,
		Audit:      s.auditPackage,
	}
}

// auditPackage anota lo hecho sobre un paquete con la cuenta que venga en el contexto.
func (s *Server) auditPackage(ctx context.Context, p store.Project, action, id string, detail map[string]any) {
	detail["proyecto"] = p.Slug
	ev := audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "package", ResourceID: id, Detail: detail}
	if a, ok := authz.ActorFrom(ctx); ok && !a.IsAnonymous() {
		ev = ev.By(a)
	}
	s.audit.Log(ctx, ev)
}

func (s *Server) registerPaquetes(g, p *http.ServeMux) {
	const base = "/{org}/{proj}/paquetes"
	const one = base + "/{format}/{name}"
	p.HandleFunc("GET "+base, s.project(s.pkgList))
	p.HandleFunc("GET "+one, s.project(s.pkgPage))
	p.HandleFunc("GET "+one+"/descargar/{version}", sinCopia(s.projectBearerFor(authz.PackageRead, s.pkgDownload)))
	p.HandleFunc("POST "+one+"/retirar", s.project(s.writer(authz.PackagePublish, s.pkgRetract)))
	p.HandleFunc("POST "+one+"/conservar", s.project(s.writer(authz.ProjectSettings, s.pkgKeep)))
	g.HandleFunc("GET /orgs/{org}/paquetes", s.orgPackages)
	s.registerRegistro(g)
}

func (s *Server) pkgList(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "paquetes", textos.EntregaDPackages.T(r.Context()), vbase.Crumb{Label: textos.EntregaDPackages.T(r.Context())})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if err := s.notSuspended(ctx, ref.Project); err != nil {
		s.pkgFail(w, r, err)
		return
	}
	list, err := s.pkgs.List(ctx, ref.Org.ID, ref.Project.ID)
	if err != nil {
		s.pkgFail(w, r, err)
		return
	}
	vm := vcodigo.PkgListVM{Page: pg, Org: ref.Org.Slug, Project: ref.Project.Slug, Publish: s.pkgPublishHelp(r.Context(), ref)}
	for _, x := range list {
		vm.Items = append(vm.Items, vcodigo.PkgRow{Name: pkgFullName(x.Format, ref.Org.Slug, x.Name), Format: x.Format, Latest: x.Latest, Downloads: x.Downloads,
			Href: ref.Base() + "/paquetes/" + x.Format + "/" + url.PathEscape(x.Name)})
	}
	vm.OrgList = len(vm.Items) > 0
	if !vm.OrgList {
		role, err := s.authz.OrgRole(ctx, actorOf(u), ref.Org.ID)
		vm.OrgList = err == nil && role != authz.RoleNone
	}
	s.render(w, r, http.StatusOK, vcodigo.PkgListView(vm))
}

func (s *Server) orgPackages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	user, logged := s.currentUser(r)
	u := userPtr(user, logged)
	if s.strongAuthWall(w, r, org, actorOf(u)) {
		return
	}
	list, err := s.pkgs.List(ctx, org.ID, uuid.Nil)
	if err != nil {
		s.pkgFail(w, r, err)
		return
	}
	vm := vcodigo.OrgPkgVM{Org: org.Slug}
	readable := map[uuid.UUID]*store.Project{}
	for _, x := range list {
		p, seen := readable[x.ProjectID]
		if !seen {
			if got, err := s.q.GetProjectByID(ctx, x.ProjectID); err == nil && got.JigdDoubtMs == nil && s.authz.Can(ctx, actorOf(u), authz.PackageRead, authz.ProjectRes(got)) {
				closed, err := s.pkgs.Suspended(ctx, got)
				if err != nil {
					s.pkgFail(w, r, err)
					return
				}
				if !closed {
					p = &got
				}
			}
			readable[x.ProjectID] = p
		}
		if p == nil {
			continue
		}
		vm.Items = append(vm.Items, vcodigo.PkgRow{Name: pkgFullName(x.Format, org.Slug, x.Name), Format: x.Format, Latest: x.Latest, Downloads: x.Downloads, Project: p.Slug,
			Href: "/" + org.Slug + "/" + p.Slug + "/paquetes/" + x.Format + "/" + url.PathEscape(x.Name)})
	}
	// Sin nada que enseñar, a quien no es de la organización se le responde como si no existiera.
	if len(vm.Items) == 0 {
		role, err := s.authz.OrgRole(ctx, actorOf(u), org.ID)
		if err != nil || role == authz.RoleNone {
			s.notFound(w, r)
			return
		}
	}
	vm.Page = s.liteUser(w, r, u, "orgs", textos.EntregaDPackagesOf.T(r.Context(), org.Name), vbase.Crumb{Label: org.Name, Href: "/orgs/" + org.Slug}, vbase.Crumb{Label: textos.EntregaDPackages.T(r.Context())})
	s.render(w, r, http.StatusOK, vcodigo.OrgPkgView(vm))
}

func (s *Server) pkgFail(w http.ResponseWriter, r *http.Request, err error) {
	status, _, msg := packages.ClassifyIn(r.Context(), err)
	if status == http.StatusNotFound {
		s.notFound(w, r)
		return
	}
	if status == http.StatusInternalServerError {
		s.logErr(r, err)
	}
	s.fail(w, r, status, textos.EntregaDNotDone.T(r.Context()), msg)
}

// pkgOf lee el paquete de la dirección, que tiene que ser de ese proyecto.
func (s *Server) pkgOf(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef) (packages.Package, bool) {
	pkg, err := s.pkgs.Get(r.Context(), ref.Org.ID, r.PathValue("format"), r.PathValue("name"))
	if err == nil && pkg.ProjectID != ref.Project.ID {
		err = packages.ErrNotFound
	}
	if err != nil {
		s.pkgFail(w, r, err)
		return pkg, false
	}
	return pkg, true
}

func (s *Server) pkgPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pkg, ok := s.pkgOf(w, r, ref)
	if !ok {
		return
	}
	vs, err := s.pkgs.VersionsToShow(ctx, pkg)
	if err != nil {
		s.pkgFail(w, r, err)
		return
	}
	full := pkgFullName(pkg.Format, ref.Org.Slug, pkg.Name)
	pg, err := s.dbPage(ctx, ref, u, "paquetes", full, vbase.Crumb{Label: textos.EntregaDPackages.T(r.Context()), Href: ref.Base() + "/paquetes"}, vbase.Crumb{Label: pkg.Name})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.PkgVM{Page: pg, Base: ref.Base() + "/paquetes/" + pkg.Format + "/" + url.PathEscape(pkg.Name), Org: ref.Org.Slug, Full: full,
		Format: pkg.Format, Name: pkg.Name, Versions: vs, Keep: pkg.Keep, CanSettings: s.can(ctx, u, authz.ProjectSettings, ref)}
	vm.CanRetract = u != nil && s.mayRetract(ctx, actorOf(u), ref.Project) == nil
	// La que se enseña: la pedida, la de latest o la vigente más nueva.
	want := r.URL.Query().Get("version")
	for _, v := range vs {
		vm.Downloads += v.Downloads
		if !v.Retracted.IsZero() {
			continue
		}
		chosen := v.Version == want
		if want == "" {
			for _, t := range v.Tags {
				chosen = chosen || t == "latest"
			}
		}
		if chosen || vm.Selected.Version == "" {
			vm.Selected = v
		}
		if chosen {
			want = v.Version
		}
	}
	readme, err := s.pkgs.Readme(ctx, pkg.ID)
	if err != nil {
		s.pkgFail(w, r, err)
		return
	}
	if readme != "" {
		if html, err := md.Render(ctx, []byte(readme)); err == nil || errors.Is(err, md.ErrBusy) {
			vm.Readme = html
		}
	}
	var config string
	config, vm.Setup, vm.Install = packages.UsageIn(r.Context(), s.pkgPlace(ref), pkg, vm.Selected)
	vm.SetupTitle = textos.EntregaDInYour.T(r.Context(), config)
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, vcodigo.PkgView(vm))
}

func (s *Server) pkgPlace(ref vbase.ProjectRef) packages.Place {
	return packages.Place{Base: s.cfg.BaseURL, Org: ref.Org.Slug, Project: ref.Project.Slug, Private: ref.Project.Visibility != authz.VisPublic}
}

// pkgPublishHelp es cómo publicar en cada formato. Config es solo lo que va en un archivo antes de publicar: el
// requirements.txt de PyPI es para instalar, y el `docker login` es una orden más.
func (s *Server) pkgPublishHelp(ctx context.Context, ref vbase.ProjectRef) []vcodigo.PkgPublish {
	var out []vcodigo.PkgPublish
	for _, f := range packages.Formats() {
		h := packages.HelpForIn(ctx, f, s.pkgPlace(ref))
		if h.Publish == "" {
			continue
		}
		p := vcodigo.PkgPublish{Format: f, Label: h.Label, ConfigName: h.ConfigName, Config: h.Config, Commands: h.Publish}
		switch f {
		case packages.PyPI:
			p.Config = ""
		case packages.OCI:
			p.Config, p.Commands = "", h.Config+"\n"+h.Publish
		}
		out = append(out, p)
	}
	return out
}

func (s *Server) pkgDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.can(r.Context(), u, authz.PackageRead, ref) {
		s.notFound(w, r)
		return
	}
	if err := s.notSuspended(r.Context(), ref.Project); err != nil {
		s.pkgFail(w, r, err)
		return
	}
	pkg, ok := s.pkgOf(w, r, ref)
	if !ok {
		return
	}
	vs, err := s.pkgs.Versions(r.Context(), pkg.ID)
	if err != nil {
		s.pkgFail(w, r, err)
		return
	}
	v, ok := packages.Find(vs, r.PathValue("version"))
	if !ok || !v.Retracted.IsZero() || v.File == nil {
		s.notFound(w, r)
		return
	}
	if name := r.URL.Query().Get("archivo"); name != "" {
		i := slices.IndexFunc(v.Files, func(f packages.File) bool { return f.Name == name })
		if i < 0 {
			s.notFound(w, r)
			return
		}
		v.File = &v.Files[i]
	}
	if name := r.URL.Query().Get("archivo"); name != "" {
		i := slices.IndexFunc(v.Files, func(f packages.File) bool { return f.Name == name })
		if i < 0 {
			s.notFound(w, r)
			return
		}
		v.File = &v.Files[i]
	}
	s.serveFile(w, r, v)
}

func (s *Server) pkgRetract(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pkg, ok := s.pkgOf(w, r, ref)
	if !ok {
		return
	}
	err := s.mayRetract(r.Context(), actorOf(&u), ref.Project)
	if err == nil {
		err = s.pkgs.Retract(r.Context(), ref.Project, pkg, r.PostFormValue("version"), actorOf(&u))
	}
	if err != nil {
		s.pkgFail(w, r, err)
		return
	}
	s.setFlash(w, "paquete-retirado")
	http.Redirect(w, r, ref.Base()+"/paquetes/"+pkg.Format+"/"+url.PathEscape(pkg.Name), http.StatusSeeOther)
}

func (s *Server) pkgKeep(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pkg, ok := s.pkgOf(w, r, ref)
	if !ok {
		return
	}
	keep := 0
	var err error
	if raw := strings.TrimSpace(r.PostFormValue("conservar")); raw != "" {
		if keep, err = strconv.Atoi(raw); err != nil {
			err = textos.EntregaAConTexto(&packages.Error{Status: http.StatusUnprocessableEntity, Msg: textos.EntregaDPkgKeepNumber.En(idioma.ES)}, textos.EntregaDPkgKeepNumber)
		}
	}
	if err == nil {
		// Bajar el número borra para siempre lo que sobre en ese momento: exige lo mismo que retirar.
		err = s.mayRetract(r.Context(), actorOf(&u), ref.Project)
	}
	if err == nil {
		err = s.pkgs.SetKeep(r.Context(), ref.Project, pkg, keep, actorOf(&u))
	}
	if err != nil {
		s.pkgFail(w, r, err)
		return
	}
	s.auditPackage(r.Context(), ref.Project, "package.settings", pkgFullName(pkg.Format, ref.Org.Slug, pkg.Name), map[string]any{"conservar": keep})
	s.setFlash(w, "paquete-ajustes")
	http.Redirect(w, r, ref.Base()+"/paquetes/"+pkg.Format+"/"+url.PathEscape(pkg.Name), http.StatusSeeOther)
}
