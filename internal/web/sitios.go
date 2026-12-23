package web

// El sitio web de un proyecto, visto desde jighub (docs/diseno/SITIOS.md): la pestaña de ajustes, la puerta que da el pase a
// quien ve un proyecto que no es público y el apagado de la administración. Quien sirve los archivos es sitios_host.go. Sin
// JIGHUB_SITES_DOMAIN no se registra ninguna de estas rutas.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/sites"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func init() {
	auditLabels["site.enable"] = "Encendió el sitio web del proyecto"
	auditLabels["site.update"] = "Cambió el sitio web del proyecto"
	auditLabels["site.disable"] = "Apagó el sitio web del proyecto"
	auditLabels["site.block"] = "Apagó un sitio por administración"
	auditLabels["site.unblock"] = "Volvió a permitir un sitio"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		if s.sites == nil {
			return
		}
		g.HandleFunc("GET "+siteOpenPath, s.siteOpen)
		g.HandleFunc("GET /admin/sitios", s.adminOnly(s.adminSites))
		g.HandleFunc("POST /admin/sitios/{id}/apagar", s.adminOnly(s.adminSiteBlock))
		g.HandleFunc("POST /admin/sitios/{id}/permitir", s.adminOnly(s.adminSiteUnblock))
		p.HandleFunc("GET /{org}/{proj}/ajustes/sitio", s.project(s.siteSettings))
		p.HandleFunc("POST /{org}/{proj}/ajustes/sitio", s.project(s.siteSave))
		p.HandleFunc("POST /{org}/{proj}/ajustes/sitio/apagar", s.project(s.siteOff))
	})
}

type sitesOnKey struct{}

func withSites(ctx context.Context, on bool) context.Context {
	return context.WithValue(ctx, sitesOnKey{}, on)
}

func sitesOn(ctx context.Context) bool {
	on, _ := ctx.Value(sitesOnKey{}).(bool)
	return on
}

// withSiteTab añade «Sitio» tras «Presentación» en los ajustes, si la instalación sirve sitios.
func withSiteTab(ctx context.Context, base string, items []ui.TabItem) []ui.TabItem {
	if !sitesOn(ctx) {
		return items
	}
	at := len(items)
	for i, it := range items {
		if it.Key == "presentacion" {
			at = i + 1
		}
	}
	out := append([]ui.TabItem{}, items[:at]...)
	out = append(out, ui.TabItem{Key: "sitio", Label: "Sitio", Href: base + "/ajustes/sitio"})
	return append(out, items[at:]...)
}

func withSitesAdminTab(ctx context.Context, items []ui.TabItem) []ui.TabItem {
	if !sitesOn(ctx) {
		return items
	}
	return append(items, ui.TabItem{Key: "sitios", Label: "Sitios", Href: "/admin/sitios"})
}

// ---------- la puerta ----------

// siteOpen da el pase de un sitio a quien tiene sesión y ve el proyecto. Sin sesión se manda a entrar sin mirar qué sitio es,
// y lo que no se ve contesta como lo que no existe.
func (s *Server) siteOpen(w http.ResponseWriter, r *http.Request) {
	tok := sessionToken(r)
	if tok == "" {
		s.toLogin(w, r)
		return
	}
	// Sin las cookies del sitio, abrirlo daría vueltas entre los dos hosts. Se dice antes de mirar qué sitio es.
	if !s.sites.cookiesWork(s.cfg.Secure()) {
		s.fail(w, r, http.StatusForbidden, "Hace falta HTTPS", "Un sitio que no es público solo se abre por HTTPS, o en una dirección *.localhost al desarrollar.")
		return
	}
	q := r.URL.Query()
	host, back, challenge := q.Get("sitio"), q.Get("a"), q.Get("n")
	if !sites.LocalPath(back) {
		back = "/"
	}
	label, ours := sites.HostLabel(host+"."+s.sites.domain, s.sites.domain)
	valid := ours && host != "" && label == host
	// El pase se ata al secreto que deja el host del sitio: a quien llega sin su huella se le manda primero allí.
	if valid && !sites.ValidToken(challenge) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, s.siteURL(host)+back, http.StatusFound)
		return
	}
	// La organización sale de la dirección, no del sitio: su inicio de sesión único y su muro de dos pasos se deciden antes de
	// buscarlo, así a un miembro frenado le responde igual exista o no. La etiqueta recortada no la nombra: ahí no hay muro
	// ni vuelta a entrar, solo el 404 de lo que no existe.
	base := r.Context()
	ctx := base
	var named *store.Organization
	if slug, ok := sites.OrgInLabel(host); valid && ok {
		org, err := s.q.GetOrgBySlug(ctx, slug)
		switch {
		case err == nil:
			named = &org
		case !errors.Is(err, pgx.ErrNoRows):
			s.siteFail(w, r, err)
			return
		}
	}
	if named != nil {
		c, open, err := s.siteSessionCtx(rls.WithOrg(ctx, named.ID), auth.SessionHash(tok), named.ID)
		if err != nil {
			s.siteFail(w, r, err)
			return
		}
		if !open {
			s.toLogin(w, r)
			return
		}
		ctx = c
	}
	u, err := s.auth.UserFor(ctx, tok)
	if errors.Is(err, pgx.ErrNoRows) {
		s.toLogin(w, r)
		return
	}
	if err != nil {
		s.siteFail(w, r, err)
		return
	}
	if named != nil {
		r = r.WithContext(ctx)
		if s.strongAuthWall(w, r, *named, authz.ActorOf(u)) {
			return
		}
	}
	var t siteTarget
	found := false
	if valid {
		if t, found, err = s.resolveSite(base, host); err != nil {
			s.siteFail(w, r, err)
			return
		}
	}
	if !found {
		s.notFound(w, r)
		return
	}
	if named == nil {
		// Aquí r no cambia: el 404 de un sitio que no se puede ver ha de ser el mismo que el de uno que no existe.
		c, open, err := s.siteSessionCtx(rls.WithOrg(base, t.ref.Org.ID), auth.SessionHash(tok), t.ref.Org.ID)
		if err != nil {
			s.siteFail(w, r, err)
			return
		}
		if !open {
			s.notFound(w, r)
			return
		}
		ctx = c
	}
	if !s.canView(ctx, t.ref.Project, &u) {
		s.notFound(w, r)
		return
	}
	session, err := s.q.GetSessionID(ctx, auth.SessionHash(tok))
	if errors.Is(err, pgx.ErrNoRows) {
		s.toLogin(w, r)
		return
	}
	if err != nil {
		s.siteFail(w, r, err)
		return
	}
	pass := s.sites.signer.Seal(sites.KindPass, sites.Claims{Host: host, Project: t.ref.Project.ID, User: u.ID, Session: session,
		Browser: challenge, Expires: time.Now().Add(sites.PassTTL)})
	to := s.siteURL(host) + siteEnterPath + "?" + url.Values{"pase": {pass}, "a": {back}}.Encode()
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.render(w, r, http.StatusOK, sitePassPage(to))
}

func (s *Server) siteFail(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "sitios", "ruta", r.URL.Path, "error", err)
	s.fail(w, r, http.StatusServiceUnavailable, "No pudimos abrir el sitio", "Falló una lectura. Vuelve a cargar en unos segundos.")
}

// ---------- ajustes del proyecto ----------

// SiteSettingsVM es la pestaña «Sitio».
type SiteSettingsVM struct {
	ProjectSettingsVM
	On, Blocked, Withdrawn, Public, Person bool
	BlockedReason, Folder, Mode, URL       string
	VerifyOn, NoStatus, NoIndex            bool
	Tip                                    uint64
	Published                              uint64 // el @N que se sirve; 0, ninguno
	FolderError                            string
	Preview, PreviewURL, PreviewError      string
	label                                  string
}

func (s *Server) siteVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (SiteSettingsVM, accounts.Caller, bool) {
	base, c, ok := s.settingsBase(w, r, ref, u, "sitio", "Sitio")
	if !ok {
		return SiteSettingsVM{}, c, false
	}
	ctx := r.Context()
	p := ref.Project
	vm := SiteSettingsVM{ProjectSettingsVM: base, Mode: sites.ModeGreen, Person: c.Actor.IsHuman(), Public: p.Visibility == authz.VisPublic,
		label: sites.Label(ref.Org.Slug, p.Slug, p.ID)}
	vm.URL = s.siteURL(vm.label)
	row, err := s.q.GetProjectSite(ctx, p.ID)
	switch {
	case err == nil:
		vm.On, vm.Blocked, vm.BlockedReason = row.Enabled, row.BlockedAt.Valid, row.BlockedReason
		vm.Folder, vm.Mode = row.Folder, row.Mode
	case !errors.Is(err, pgx.ErrNoRows):
		s.siteFail(w, r, err)
		return vm, c, false
	}
	if vm.Withdrawn, err = s.siteWithdrawn(ctx, p); err != nil {
		s.siteFail(w, r, err)
		return vm, c, false
	}
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		slog.WarnContext(ctx, "sitios: ajustes sin el estado de jig", "proyecto", p.Slug, "error", err)
		vm.NoStatus = true
		return vm, c, true
	}
	vm.VerifyOn, vm.Tip, vm.Published = st.VerifyOn, st.Tip, st.Green
	if vm.Mode == sites.ModeTrunk {
		vm.Published = st.Tip
	}
	if vm.On && vm.Published > 0 {
		info, err := s.catMemo(ctx, p, vm.Published, path.Join(vm.Folder, "index.html"))
		vm.NoIndex = jigd.IsNotFound(err) || err == nil && info.Kind != "file"
	}
	return vm, c, true
}

func (s *Server) siteSettings(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, _, ok := s.siteVM(w, r, ref, u)
	if !ok {
		return
	}
	if raw := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("ver")), "@"); raw != "" && vm.On {
		vm.Preview = raw
		n, err := strconv.ParseUint(raw, 10, 64)
		host, fits := sites.PreviewLabel(vm.label, n)
		switch {
		case err != nil || n == 0:
			vm.PreviewError = "Escribe el número de un cambio, por ejemplo 12."
		case !vm.NoStatus && n > vm.Tip:
			vm.PreviewError = fmt.Sprintf("El tronco va en @%d.", vm.Tip)
		case !fits:
			vm.PreviewError = "Ese número es demasiado grande."
		default:
			vm.PreviewURL = s.siteURL(host)
		}
	}
	s.render(w, r, http.StatusOK, siteSettingsPage(vm))
}

// siteSave enciende o cambia el sitio desde la web, con la sesión de una persona. Un agente lo hace por /api/v1 (api/sitios.go).
func (s *Server) siteSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, c, ok := s.siteVM(w, r, ref, u)
	if !ok {
		return
	}
	if !vm.Person {
		s.fail(w, r, http.StatusForbidden, "En la web, solo una persona", "Un agente enciende y cambia el sitio por la API, MCP o jh.")
		return
	}
	ctx := r.Context()
	to := ref.Base() + "/ajustes/sitio"
	mode := formVal(r, "publicar")
	if mode != sites.ModeTrunk && mode != sites.ModeGreen {
		s.fail(w, r, http.StatusBadRequest, "No entendimos esa petición", "Elige cuándo se publica.")
		return
	}
	raw := formVal(r, "carpeta")
	refuse := func(why string) {
		vm.Folder, vm.Mode, vm.FolderError = raw, mode, why
		s.render(w, r, http.StatusUnprocessableEntity, siteSettingsPage(vm))
	}
	folder, err := sites.CleanFolder(raw)
	if err != nil {
		refuse(err.Error())
		return
	}
	// Con jig caído no se puede mirar el tronco: solo se admiten la raíz o la carpeta que ya se publicaba.
	if vm.NoStatus && folder != "" && !(vm.On && folder == vm.Folder) {
		refuse("No podemos comprobar la carpeta porque el proyecto en jig no responde. Vuelve a probar en unos segundos.")
		return
	}
	missing, err := s.siteFolderMissing(ctx, ref.Project, vm.Tip, folder)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if missing {
		refuse(fmt.Sprintf("En @%d no hay ninguna carpeta «%s».", vm.Tip, folder))
		return
	}
	_, err = s.q.SaveProjectSite(ctx, store.SaveProjectSiteParams{ProjectID: ref.Project.ID, Label: vm.label, Folder: folder, Mode: mode, EnabledBy: &u.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		s.finish(w, r, to, errString("La administración de la instalación apagó este sitio: no se puede encender hasta que lo permita."), "")
		return
	}
	if err != nil {
		s.siteFail(w, r, err)
		return
	}
	action, done := "site.enable", "El sitio quedó encendido."
	if vm.On {
		action, done = "site.update", "Sitio guardado."
	}
	s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "project",
		ResourceID: ref.Project.ID.String(), IP: c.IP, Detail: map[string]any{"carpeta": folder, "publicar": mode}}.By(c.Actor))
	if !vm.On {
		hechos.Anotar(ctx, s.q, ref.Project, hechos.SiteEnabled, c.Actor, nil)
		hechos.AvisarSitio(ctx, s.q, ref.Project, c.Actor, true)
	}
	s.finish(w, r, to, nil, done)
}

func (s *Server) siteOff(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	_, c, ok := s.settingsBase(w, r, ref, u, "sitio", "Sitio")
	if !ok {
		return
	}
	ctx := r.Context()
	n, err := s.q.DisableProjectSite(ctx, ref.Project.ID)
	if err != nil {
		s.siteFail(w, r, err)
		return
	}
	if n > 0 {
		s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &ref.Org.ID, Action: "site.disable", ResourceKind: "project",
			ResourceID: ref.Project.ID.String(), IP: c.IP}.By(c.Actor))
		hechos.Anotar(ctx, s.q, ref.Project, hechos.SiteDisabled, c.Actor, nil)
		hechos.AvisarSitio(ctx, s.q, ref.Project, c.Actor, false)
	}
	s.finish(w, r, ref.Base()+"/ajustes/sitio", nil, "El sitio quedó apagado.")
}

// siteFolderMissing dice si en @tip folder no es una carpeta. La raíz siempre está, y sin tronco no hay nada que mirar.
func (s *Server) siteFolderMissing(ctx context.Context, p store.Project, tip uint64, folder string) (bool, error) {
	if folder == "" || tip == 0 {
		return false, nil
	}
	info, err := s.catMemo(ctx, p, tip, folder)
	if siteAbsent(err) {
		return true, nil
	}
	return err == nil && info.Kind != "dir", err
}

// siteFolderCheck es siteFolderMissing en la punta del tronco, para la API.
func (s *Server) siteFolderCheck(ctx context.Context, p store.Project, folder string) (uint64, bool, error) {
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		return 0, false, err
	}
	missing, err := s.siteFolderMissing(ctx, p, st.Tip, folder)
	return st.Tip, missing, err
}

// siteServing es qué sirve ahora un sitio encendido de p, con las mismas reglas que serveSiteFile, para la API.
func (s *Server) siteServing(ctx context.Context, p store.Project, folder, mode string) (api.SiteServing, error) {
	anon := authz.WithActor(ctx, func() authz.Actor { return authz.Anonymous() })
	v := api.SiteServing{LoginRequired: !s.canView(anon, p, nil)}
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		return v, err
	}
	v.Tip, v.VerifyOn, v.Verifying, v.Published = st.Tip, st.VerifyOn, st.Verifying, st.Green
	if mode == sites.ModeTrunk {
		v.Published = st.Tip
	}
	if v.Published == 0 {
		return v, nil
	}
	if v.FolderMissing, err = s.siteFolderMissing(ctx, p, v.Published, folder); err != nil || v.FolderMissing {
		return v, err
	}
	info, err := s.catMemo(ctx, p, v.Published, path.Join(folder, "index.html"))
	if siteAbsent(err) {
		v.NoIndex = true
		return v, nil
	}
	v.NoIndex = err == nil && info.Kind != "file"
	return v, err
}

// ---------- administración de la instalación ----------

const adminSitesPageSize = 50

// AdminSiteRow es un sitio con su dirección.
type AdminSiteRow struct {
	store.ListProjectSitesRow
	URL string
}

// AdminSitesVM es /admin/sitios.
type AdminSitesVM struct {
	Page
	Rows []AdminSiteRow
	N    int
	More bool
}

func (s *Server) adminSites(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	n, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	n = min(max(n, 1), 10000)
	all := rls.Maintenance(r.Context(), "administración: los sitios web de todos los proyectos")
	rows, err := s.q.ListProjectSites(all, store.ListProjectSitesParams{PageSize: adminSitesPageSize + 1, Skip: int32((n - 1) * adminSitesPageSize)})
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	vm := AdminSitesVM{Page: s.adminPage(w, r, u, "Sitios web", "Sitios web"), N: n}
	if len(rows) > adminSitesPageSize {
		vm.More, rows = true, rows[:adminSitesPageSize]
	}
	for _, row := range rows {
		vm.Rows = append(vm.Rows, AdminSiteRow{ListProjectSitesRow: row, URL: s.siteURL(row.Label)})
	}
	s.render(w, r, http.StatusOK, adminSitesPage(vm))
}

// adminSiteProject lee el proyecto de {id} para que una persona de la administración (adminOnly ya lo comprobó) actúe sobre
// su sitio.
func (s *Server) adminSiteProject(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Project, context.Context, bool) {
	ctx := rls.Maintenance(r.Context(), "administración: apagar o permitir el sitio de un proyecto")
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !c.Actor.IsHuman() {
		s.notFound(w, r)
		return store.Project{}, ctx, false
	}
	p, err := s.q.GetProjectByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		s.notFound(w, r)
		return p, ctx, false
	}
	if err != nil {
		s.adminFail(w, r, err)
		return p, ctx, false
	}
	return p, ctx, true
}

func (s *Server) adminSiteBlock(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	p, ctx, ok := s.adminSiteProject(w, r, c)
	if !ok {
		return
	}
	reason := formVal(r, "motivo")
	if reason == "" || len(reason) > 500 {
		s.finish(w, r, "/admin/sitios", errString("Escribe el motivo del apagado, hasta 500 caracteres."), "")
		return
	}
	n, err := s.q.BlockProjectSite(ctx, store.BlockProjectSiteParams{BlockedBy: &u.ID, BlockedReason: reason, ProjectID: p.ID})
	if err == nil && n > 0 {
		s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "site.block", ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"motivo": reason}}.By(c.Actor))
	}
	s.finish(w, r, "/admin/sitios", err, "Sitio apagado. No se puede volver a encender hasta que lo permitas.")
}

func (s *Server) adminSiteUnblock(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	p, ctx, ok := s.adminSiteProject(w, r, c)
	if !ok {
		return
	}
	n, err := s.q.UnblockProjectSite(ctx, p.ID)
	if err == nil && n > 0 {
		s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "site.unblock", ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP}.By(c.Actor))
	}
	s.finish(w, r, "/admin/sitios", err, "Permitido. Quien mantiene el proyecto puede volver a encenderlo.")
}
