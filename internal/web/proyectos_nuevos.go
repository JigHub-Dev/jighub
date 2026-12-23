package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Crear, importar desde git, primeros pasos, archivar y borrar (docs/PROYECTOS.md). El trabajo está en internal/onboarding; aquí solo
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
	o.OpenOwnSpace = s.accounts.OpenOwnSpace
	o.Copier = s.copier()
	o.RemoveFiles = s.removeProjectFiles
	o.Purged = s.conv.Purged // un proyecto borrado no vuelve al restaurar
	o.SweepFiles = func(ctx context.Context) {
		s.rels.SweepFiles(ctx)
		s.pkgs.SweepFiles(ctx)
	}
	o.ConfirmClosed = s.accounts.ConfirmClosed
	o.Remote = s.cfg.JigdRemoteURL()
	s.onb = o
	s.api.SetTemplates(o)
}

func (s *Server) registerProyectosNuevos(g, p *http.ServeMux) {
	g.HandleFunc("GET /nuevo", s.acct(s.opening(s.newProjectForm)))
	g.HandleFunc("POST /nuevo", s.acct(s.opening(s.newProjectPost)))
	g.HandleFunc("GET /nuevo/nombre", s.acct(s.nameCheck))
	g.HandleFunc("GET /nuevo/visibilidad", s.acct(s.opening(s.visibilityField)))
	g.HandleFunc("GET /nuevo/plantilla", s.acct(s.opening(s.fromTemplateForm)))
	g.HandleFunc("POST /nuevo/plantilla", s.acct(s.opening(s.fromTemplatePost)))
	g.HandleFunc("GET /importar", s.acct(s.opening(s.importForm)))
	g.HandleFunc("POST /importar", s.acct(s.opening(s.importPost)))
	g.HandleFunc("GET /importaciones/{id}", s.acct(s.importPage))
	g.HandleFunc("GET /importaciones/{id}/estado", s.acct(s.importStatus))
	g.HandleFunc("POST /importaciones/{id}/lanzar", s.acct(s.opening(s.importLaunch)))
	g.HandleFunc("POST /importaciones/{id}/reanudar", s.acct(s.opening(s.importResume)))
	g.HandleFunc("POST /importaciones/{id}/cancelar", s.acct(s.importCancel))
	p.HandleFunc("GET /{org}/{proj}/primeros-pasos", s.project(s.firstSteps))
	p.HandleFunc("GET /{org}/{proj}/ajustes/avanzado", s.project(s.advancedSettings))
	p.HandleFunc("POST /{org}/{proj}/ajustes/archivar", s.project(s.archivePost))
	p.HandleFunc("POST /{org}/{proj}/ajustes/borrar", s.project(s.deletePost))
	p.HandleFunc("GET /{org}/{proj}/ajustes/traspasar", s.project(s.transferPage))
	p.HandleFunc("POST /{org}/{proj}/ajustes/traspasar", s.project(s.transferPost))
	p.HandleFunc("POST /{org}/{proj}/ajustes/plantilla", s.project(s.writer(authz.ProjectSettings, s.templateMarkPost)))
}

// ---------- formularios ----------

// OrgChoice es un dueño posible de un proyecto nuevo: el espacio propio o una organización.
type OrgChoice struct {
	Slug, Name string
	Selected   bool
}

// NewProjectVM es el formulario «Nuevo proyecto». Val trae los valores que el formulario ya tenía (si falló).
type NewProjectVM struct {
	Page
	Orgs      []OrgChoice
	Val       map[string]string
	Checked   map[string]bool
	Vis       []VisOpt
	Templates []onboarding.Template
	Lic       []onboarding.License
	Error     string
	CanUpload bool // jig está abierto por red: se ofrece «Voy a subir un repositorio que ya tengo»
	// AskAddress: además el servidor no importa, así que se puede pegar la dirección para el «git clone» (subir_repo.go).
	AskAddress bool
}

// ImportFormVM es el formulario «Importar desde git».
type ImportFormVM struct {
	Page
	Orgs    []OrgChoice
	Val     map[string]string
	Vis     []VisOpt
	History bool
	Error   string
	GitOK   bool
	Soon    bool // importar desde una dirección está apagado
}

func visOptions(selected string) []VisOpt {
	out := []VisOpt{
		{Value: authz.VisPrivate, Label: "Privado", Hint: "Solo quien tenga acceso al proyecto. Es lo más seguro para empezar."},
		{Value: authz.VisInternal, Label: "Interno", Hint: "Toda la organización lo lee."},
		{Value: authz.VisPublic, Label: "Público", Hint: "Cualquiera lo lee, también sin cuenta. En una organización, solo si es pública."},
	}
	for i := range out {
		out[i].Checked = out[i].Value == selected
	}
	return out
}

// newProjectVis añade a «Público» el enlace para hacer pública la organización elegida, si es privada.
func (s *Server) newProjectVis(ctx context.Context, u store.User, orgs []OrgChoice, selected string) []VisOpt {
	out := visOptions(selected)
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
						out[i].Disabled, out[i].Hint, out[i].Link = true, "No la admiten las reglas de "+org.Name+".", ""
					}
				}
			}
		}
	}
	return out
}

func (s *Server) orgChoices(ctx context.Context, u store.User, want string) []OrgChoice {
	var out []OrgChoice
	orgs := s.derivableOrgs(ctx, u)
	// El espacio propio va primero y es el dueño por omisión.
	own := slices.IndexFunc(orgs, func(o store.Organization) bool { return s.isOwnSpace(ctx, u, o.ID) })
	if own > 0 {
		mine := orgs[own]
		orgs = slices.Insert(slices.Delete(orgs, own, own+1), 0, mine)
	}
	pick := slices.IndexFunc(orgs, func(o store.Organization) bool { return o.Slug == want })
	if pick < 0 && own < 0 {
		// Sin espacio propio: la organización de esta instalación, si puede crear en ella.
		pick = slices.IndexFunc(orgs, func(o store.Organization) bool { return o.ID == s.org.ID })
	}
	pick = max(pick, 0)
	for i, o := range orgs {
		name := o.Name
		if i == 0 && own >= 0 {
			name = o.Slug + " (tú)"
		}
		out = append(out, OrgChoice{Slug: o.Slug, Name: name, Selected: i == pick})
	}
	return out
}

// isOwnSpace dice si esa organización es el espacio personal de u.
func (s *Server) isOwnSpace(ctx context.Context, u store.User, org uuid.UUID) bool {
	mine, err := s.q.PersonalSpaceOf(rls.Maintenance(ctx, "saber cuál es el espacio propio"), u.ID)
	return err == nil && mine == org
}

// ensureSpace da a u su espacio personal si le falta (accounts.EnsurePersonalSpace).
func (s *Server) ensureSpace(ctx context.Context, u store.User) {
	if s.cfg.Mode != config.ModeCloud {
		return
	}
	if err := s.accounts.EnsurePersonalSpace(ctx, u, ""); err != nil && !errors.Is(err, accounts.ErrSpaceNameTaken) {
		slog.ErrorContext(ctx, "no se pudo crear el espacio personal", "usuario", u.Handle, "error", err)
	}
}

func (s *Server) onbReady(w http.ResponseWriter, r *http.Request) bool {
	if s.onb == nil {
		s.fail(w, r, http.StatusServiceUnavailable, "Crear proyectos no está disponible", "Esta instalación arrancó sin el servicio de proyectos. Reiníciala con la configuración normal.")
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
	vm := NewProjectVM{Orgs: orgs, Val: map[string]string{"visibilidad": s.proposedFor(r.Context(), orgs), "plantilla": onboarding.TemplateEmpty},
		Checked: map[string]bool{"subir_repo": remote, "readme": true, "gitignore": true, "jigtoml": s.jigFolders()}, Templates: onboarding.Templates, Lic: onboarding.Licenses,
		CanUpload: remote, AskAddress: s.uploadOnly()}
	vm.Vis = s.newProjectVis(r.Context(), u, vm.Orgs, vm.Val["visibilidad"])
	vm.Page = s.pageFor(w, r, u, "Nuevo proyecto", "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Nuevo"})
	s.render(w, r, http.StatusOK, newProjectPage(vm))
}

// sentToCreateOrg manda a crear la organización a quien, en la nube, todavía no tiene ninguna.
func (s *Server) sentToCreateOrg(w http.ResponseWriter, r *http.Request, u store.User) bool {
	if !s.needsOrg(r.Context(), u) {
		return false
	}
	s.avisoSet(w, "info", "Para tener proyectos, crea primero tu organización.")
	http.Redirect(w, r, "/orgs", http.StatusSeeOther)
	return true
}

// userMessage traduce un fallo a lo que se dice en el formulario. Responde 422 también cuando la culpa no es de quien
// lo envió: htmx descarta el cuerpo de un 5xx y el mensaje no se vería.
func (s *Server) userMessage(err error) (msg string, status int) {
	var f *onboarding.Failure
	switch {
	case accounts.KindOf(err) == accounts.KindForbidden:
		return err.Error(), http.StatusForbidden
	case accounts.KindOf(err) == accounts.KindNotFound:
		return err.Error(), http.StatusNotFound
	case accounts.KindOf(err) == accounts.KindRate:
		return err.Error(), http.StatusTooManyRequests
	case accounts.KindOf(err) != 0:
		return err.Error(), http.StatusUnprocessableEntity
	case errors.As(err, &f):
		return f.Msg, http.StatusUnprocessableEntity
	case errors.Is(err, jigd.ErrUnavailable):
		return "El servidor de jig no responde ahora mismo. Inténtalo de nuevo en un momento.", http.StatusUnprocessableEntity
	}
	slog.Error("proyectos: error inesperado", "error", err)
	return "No se pudo completar. Es un fallo nuestro; inténtalo de nuevo y, si sigue, mira el registro del servidor.", http.StatusUnprocessableEntity
}

func (s *Server) newProjectPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, formVal(r, "org"))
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
		vm := NewProjectVM{Orgs: s.orgChoices(ctx, u, val["org"]), Val: val, Checked: checked, Vis: s.newProjectVis(ctx, u, s.orgChoices(ctx, u, val["org"]), val["visibilidad"]), Templates: onboarding.Templates, Lic: onboarding.Licenses, Error: msg, CanUpload: s.cfg.JigdRemoteURL() != "", AskAddress: s.uploadOnly()}
		vm.Page = s.pageFor(w, r, u, "Nuevo proyecto", "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Nuevo"})
		s.render(w, r, status, newProjectPage(vm))
	}
	if badAddress {
		redo(badCloneAddress, http.StatusUnprocessableEntity)
		return
	}
	if val["visibilidad"] == authz.VisPublic && !s.requireConfirmed(w, r, u) {
		return
	}
	if err != nil {
		redo("Elige la organización donde se crea el proyecto.", http.StatusUnprocessableEntity)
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
		msg, status := s.userMessage(err)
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

// nameCheck responde el estado de un nombre mientras se escribe: un fragmento, no una página.
func (s *Server) nameCheck(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	w.Header().Set("Cache-Control", "no-store")
	name := strings.TrimSpace(r.URL.Query().Get("nombre"))
	if name == "" || s.onb == nil {
		s.render(w, r, http.StatusOK, nameStatus("", ""))
		return
	}
	org, err := s.q.GetOrgBySlug(r.Context(), r.URL.Query().Get("org"))
	if err != nil {
		s.render(w, r, http.StatusOK, nameStatus("", ""))
		return
	}
	if _, _, err := s.onb.CheckName(r.Context(), org, name); err != nil {
		msg, _ := s.userMessage(err)
		s.render(w, r, http.StatusOK, nameStatus("peligro", msg))
		return
	}
	s.render(w, r, http.StatusOK, nameStatus("ok", "Ese nombre está libre."))
}

func (s *Server) importForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.onbReady(w, r) {
		return
	}
	if s.uploadOnly() { // sin importar, traer el código es «Nuevo proyecto» (subir_repo.go)
		to := "/nuevo"
		if org := r.URL.Query().Get("org"); org != "" {
			to += "?org=" + url.QueryEscape(org)
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	if s.sentToCreateOrg(w, r, u) {
		return
	}
	vm := ImportFormVM{Orgs: s.orgChoices(r.Context(), u, r.URL.Query().Get("org")), Val: map[string]string{"visibilidad": authz.VisPrivate}, History: true, GitOK: onboarding.GitAvailable(), Soon: s.onb.GitImportOff}
	vm.Vis = visOptions(authz.VisPrivate)
	vm.Page = s.pageFor(w, r, u, "Importar desde git", "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Importar desde git"})
	s.render(w, r, http.StatusOK, importFormPage(vm))
}

func (s *Server) importPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.onbReady(w, r) {
		return
	}
	if s.uploadOnly() { // no se lee nada de lo enviado: ni se guarda ni se repite
		http.Redirect(w, r, "/nuevo", http.StatusSeeOther)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	val := map[string]string{"org": formVal(r, "org"), "url": formVal(r, "url"), "nombre": formVal(r, "nombre"), "descripcion": formVal(r, "descripcion"),
		"visibilidad": formVal(r, "visibilidad"), "rama": formVal(r, "rama")}
	history := r.PostFormValue("historia") != ""
	rawURL := val["url"]                                              // se valida tal cual llegó; la copia que vuelve al formulario va sin credenciales
	if u, err := url.Parse(val["url"]); err == nil && u.User != nil { // una contraseña pegada en la dirección tampoco vuelve a la página
		if u.Scheme == "ssh" { // el usuario de ssh es parte de la dirección; solo sobra la contraseña
			u.User = url.User(u.User.Username())
		} else {
			u.User = nil
		}
		val["url"] = u.String()
	}
	redo := func(msg string, status int) { // el token nunca vuelve a la página
		vm := ImportFormVM{Orgs: s.orgChoices(ctx, u, val["org"]), Val: val, Vis: visOptions(val["visibilidad"]), History: history, Error: msg, GitOK: onboarding.GitAvailable(), Soon: s.onb.GitImportOff}
		vm.Page = s.pageFor(w, r, u, "Importar desde git", "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Importar desde git"})
		s.render(w, r, status, importFormPage(vm))
	}
	org, err := s.q.GetOrgBySlug(ctx, val["org"])
	if err != nil {
		redo("Elige la organización donde se crea el proyecto.", http.StatusUnprocessableEntity)
		return
	}
	if val["visibilidad"] == authz.VisPublic {
		// Una dirección con credenciales no se copia a la pantalla de confirmación: se rechaza antes, como haría el importador.
		if pu, err := url.Parse(rawURL); err == nil && !onboarding.IsSSH(rawURL) && (pu.User != nil || pu.RawQuery != "") {
			redo("La dirección del repositorio no lleva usuario, contraseña ni «?»: el token va en su campo.", http.StatusUnprocessableEntity)
			return
		}
		if !s.confirmedPublic(w, r, u) {
			return
		}
	}
	noStore(w)
	imp, err := s.onb.StartImport(ctx, c, onboarding.ImportRequest{Org: org, URL: rawURL, Name: val["nombre"], Description: val["descripcion"], Visibility: val["visibilidad"],
		Branch: val["rama"], History: history, Token: r.PostFormValue("token")})
	if err != nil {
		msg, status := s.userMessage(err)
		redo(msg, limitStatus(w, r, err, status))
		return
	}
	http.Redirect(w, r, "/importaciones/"+imp.ID.String(), http.StatusSeeOther)
}

// ---------- progreso de una importación ----------

// ImportStep es un paso de la importación con su estado.
type ImportStep struct {
	Title  string
	State  string // hecho, curso, pendiente, fallo
	Detail string
}

// ImportLine es una línea de la bitácora.
type ImportLine struct {
	At   time.Time
	Text string
}

// ImportAuthorRow es un autor de la historia importada.
type ImportAuthorRow struct {
	Name, Email string
	Commits     int
	Handle      string // la cuenta que lo reclama por un correo verificado; vacío si ninguna
	ProfileHref string
}

// ImportVM es la página (y el panel que se actualiza solo) de una importación.
type ImportVM struct {
	Page
	Imp         store.ProjectImport
	OrgSlug     string
	Source      string
	Live        bool
	Steps       []ImportStep
	Log         []ImportLine
	Authors     []ImportAuthorRow
	Matched     int
	ProjectHref string
	StepsHref   string
	CanCancel   bool
	CanResume   bool
	NeedToken   bool
	// Por ssh: la clave pública que hay que pegar en el servidor de git, mientras la importación la pueda usar.
	PublicKey   string
	KeyPlace    string
	KeyHref     string
	AwaitingKey bool
	Closed      bool   // JIGHUB_GIT_IMPORT=off: ni se reanuda ni se lanza
	Href        string // /importaciones/<id>
	PollHref    string
	Panel       bool // solo el panel (el fragmento del sondeo)
}

func (s *Server) loadImport(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.ProjectImport, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err == nil {
		var imp store.ProjectImport
		if imp, err = s.q.GetImport(r.Context(), id); err == nil && s.onb != nil && s.onb.CanSeeImport(r.Context(), c.Actor, imp) {
			return imp, true
		}
	}
	s.notFound(w, r)
	return store.ProjectImport{}, false
}

// ImportRow es una importación pendiente o fallida en la lista de proyectos.
type ImportRow struct {
	ID      uuid.UUID
	Name    string
	State   string
	Detail  string
	Updated time.Time
}

// pendingImports son las importaciones de esta persona que siguen en marcha o fallaron hace poco: el camino de vuelta a su página.
func (s *Server) pendingImports(ctx context.Context, u store.User) []ImportRow {
	rows, err := s.q.ListImportsRequestedBy(ctx, store.ListImportsRequestedByParams{RequestedBy: &u.ID, Limit: 20})
	if err != nil {
		return nil
	}
	var out []ImportRow
	for _, r := range rows {
		recent := time.Since(r.UpdatedAt.Time) < 7*24*time.Hour
		if onboarding.Live(r.State) || r.State == onboarding.StAwaitingKey || (r.State == onboarding.StFailed && recent) {
			out = append(out, ImportRow{ID: r.ID, Name: r.Name, State: r.State, Detail: motivo.Limpio(r.Detail), Updated: r.UpdatedAt.Time})
		}
	}
	return out
}

func importSteps(imp store.ProjectImport) []ImportStep {
	steps := []ImportStep{{Title: "Traer el repositorio"}, {Title: "Escribir el proyecto en jig"}, {Title: "Registrarlo en jighub"}}
	at := map[string]int{onboarding.StAwaitingKey: -1, onboarding.StQueued: -1, onboarding.StCloning: 0, onboarding.StImporting: 1, onboarding.StRegistering: 2}
	cur, live := at[imp.State]
	if imp.State == onboarding.StDone {
		cur = 3
	}
	if imp.State == onboarding.StFailed || imp.State == onboarding.StCanceled {
		switch {
		case imp.JigdDoneAt.Valid:
			cur = 2
		case imp.CommitsTotal != nil:
			cur = 1
		default:
			cur = 0
		}
	}
	for i := range steps {
		switch {
		case i < cur:
			steps[i].State = "hecho"
		case i == cur && (live || imp.State == onboarding.StQueued):
			steps[i].State = "curso"
		case i == cur && imp.State == onboarding.StFailed:
			steps[i].State, steps[i].Detail = "fallo", "Se detuvo aquí"
		case i == cur && imp.State == onboarding.StCanceled:
			steps[i].State, steps[i].Detail = "fallo", "Cancelada"
		default:
			steps[i].State = "pendiente"
		}
	}
	switch imp.State {
	case onboarding.StQueued:
		steps[0].State, steps[0].Detail = "pendiente", "En cola"
	case onboarding.StAwaitingKey:
		steps[0].State, steps[0].Detail = "pendiente", "Falta añadir la clave pública"
	}
	if imp.CommitsTotal != nil {
		if steps[0].State == "hecho" {
			steps[0].Detail = "Rama «" + imp.DefaultBranch + "»: " + itoaC(int(*imp.CommitsTotal)) + " confirmaciones"
		}
	}
	if imp.State == onboarding.StDone {
		steps[2].Detail = "Proyecto listo"
	}
	return steps
}

func (s *Server) importVM(ctx context.Context, w http.ResponseWriter, r *http.Request, u store.User, imp store.ProjectImport, panel bool) ImportVM {
	org, _ := s.q.GetOrg(ctx, imp.OrgID)
	imp.Detail, imp.Error = motivo.Limpio(imp.Detail), motivo.Limpio(imp.Error) // lo guardado antes tampoco sale crudo
	vm := ImportVM{Imp: imp, OrgSlug: org.Slug, Source: imp.SourceUrl, Live: onboarding.Live(imp.State), Steps: importSteps(imp), Panel: panel,
		Href: "/importaciones/" + imp.ID.String(), PollHref: "/importaciones/" + imp.ID.String() + "/estado"}
	if parsed, err := url.Parse(imp.SourceUrl); err == nil {
		vm.Source = parsed.Host + parsed.Path
	}
	var lines []struct {
		T time.Time `json:"t"`
		X string    `json:"x"`
	}
	_ = json.Unmarshal(imp.Log, &lines)
	for i := len(lines) - 1; i >= 0; i-- {
		vm.Log = append(vm.Log, ImportLine{At: lines[i].T, Text: motivo.Limpio(lines[i].X)})
	}
	vm.CanCancel = imp.State == onboarding.StQueued || imp.State == onboarding.StCloning
	vm.AwaitingKey = imp.State == onboarding.StAwaitingKey
	vm.Closed = s.onb.GitImportOff
	bySSH := imp.SshPublicKey != ""
	vm.CanResume = imp.State == onboarding.StFailed && (!bySSH || imp.SshKeySealed != nil)
	vm.NeedToken = vm.CanResume && !bySSH && imp.ErrorCode == onboarding.CodeAuth
	if vm.AwaitingKey || (bySSH && vm.CanResume) {
		vm.PublicKey = imp.SshPublicKey
		vm.KeyPlace, vm.KeyHref = onboarding.DeployKeyPlace(imp.SourceUrl)
	}
	if imp.State == onboarding.StDone && imp.ProjectID != nil {
		if p, err := s.q.GetProjectByID(ctx, *imp.ProjectID); err == nil {
			vm.ProjectHref = "/" + org.Slug + "/" + p.Slug
			vm.StepsHref = vm.ProjectHref + "/primeros-pasos"
		}
	}
	if as, err := s.onb.ImportAuthors(ctx, imp.ID); err == nil {
		vm.Matched = as.Matched
		for _, a := range as.Rows {
			row := ImportAuthorRow{Name: a.Name, Email: a.Email, Commits: int(a.Commits)}
			if a.UserHandle != nil {
				row.Handle, row.ProfileHref = *a.UserHandle, "/u/"+*a.UserHandle
			}
			vm.Authors = append(vm.Authors, row)
		}
	}
	if !panel {
		vm.Page = s.pageFor(w, r, u, "Importación de "+imp.Name, "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Importación de " + imp.Name})
	}
	return vm
}

func (s *Server) importPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	imp, ok := s.loadImport(w, r, c)
	if !ok {
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, importPageView(s.importVM(r.Context(), w, r, u, imp, false)))
}

// importStatus es el panel que la página pide cada segundo mientras la importación sigue viva.
func (s *Server) importStatus(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	imp, ok := s.loadImport(w, r, c)
	if !ok {
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, importPanel(s.importVM(r.Context(), w, r, u, imp, true)))
}

func (s *Server) importResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	imp, ok := s.loadImport(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	noStore(w)
	_, err := s.onb.Resume(r.Context(), c, imp.ID, r.PostFormValue("token"))
	s.finish(w, r, "/importaciones/"+imp.ID.String(), err, "La importación sigue donde se quedó.")
}

// importLaunch arranca una importación por ssh cuando la clave ya está pegada en el servidor de git.
func (s *Server) importLaunch(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	imp, ok := s.loadImport(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.onb.LaunchImport(r.Context(), c, imp.ID)
	s.finish(w, r, "/importaciones/"+imp.ID.String(), err, "Importando.")
}

func (s *Server) importCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	imp, ok := s.loadImport(w, r, c)
	if !ok {
		return
	}
	err := s.onb.Cancel(r.Context(), c, imp.ID)
	msg := "Importación cancelada."
	if imp.State == onboarding.StAwaitingKey || imp.State == onboarding.StFailed {
		msg = "Importación descartada y su llave borrada."
	}
	s.finish(w, r, "/importaciones/"+imp.ID.String(), err, msg)
}

// ---------- primeros pasos ----------

// FirstStepsVM es la página «Primeros pasos» de un proyecto.
type FirstStepsVM struct {
	Page
	Ref     ProjectRef
	Fresh   bool
	Guide   onboarding.Guide
	Import  *store.ProjectImport
	Authors []ImportAuthorRow
	Matched int
	Empty   bool
	Talk    []HomeTalk // como en el inicio, solo si el proyecto no tiene archivos (inicio_discusiones.go)
	WebOnly bool       // nube: no hay carpetas de jig para quien lee, así que van los pasos desde la web
	Prueba  jigd.Pruebas
	// Lo que quien mira puede hacer: los pasos solo ofrecen eso.
	CanLand, CanAccess bool
	Repo               repoUpload // «Traer un repositorio que tienes en tu computadora» (subir_repo.go)
}

func (s *Server) firstSteps(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	lang, hasToml := onboarding.LangOther, true
	vm := FirstStepsVM{Ref: ref}
	if u != nil {
		vm.CanLand, vm.CanAccess = s.can(ctx, u, authz.ProjectLand, ref), s.can(ctx, u, authz.ProjectAccess, ref)
	}
	vm.Fresh = vm.CanAccess && r.URL.Query().Get("nuevo") == "1" // solo a quien es dueño se le dice que lo es
	if imp, err := s.q.LatestImportOfProject(ctx, &ref.Project.ID); err == nil && u != nil && s.onb != nil && s.onb.CanSeeImport(ctx, authz.ActorOf(*u), imp) {
		vm.Import = &imp
		lang = onboarding.ParseLang(imp.DetectedLang)
		if as, err := s.onb.ImportAuthors(ctx, imp.ID); err == nil {
			vm.Matched = as.Matched
			for _, a := range as.Rows {
				row := ImportAuthorRow{Name: a.Name, Email: a.Email, Commits: int(a.Commits)}
				if a.UserHandle != nil {
					row.Handle, row.ProfileHref = *a.UserHandle, "/u/"+*a.UserHandle
				}
				vm.Authors = append(vm.Authors, row)
			}
		}
	}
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
		var entries []Entry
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
	if err == nil {
		vm.Repo = s.repoUploadOf(ctx, ref, u, st.Tip)
	}
	if st, ok := cloneStep(r); ok && len(vm.Repo.Steps) > 0 {
		vm.Repo.Steps = append([]onboarding.Step{st}, vm.Repo.Steps...)
	}
	if r.URL.Query().Get("subir") != "1" {
		vm.Repo.Blocked = "" // solo se le explica a quien venía a subir
	}
	vm.Page = s.lite(w, r, ref, u, "", "Primeros pasos", Crumb{Label: "Primeros pasos"})
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Page.Flash, vm.Page.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, firstStepsPage(vm))
}

// ---------- archivar y borrar ----------

// AdvancedVM es la pestaña «Avanzado» de los ajustes: archivar y borrar.
type AdvancedVM struct {
	ProjectSettingsVM
	Archived  bool
	CanDanger bool   // archivar y reabrir: dueño del proyecto
	CanDelete bool   // borrar: dueño de la organización
	JigID     string // id de jig del proyecto que se enseña: viaja con la confirmación del borrado
	Lands     int
	// IsTemplate: está marcado como plantilla (se puede crear proyectos a partir de él).
	IsTemplate bool
}

func (s *Server) advancedSettings(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "avanzado", "Avanzado")
	if !ok {
		return
	}
	vm := AdvancedVM{ProjectSettingsVM: base, Archived: ref.Project.ArchivedAt.Valid,
		CanDanger: s.authz.Can(r.Context(), authz.ActorOf(*u), authz.ProjectVisibility, authz.ProjectRes(ref.Project)),
		CanDelete: s.authz.Can(r.Context(), authz.ActorOf(*u), authz.ProjectDelete, authz.ProjectRes(ref.Project))}
	if n, err := s.q.CountProjectStuff(r.Context(), ref.Project.ID); err == nil {
		vm.Lands = int(n.Lands)
	}
	var err error
	if vm.IsTemplate, err = s.q.IsProjectTemplate(r.Context(), ref.Project.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos cargar los ajustes", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	if vm.CanDelete {
		vm.JigID = s.seenJigID(r.Context(), ref.Project)
	}
	s.render(w, r, http.StatusOK, advancedPage(vm))
}

func (s *Server) archivePost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	archive := formVal(r, "accion") != "reabrir"
	_, err := s.onb.Archive(r.Context(), c, ref.Project, archive)
	msg := "Proyecto archivado: ahora es de solo lectura."
	if !archive {
		msg = "Proyecto reabierto."
	}
	s.finish(w, r, ref.Base()+"/ajustes/avanzado", err, msg)
}

func (s *Server) deletePost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	res, err := s.onb.Delete(r.Context(), c, ref.Project, formVal(r, "confirmar"), formVal(r, "jig_id"))
	s.cache.drop("") // lo guardado por nombre de jig (diffs, árboles…) no puede salir en un proyecto nuevo con el mismo nombre
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/avanzado", err, "")
		return
	}
	s.avisoSet(w, "ok", deletedNotice(ref.Project.Name, res, s.recoverHow()...))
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
	if s.jigFolders() {
		return nil
	}
	who := "escribe a soporte."
	if c := s.cfg.AbuseContact; c != "" {
		who = "escribe a soporte: " + c + "."
	}
	return []string{"Para recuperarlo, " + who}
}

// deletedNotice dice qué quedó tras borrar: con respaldo, o que no se puede recuperar.
func deletedNotice(name string, res jigd.Deleted, after ...string) string {
	msg := "Proyecto «" + name + "» borrado."
	how := "Recuperarlo es cosa de quien administra ese servidor."
	if len(after) > 0 {
		how = after[0]
	}
	switch {
	case res.Backup.Confirmed() && res.Backup.ExpiresMs == 0:
		msg += " jig guarda un respaldo sin fecha de caducidad, y puede quitarlo si el servidor necesita espacio. " + how
	case res.Backup.Confirmed():
		msg += " jig guarda un respaldo hasta el " + fechaLarga(time.UnixMilli(res.Backup.ExpiresMs)) + ", y puede quitarlo antes si el servidor necesita espacio. " + how
	case res.BackupSkipped == "over_cap":
		msg += " No quedó respaldo porque no cabía en el servidor de jig: no se puede recuperar."
	case res.BackupSkipped != "":
		msg += " jig lo borró sin respaldo: no se puede recuperar."
	default:
		msg += " No pudimos confirmar la copia: pregunta a quien administra el servidor de jig antes de darla por guardada."
	}
	if len(res.Warnings) > 0 {
		msg += " Quedaron restos en jig: " + strings.Join(res.Warnings, "; ")
	}
	return msg
}

// archivedWrites es la lista cerrada de lo que se puede escribir en un proyecto archivado: reabrirlo, borrarlo y lo que no lo cambia.
// Son patrones tal como se registran: una ruta nueva queda bloqueada mientras nadie la añada aquí.
var archivedWrites = []string{
	"POST /{org}/{proj}/ajustes/archivar",
	"POST /{org}/{proj}/ajustes/borrar",
	// Apagar el sitio web deja de publicar: no cambia el proyecto.
	"POST /{org}/{proj}/ajustes/sitio/apagar",
	"POST /{org}/{proj}/issues/exportar",
	// Exportar el proyecto lee: archivado también se puede llevar.
	"POST /{org}/{proj}/ajustes/exportar",
	// Destacar, seguir e irse son de quien llama.
	"POST /{org}/{proj}/estrella",
	"POST /{org}/{proj}/observar",
	"POST /{org}/{proj}/dejar",
	// Cortar una ejecución que quedó viva, o borrar lo que dejó escrito, tampoco reabre nada.
	"POST /{org}/{proj}/tareas/ejecuciones/{id}/cancelar",
	"POST /{org}/{proj}/tareas/ejecuciones/{id}/borrar",
}

// archivedRefuses dice si un proyecto archivado rechaza esta petición: todo lo que escribe, salvo archivedWrites. Decide la ruta que
// casó, nunca la dirección: llega decodificada y un %2F dentro de un parámetro la hace acabar en lo que se quiera.
func archivedRefuses(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return !slices.Contains(archivedWrites, r.Pattern)
}
