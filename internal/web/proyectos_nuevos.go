package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/terminalid"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Crear, primeros pasos, archivar y borrar (docs/PROYECTOS.md). El trabajo está en internal/onboarding; aquí solo
// están las pantallas y los formularios.

// removeProjectFiles borra del disco lo de un proyecto ya borrado.
func (s *Server) removeProjectFiles(id uuid.UUID) {
	s.rels.RemoveProjectFiles(id)
	s.pkgs.RemoveProjectFiles(id)
	if runs := s.TaskRuns(); runs != nil {
		runs.RemoveProjectFiles(id)
	}
}

// SetOnboarding conecta el servicio que crea e importa proyectos.
func (s *Server) SetOnboarding(o *onboarding.Service) {
	o.Quota, o.Space, o.Daily = s.quota, s.space, s.accounts.Daily
	o.OpenOwnSpace, o.CloseOwnSpace = s.accounts.OpenOwnSpace, s.accounts.CloseOwnSpace
	o.Copier = s.copier()
	if s.jd != nil {
		o.Secrets = s.claves
	}
	o.RemoveFiles = s.removeProjectFiles
	o.Purged = s.conv.Purged // un proyecto borrado no vuelve al restaurar
	o.SweepFiles = func(ctx context.Context) {
		s.rels.SweepFiles(ctx)
		s.pkgs.SweepFiles(ctx)
	}
	o.ConfirmClosed, o.TellPublic = s.accounts.ConfirmClosed, s.accounts.TellPublic
	o.Remote = s.cfg.JigdRemoteURL()
	s.onb = o
	o.OnPushPaused = s.bridge.PushMirrorPaused
	s.api.SetTemplates(o)
}

func (s *Server) registerProyectosNuevos(g, p *http.ServeMux) {
	g.HandleFunc("POST /ajustes/espacio-personal", s.acct(s.ownSpaceCreate))
	g.HandleFunc("GET /nuevo", s.acct(s.opening(s.newProjectForm)))
	g.HandleFunc("POST /nuevo", s.acct(s.opening(s.newProjectPost)))
	g.HandleFunc("GET /nuevo/nombre", s.acct(s.nameCheck))
	g.HandleFunc("GET /nuevo/visibilidad", s.acct(s.opening(s.visibilityField)))
	g.HandleFunc("GET /nuevo/plantilla", s.acct(s.opening(s.fromTemplateForm)))
	g.HandleFunc("POST /nuevo/plantilla", s.acct(s.opening(s.fromTemplatePost)))
	g.HandleFunc("GET /importar", s.acct(s.importRedirect))
	g.HandleFunc("POST /importar", s.acct(s.importRedirect))
	p.HandleFunc("GET /{org}/{proj}/primeros-pasos", s.project(s.firstSteps))
	p.HandleFunc("GET /{org}/{proj}/ajustes/avanzado", s.project(s.advancedSettings))
	p.HandleFunc("POST /{org}/{proj}/ajustes/archivar", s.project(s.archivePost))
	p.HandleFunc("POST /{org}/{proj}/ajustes/borrar", s.project(s.deletePost))
	p.HandleFunc("POST /{org}/{proj}/ajustes/desenlazar", s.project(s.unlinkPost))
	p.HandleFunc("GET /{org}/{proj}/ajustes/traspasar", s.project(s.transferPage))
	p.HandleFunc("POST /{org}/{proj}/ajustes/traspasar", s.project(s.transferPost))
	p.HandleFunc("POST /{org}/{proj}/ajustes/plantilla", s.project(s.writer(authz.ProjectSettings, s.templateMarkPost)))
}

// ---------- formularios ----------

func visOptions(selected string) []vbase.VisOpt {
	return visOptionsIn(idioma.Con(context.Background(), string(idioma.ES)), selected)
}

// visOptionsIn son las tres visibilidades de un formulario de alta, en el idioma de ctx.
func visOptionsIn(ctx context.Context, selected string) []vbase.VisOpt {
	out := []vbase.VisOpt{
		{Value: authz.VisPrivate, Label: textos.ComunPrivado.T(ctx), Hint: textos.ProyectoAjustesNuevoPrivadoAyuda.T(ctx)},
		{Value: authz.VisInternal, Label: textos.ProyectoAjustesRegInterno.T(ctx), Hint: textos.ProyectoAjustesNvoTodaOrg.T(ctx)},
		{Value: authz.VisPublic, Label: textos.ComunPublico.T(ctx), Hint: textos.ProyectoAjustesNuevoPublicoAyuda.T(ctx)},
	}
	for i := range out {
		out[i].Checked = out[i].Value == selected
	}
	return out
}

// newProjectVis añade a «Público» el enlace para hacer pública la organización elegida, si es privada.
func (s *Server) newProjectVis(ctx context.Context, u store.User, orgs []vbase.OrgChoice, selected string) []vbase.VisOpt {
	out := visOptionsIn(ctx, selected)
	for _, o := range orgs {
		if o.Selected {
			org, err := s.q.GetOrgBySlug(ctx, o.Slug)
			if err != nil {
				continue
			}
			if org.Private && !s.isOwnSpace(ctx, u, org.ID) { // el propio se abre solo al publicar
				s.visSwitchLink(ctx, &out[len(out)-1], u, org, "/nuevo?org="+org.Slug)
			}
			if rules, err := accounts.RulesOfOrg(ctx, s.q, org.ID); err == nil {
				for i := range out {
					if !accounts.VisibilityAllowed(rules, out[i].Value) {
						out[i].Disabled, out[i].Hint, out[i].Link = true, textos.ProyectoAjustesNuevoNoAdmiten.T(ctx, org.Name), ""
					}
				}
			}
		}
	}
	return out
}

func (s *Server) orgChoices(ctx context.Context, u store.User, want string) []vbase.OrgChoice {
	var out []vbase.OrgChoice
	orgs := s.derivableOrgs(ctx, u)
	// El espacio propio va primero y es el dueño por omisión.
	own := slices.IndexFunc(orgs, func(o store.Organization) bool { return s.isOwnSpace(ctx, u, o.ID) })
	if own > 0 {
		mine := orgs[own]
		orgs = slices.Insert(slices.Delete(orgs, own, own+1), 0, mine)
	}
	pick := slices.IndexFunc(orgs, func(o store.Organization) bool { return strings.EqualFold(o.Slug, want) })
	if pick < 0 && own < 0 {
		// Sin espacio propio: la organización de esta instalación, si puede crear en ella.
		pick = slices.IndexFunc(orgs, func(o store.Organization) bool { return o.ID == s.org.ID })
	}
	pick = max(pick, 0)
	for i, o := range orgs {
		name := o.Name
		if i == 0 && own >= 0 {
			name = textos.ProyectoAjustesNuevoTu.T(ctx, o.Slug)
		}
		out = append(out, vbase.OrgChoice{Slug: o.Slug, Name: name, Selected: i == pick})
	}
	return out
}

// otherOwner avisa de que el dueño elegido no es el que pedía la dirección, porque ahí no puede crear. No repite el nombre pedido y dice lo
// mismo de una organización que no existe.
func otherOwner(ctx context.Context, orgs []vbase.OrgChoice, want string) string {
	if want == "" || len(want) > 40 || strings.IndexFunc(want, notInSlug) >= 0 {
		return ""
	}
	for _, o := range orgs {
		if o.Selected && !strings.EqualFold(o.Slug, want) {
			return textos.ProyectoAjustesNuevoNoPuedesAhi.T(ctx, o.Name)
		}
	}
	return ""
}

func notInSlug(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
}

// isOwnSpace dice si esa organización es el espacio personal de u.
func (s *Server) isOwnSpace(ctx context.Context, u store.User, org uuid.UUID) bool {
	mine, err := s.q.PersonalSpaceOf(rls.Maintenance(ctx, "saber cuál es el espacio propio"), u.ID) // idioma: no
	return err == nil && mine == org
}

// ensureSpace da a u su espacio personal si le falta (accounts.EnsurePersonalSpace).
func (s *Server) ensureSpace(ctx context.Context, u store.User) {
	if err := s.accounts.EnsurePersonalSpace(ctx, u, ""); err != nil && !errors.Is(err, accounts.ErrSpaceNameTaken) {
		slog.ErrorContext(ctx, "no se pudo crear el espacio personal", "usuario", u.Handle, "error", err)
	}
}

// lacksSpace dice si u puede tener espacio personal en esta instalación y no lo tiene: las altas por SSO o SCIM no pasan por
// newAccount.
func (s *Server) lacksSpace(ctx context.Context, u store.User) bool {
	if !s.cfg.OpenOrgs || u.Kind != "person" {
		return false
	}
	_, err := s.q.PersonalSpaceOf(rls.Maintenance(ctx, "saber si la cuenta tiene espacio propio"), u.ID) // idioma: no
	return errors.Is(err, pgx.ErrNoRows)
}

// ownSpaceCreate crea el espacio personal de quien lo pide desde su sesión: con las mismas condiciones y topes que el alta.
func (s *Server) ownSpaceCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	to := local(r.PostFormValue("volver"), "/orgs")
	if !s.lacksSpace(ctx, u) {
		s.finish(w, r, to, nil, "")
		return
	}
	if s.termsOn() {
		if err := s.recordTerms(r, u, viaOwnSpace); err != nil {
			slog.ErrorContext(ctx, "no se pudo registrar la aceptación de las condiciones", "usuario", u.Handle, "error", err)
		}
	}
	err := s.accounts.EnsurePersonalSpace(ctx, u, c.IP)
	if errors.Is(err, accounts.ErrSpaceNameTaken) {
		err = errString(textos.ProyectoAjustesNuevoEspacioOcupado.T(ctx))
	}
	s.finish(w, r, to, err, textos.ProyectoAjustesNuevoEspacioCreado.T(ctx))
}

func (s *Server) onbReady(w http.ResponseWriter, r *http.Request) bool {
	if s.onb == nil {
		s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoAjustesNuevoNoDisponible.T(r.Context()), textos.ProyectoAjustesNuevoSinServicio.T(r.Context()))
		return false
	}
	return true
}

func (s *Server) newProjectForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.onbReady(w, r) || s.sentToCreateOrg(w, r, u) {
		return
	}
	orgs := s.orgChoices(r.Context(), u, r.URL.Query().Get("org"))
	remote := s.cfg.JigdRemoteURL() != ""
	vm := vcodigo.NewProjectVM{Orgs: orgs, Val: map[string]string{"visibilidad": s.proposedFor(r.Context(), orgs), "plantilla": onboarding.TemplateEmpty},
		Checked: map[string]bool{"subir_repo": remote, "readme": true, "gitignore": true, "jigtoml": s.jigFolders()}, Templates: onboarding.Templates, Lic: onboarding.Licenses,
		CanUpload: remote, CanCreateOrg: s.canCreateOrg(u), Usage: s.usoProyectos(r.Context(), u.ID)}
	vm.Vis = s.newProjectVis(r.Context(), u, vm.Orgs, vm.Val["visibilidad"])
	vm.Notice = otherOwner(r.Context(), orgs, r.URL.Query().Get("org"))
	vm.Page = s.pageFor(w, r, u, textos.ProyectoAjustesNuevoTitulo.T(r.Context()), "proyectos", vbase.Crumb{Label: textos.ComunProyectos.T(r.Context()), Href: "/proyectos"}, vbase.Crumb{Label: textos.ProyectoAjustesNuevo.T(r.Context())})
	s.render(w, r, http.StatusOK, vcodigo.NewProjectPage(vm))
}

// sentToCreateOrg manda a crear la organización a quien, en la nube, todavía no tiene ninguna.
func (s *Server) sentToCreateOrg(w http.ResponseWriter, r *http.Request, u store.User) bool {
	if !s.needsOrg(r.Context(), u) {
		return false
	}
	s.avisoSet(w, "info", textos.ProyectoAjustesNuevoPrimeroOrg.T(r.Context()))
	http.Redirect(w, r, "/orgs", http.StatusSeeOther)
	return true
}

// userMessage traduce un fallo a lo que se dice en el formulario. Responde 422 también cuando la culpa no es de quien
// lo envió: htmx descarta el cuerpo de un 5xx y el mensaje no se vería.
func (s *Server) userMessage(err error) (msg string, status int) {
	return s.userMessageIn(idioma.Con(context.Background(), string(idioma.ES)), err)
}

// userMessageIn es userMessage en el idioma de ctx.
func (s *Server) userMessageIn(ctx context.Context, err error) (msg string, status int) {
	var f *onboarding.Failure
	switch {
	case accounts.KindOf(err) == accounts.KindForbidden:
		return idioma.Mensaje(ctx, err), http.StatusForbidden
	case accounts.KindOf(err) == accounts.KindNotFound:
		return idioma.Mensaje(ctx, err), http.StatusNotFound
	case accounts.KindOf(err) == accounts.KindRate:
		return idioma.Mensaje(ctx, err), http.StatusTooManyRequests
	case accounts.KindOf(err) != 0:
		return idioma.Mensaje(ctx, err), http.StatusUnprocessableEntity
	case errors.As(err, &f):
		return f.Msg, http.StatusUnprocessableEntity
	case errors.Is(err, jigd.ErrUnavailable):
		return textos.ProyectoAjustesNuevoJigNoResponde.T(ctx), http.StatusUnprocessableEntity
	}
	slog.Error("proyectos: error inesperado", "error", err)
	return textos.ProyectoAjustesNuevoFallo.T(ctx), http.StatusUnprocessableEntity
}

func (s *Server) newProjectPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, formVal(r, "org"))
	if err == nil && !s.mayName(ctx, c, org, u) {
		err = pgx.ErrNoRows
	}
	val := map[string]string{"org": formVal(r, "org"), "nombre": formVal(r, "nombre"), "titulo": formVal(r, "titulo"), "descripcion": formVal(r, "descripcion"),
		"visibilidad": formVal(r, "visibilidad"), "plantilla": formVal(r, "plantilla"), "licencia": formVal(r, "licencia"), "titular": formVal(r, "titular")}
	// Sin decir nada vale la de la organización, resuelta aquí: si es pública también pide confirmar.
	if val["visibilidad"] == "" {
		val["visibilidad"] = s.proposedFor(ctx, s.orgChoices(ctx, u, val["org"]))
	}
	if val["plantilla"] == "" {
		val["plantilla"] = onboarding.TemplateEmpty
	}
	checked := map[string]bool{"readme": r.PostFormValue("readme") != "", "gitignore": r.PostFormValue("gitignore") != "", "jigtoml": r.PostFormValue("jigtoml") != ""}
	upload := r.PostFormValue("subir_repo") != "" && s.cfg.JigdRemoteURL() != ""
	checked["subir_repo"] = upload
	// La dirección es la del «git clone» de los primeros pasos. Se comprueba antes de pedir confirmación, que copia el formulario
	// entero: lo que no se puede repetir sale antes.
	noStore(w)
	address := formVal(r, "url")
	badAddress := upload && address != "" && !validCloneAddress(address)
	if !upload || badAddress {
		address = ""
		r.PostForm.Del("url")
	}
	val["url"] = address
	redo := func(msg string, status int) {
		vm := vcodigo.NewProjectVM{Orgs: s.orgChoices(ctx, u, val["org"]), Val: val, Checked: checked, Vis: s.newProjectVis(ctx, u, s.orgChoices(ctx, u, val["org"]), val["visibilidad"]), Templates: onboarding.Templates, Lic: onboarding.Licenses, Error: msg, CanUpload: s.cfg.JigdRemoteURL() != "", CanCreateOrg: s.canCreateOrg(u)}
		vm.Page = s.pageFor(w, r, u, textos.ProyectoAjustesNuevoTitulo.T(r.Context()), "proyectos", vbase.Crumb{Label: textos.ComunProyectos.T(r.Context()), Href: "/proyectos"}, vbase.Crumb{Label: textos.ProyectoAjustesNuevo.T(r.Context())})
		if status != http.StatusUnprocessableEntity {
			setNotice(w, r, msg)
		}
		s.render(w, r, status, vcodigo.NewProjectPage(vm))
	}
	if badAddress {
		redo(textos.EntregaDBadCloneAddress.T(r.Context()), http.StatusUnprocessableEntity)
		return
	}
	if err != nil {
		redo(textos.ProyectoAjustesNuevoEligeOrg.T(ctx), http.StatusUnprocessableEntity)
		return
	}
	initial := onboarding.Initial{Readme: checked["readme"], License: val["licencia"], Gitignore: checked["gitignore"], JigToml: checked["jigtoml"],
		Template: val["plantilla"], Holder: val["titular"]}
	if upload { // jig solo admite una historia en un proyecto sin ningún archivo, venga lo que venga marcado
		initial = onboarding.Initial{Template: onboarding.TemplateEmpty}
	}
	p, err := s.onb.Create(ctx, c, onboarding.NewProject{Org: org, Name: val["nombre"], Title: val["titulo"], Description: val["descripcion"], Visibility: val["visibilidad"],
		Initial: initial})
	if err != nil {
		msg, status := s.userMessageIn(ctx, err)
		redo(msg, limitStatus(w, r, err, status))
		return
	}
	base := "/" + org.Slug + "/" + p.Slug
	s.setCloneAddress(w, base, address)
	to := base + "/primeros-pasos?nuevo=1"
	if upload {
		to += "&subir=1#traer-repo"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// mayName dice si a quien manda un formulario se le puede nombrar esa organización: puede crear en ella o ve su perfil. Si no, se
// contesta como si no existiera.
func (s *Server) mayName(ctx context.Context, c accounts.Caller, org store.Organization, u store.User) bool {
	return s.authz.Can(rls.WithOrg(ctx, org.ID), c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) || s.orgShown(ctx, org, &u)
}

// nameCheck responde el estado de un nombre mientras se escribe: un fragmento, no una página. Solo para las organizaciones donde
// quien pregunta puede crear; las demás se responden como una que no existe.
func (s *Server) nameCheck(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	w.Header().Set("Cache-Control", "no-store")
	name := strings.TrimSpace(r.URL.Query().Get("nombre"))
	if name == "" || s.onb == nil {
		s.render(w, r, http.StatusOK, vbase.NameStatus("", ""))
		return
	}
	org, err := s.q.GetOrgBySlug(r.Context(), r.URL.Query().Get("org"))
	ctx := rls.WithOrg(r.Context(), org.ID)
	if err != nil || !s.authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		s.render(w, r, http.StatusOK, vbase.NameStatus("", ""))
		return
	}
	if err := s.onb.CheckName(ctx, org, name); err != nil {
		msg, _ := s.userMessageIn(ctx, err)
		s.render(w, r, http.StatusOK, vbase.NameStatus("peligro", msg))
		return
	}
	s.render(w, r, http.StatusOK, vbase.NameStatus("ok", textos.ProyectoAjustesNuevoNombreLibre.T(ctx)))
}

// /importar era traer un repositorio por su dirección: ahora es «Nuevo proyecto», que enseña cómo subirlo (subir_repo.go). No
// se lee nada de lo enviado: ni se guarda ni se repite.
func (s *Server) importRedirect(w http.ResponseWriter, r *http.Request, _ store.User, _ accounts.Caller) {
	to := "/nuevo"
	if org := r.URL.Query().Get("org"); org != "" {
		to += "?org=" + url.QueryEscape(org)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// ---------- primeros pasos ----------

func (s *Server) firstSteps(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	lang, hasToml := onboarding.LangOther, true
	vm := vcodigo.FirstStepsVM{Ref: ref}
	if u != nil {
		vm.CanLand, vm.CanAccess = s.can(ctx, u, authz.ProjectLand, ref), s.can(ctx, u, authz.ProjectAccess, ref)
	}
	vm.Fresh = vm.CanAccess && r.URL.Query().Get("nuevo") == "1" // solo a quien es dueño se le dice que lo es
	// ¿Tiene jig.toml en la punta? Si jigd no responde, no se sugiere nada: mejor callar que decir algo falso.
	st, err := s.loadStatus(ctx, ref.Project)
	vm.Prueba = st.Prueba
	if err == nil && st.Tip > 0 {
		if _, err := s.jd.Cat(ctx, ref.Project.JigdProject, st.Tip, "jig.toml"); err != nil {
			hasToml = !jigd.IsNotFound(err)
		}
	}
	// Sin archivos esta pantalla hace de inicio: enseña las mismas fijadas y anuncios.
	if err == nil {
		var entries []vcodigo.Entry
		var terr error
		if st.Tip > 0 {
			entries, terr = s.treeMemo(ctx, ref.Project, st.Tip, "")
		}
		if terr == nil && len(entries) == 0 {
			vm.Talk = s.homeTalk(r, ref)
		}
	}
	vm.Guide = onboarding.FirstSteps(ref.Project.JigdProject, lang, hasToml)
	vm.WebOnly = !s.jigFolders()
	// Con jig abierto por red se trabaja desde otra máquina: ahí `git clone jig::` no sirve, y jh solo donde se reparte.
	if remote := s.cfg.JigdRemoteURL(); remote != "" {
		vm.GitByNet, vm.Guide.Git = true, nil
		if vm.CanLand && vbase.ReceiveOnly(ctx) {
			vm.PushCommand = "jig " + strings.Join(terminalid.JigPush(remote, ref.Project.JigdProject), " ")
		}
		vm.Guide.ByNetIn(r.Context(), s.cfg.BaseURL, remote, ref.Base(), ref.Project.JigdProject)
		if jhDir() != "" {
			vm.Guide.Git = onboarding.GitNetSteps(s.cfg.BaseURL, remote, ref.Org.Slug, ref.Project.Slug, ref.Project.Visibility)
		}
	}
	vm.NeedsFork = !vm.WebOnly && s.cfg.JigdRemoteURL() != "" && !vbase.CodeClosed(ctx) && s.jigNeedsFork(ctx, ref, u)
	if vm.CanLand {
		if op, org := s.visibleOrigin(ctx, ref.Project, u); op != nil && !s.jd.ReceiveOnly(ctx, op.JigdProject) {
			vm.OriginName = org.Slug + "/" + op.Slug
			vm.OriginHref = vbase.ProjectRef{Org: *org, Project: *op}.Base() + "/propuestas/nueva?derivado=" + ref.Org.Slug + "/" + ref.Project.Slug
			vm.Jh = jhDir() != ""
			// Un jig.toml sugerido entraría en el derivado y saldría en la propuesta.
			vm.Guide.Config = nil
			vm.Guide.ForkIn(r.Context(), vm.OriginName)
		}
	}
	var unread error // no se supo si está vacío: el paso de subir puede faltar
	if err == nil {
		if vm.Repo, unread = s.repoUploadOf(ctx, ref, u, st.Tip); unread != nil {
			s.logErr(r, unread)
		}
	}
	if st, ok := cloneStep(r); ok && len(vm.Repo.Git) > 0 {
		vm.Repo.Git = append([]onboarding.Step{st}, vm.Repo.Git...)
	}
	if r.URL.Query().Get("subir") != "1" {
		vm.Repo.Blocked = "" // solo se le explica a quien venía a subir
	} else {
		vm.Repo.Asked = len(vm.Repo.Steps) > 0
	}
	vm.Page = s.lite(w, r, ref, u, "", textos.ProyectoAjustesPasosTitulo.T(ctx), vbase.Crumb{Label: textos.ProyectoAjustesPasosTitulo.T(ctx)})
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Page.Flash, vm.Page.FlashKind = text, kind
	} else if unread != nil && vm.Page.Flash == "" {
		vm.Page.Flash, vm.Page.FlashKind = textos.ProyectoAjustesPasosNoArchivos.T(ctx), "aviso"
	}
	s.render(w, r, http.StatusOK, vcodigo.FirstStepsPage(vm))
}

// ---------- archivar y borrar ----------

func (s *Server) advancedSettings(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "avanzado", textos.AjustesArchivarBorrar.T(r.Context()))
	if !ok {
		return
	}
	vm := vcodigo.AdvancedVM{ProjectSettingsVM: base, Archived: ref.Project.ArchivedAt.Valid,
		CanDanger: s.authz.Can(r.Context(), authz.ActorOf(*u), authz.ProjectVisibility, authz.ProjectRes(ref.Project)),
		CanDelete: s.authz.Can(r.Context(), authz.ActorOf(*u), authz.ProjectDelete, authz.ProjectRes(ref.Project))}
	n, err := s.q.CountProjectStuff(r.Context(), ref.Project.ID)
	if err != nil { // «se pierden 0 cambios» antes de borrar engaña
		s.fail(w, r, http.StatusInternalServerError, textos.ErroresHCifras.T(r.Context()), err.Error())
		return
	}
	vm.Lands = int(n.Lands)
	if vm.IsTemplate, err = s.q.IsProjectTemplate(r.Context(), ref.Project.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesAvzNoCargar.T(r.Context()), textos.ProyectoAjustesExtMiraRegistro.T(r.Context()))
		return
	}
	if vm.CanDelete {
		vm.JigID = s.seenJigID(r.Context(), ref.Project)
	}
	vm.Unlinkable = ref.Project.JigdUnlinkedName == nil && s.jd.Unlinkable(r.Context(), ref.Project.JigdProject)
	s.render(w, r, http.StatusOK, vcodigo.AdvancedPage(vm))
}

func (s *Server) archivePost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	archive := formVal(r, "accion") != "reabrir"
	_, err := s.onb.Archive(r.Context(), c, ref.Project, archive)
	msg := textos.ProyectoAjustesAvzArchivado.T(r.Context())
	if !archive {
		msg = textos.ProyectoAjustesAvzReabierto.T(r.Context())
	}
	s.finish(w, r, ref.Base()+"/ajustes/avanzado", err, msg)
}

// unlinkPost desenlaza el proyecto de su origen (`jig push`).
func (s *Server) unlinkPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.Unlink(r.Context(), c, ref.Project, formVal(r, "confirmar"))
	s.finish(w, r, ref.Base()+"/ajustes/avanzado", err, textos.ProyectoAjustesAvzDesenlazado.T(r.Context()))
}

func (s *Server) deletePost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	// La organización puede pedir que aquí todo borrado deje margen (margen_borrado.go).
	if must, err := s.onb.RequiresGrace(r.Context(), ref.Org); err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/avanzado", err, "")
		return
	} else if must {
		s.avisoSet(w, "aviso", textos.ProyectoAjustesAvzConMargen.T(r.Context()))
		http.Redirect(w, r, ref.Base()+deletionPath, http.StatusSeeOther)
		return
	}
	res, err := s.onb.Delete(r.Context(), c, ref.Project, formVal(r, "confirmar"), formVal(r, "jig_id"))
	s.cache.drop("") // lo guardado por nombre de jig (diffs, árboles…) no puede salir en un proyecto nuevo con el mismo nombre
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/avanzado", err, "")
		return
	}
	s.avisoSet(w, "ok", deletedNoticeIn(r.Context(), deletedName(ref.Org.Slug, ref.Project), res, s.recoverHowIn(r.Context())...))
	http.Redirect(w, r, "/proyectos", http.StatusSeeOther)
}

// seenJigID es el id de jig del proyecto que la persona ve al confirmar un borrado: el que jighub registró y, si aún no tiene,
// el que jig da ahora. Vacío si no se sabe.
func (s *Server) seenJigID(ctx context.Context, p store.Project) string {
	if p.JigdProjectID != nil {
		return *p.JigdProjectID
	}
	info, err := s.jd.ProjectInfo(ctx, p.JigdProject)
	if err != nil {
		return ""
	}
	return info.ProjectID
}

// recoverHow es cómo se pide recuperar un proyecto borrado donde no hay acceso al servidor de jig (la nube). Vacío: lo que
// dice deletedNotice por defecto.
func (s *Server) recoverHow() []string {
	return s.recoverHowIn(idioma.Con(context.Background(), string(idioma.ES)))
}

// recoverHowIn es recoverHow en el idioma de ctx.
func (s *Server) recoverHowIn(ctx context.Context) []string {
	if s.jigFolders() {
		return nil
	}
	if c := s.cfg.AbuseContact; c != "" {
		return []string{textos.ProyectoAjustesAvzSoporteA.T(ctx, c)}
	}
	return []string{textos.ProyectoAjustesAvzSoporte.T(ctx)}
}

// deletedName es cómo se nombra lo borrado. Un derivado suele llevar el título de su original: con solo el título parecería
// que se borró ese, así que cuando no coincide con la dirección se dice la dirección.
func deletedName(org string, p store.Project) string {
	if p.Name == p.Slug {
		return p.Name
	}
	return org + "/" + p.Slug
}

// deletedNotice dice qué quedó tras borrar: con respaldo, o que no se puede recuperar.
func deletedNotice(name string, res jigd.Deleted, after ...string) string {
	return deletedNoticeIn(idioma.Con(context.Background(), string(idioma.ES)), name, res, after...)
}

// deletedNoticeIn es deletedNotice en el idioma de ctx.
func deletedNoticeIn(ctx context.Context, name string, res jigd.Deleted, after ...string) string {
	msg := textos.ProyectoAjustesAvzBorrado.T(ctx, name)
	how := textos.ProyectoAjustesAvzRecuperar.T(ctx)
	if len(after) > 0 {
		how = after[0]
	}
	switch {
	case res.Backup.Confirmed() && res.Backup.ExpiresMs == 0:
		msg += " " + textos.ProyectoAjustesAvzRespaldoSinFecha.T(ctx, how)
	case res.Backup.Confirmed():
		expires := time.UnixMilli(res.Backup.ExpiresMs)
		until := fechaLarga(expires)
		if idioma.Actual(ctx) != idioma.ES {
			until = idioma.Dia(ctx, expires)
		}
		msg += " " + textos.ProyectoAjustesAvzRespaldoHasta.T(ctx, until, how)
	case res.BackupSkipped == "over_cap":
		msg += " " + textos.ProyectoAjustesAvzNoCabia.T(ctx)
	case res.BackupSkipped != "":
		msg += " " + textos.ProyectoAjustesAvzSinRespaldo.T(ctx)
	default:
		msg += " " + textos.ProyectoAjustesAvzSinConfirmar.T(ctx)
	}
	if len(res.Warnings) > 0 {
		msg += " " + textos.ProyectoAjustesAvzRestos.T(ctx, strings.Join(res.Warnings, "; "))
	}
	return msg
}

// archivedWrites es la lista cerrada de lo que se puede escribir en un proyecto archivado: reabrirlo, borrarlo y lo que no lo cambia.
// Son patrones tal como se registran: una ruta nueva queda bloqueada mientras nadie la añada aquí.
var archivedWrites = []string{
	"POST /{org}/{proj}/comunidad/gente/quitar", // quitarse de los reconocimientos; lo de otra cuenta lo rechaza el manejador
	"POST /{org}/{proj}/ajustes/archivar",
	"POST /{org}/{proj}/ajustes/borrar",
	"POST /{org}/{proj}/ajustes/borrado-programado", // programar o cancelar el borrado
	// Apagar el sitio web deja de publicar: no cambia el proyecto.
	"POST /{org}/{proj}/ajustes/sitio/apagar",
	"POST /{org}/{proj}/issues/exportar",
	// Exportar el proyecto lee: archivado también se puede llevar.
	"POST /{org}/{proj}/ajustes/exportar",
	// Destacar, seguir e irse son de quien llama.
	"POST /{org}/{proj}/estrella",
	"POST /{org}/{proj}/observar",
	"POST /{org}/{proj}/dejar",
	"POST /{org}/{proj}/discusiones-leidas",
	// Seguir o silenciar un issue o una propuesta.
	"POST /{org}/{proj}/issues/{n}/suscripcion",
	"POST /{org}/{proj}/propuestas/{n}/suscripcion",
	// Retirar lo que una misma ofreció.
	"POST /{org}/{proj}/ofrecimientos/retirar",
	// Cortar una ejecución que quedó viva, o borrar lo que dejó escrito, tampoco reabre nada.
	"POST /{org}/{proj}/tareas/ejecuciones/{id}/cancelar",
	"POST /{org}/{proj}/tareas/ejecuciones/{id}/borrar",
	"POST /{org}/{proj}/preguntas/{id}/borrar",
	"POST /{org}/{proj}/ajustes/espacio/liberar", // lo mismo, lo antiguo de golpe
}

// archivedForms son las pantallas que solo sirven para escribir: en un archivado no se pintan, que su envío se rechaza.
var archivedForms = []string{
	"GET /{org}/{proj}/issues/nuevo",
	"GET /{org}/{proj}/issues/plan",
	"GET /{org}/{proj}/issues/{n}/plan",
	"GET /{org}/{proj}/issues/importar",
	"GET /{org}/{proj}/issues/importar/csv",
	"GET /{org}/{proj}/issues/importar-jighub",
}

// archivedRefuses dice si un proyecto archivado rechaza esta petición: todo lo que escribe, salvo archivedWrites, y las pantallas
// de archivedForms. Decide la ruta que casó, nunca la dirección: llega decodificada y un %2F dentro de un parámetro la hace
// acabar en lo que se quiera.
func archivedRefuses(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return slices.Contains(archivedForms, r.Pattern)
	}
	return !slices.Contains(archivedWrites, r.Pattern)
}
