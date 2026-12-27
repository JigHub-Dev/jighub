package web

// El alta de un agente desde el proyecto del que se llega: cuenta y acceso en un envío, el formulario de su token puesto para ese
// proyecto y, en su página, las órdenes para conectarlo y si ya se conectó. No hay permisos nuevos por debajo: el acceso es el de
// Ajustes → Acceso del proyecto y el token lo sigue creando la persona en su propio envío, confirmando quién es.

import (
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// tokenDeAlta es el nombre que viene puesto, el mismo que al crear varios agentes a la vez.
const tokenDeAlta = "principal"

// agenteNuevo es el agente que todavía no existe, para preguntar a authz antes de crearlo. org nil: responde quien lo crea.
func agenteNuevo(u store.User, org *store.Organization) store.User {
	a := store.User{Kind: "agent", ResponsibleUserID: &u.ID}
	if org != nil {
		a.ResponsibleUserID, a.ResponsibleOrgID = nil, &org.ID
	}
	return a
}

// proyectosDeAlta llena el desplegable del formulario de alta. Solo viene elegido el proyecto de ?proyecto=, y solo si quien
// mira puede dar acceso en él.
func (s *Server) proyectosDeAlta(r *http.Request, u store.User, c accounts.Caller, vm *vbase.AgentsVM) {
	opts, _, err := s.readProjectOpts(r, u)
	if err != nil { // sin desplegable el alta sigue sirviendo
		s.logErr(r, err)
		return
	}
	if vm.Org != nil {
		opts = slices.DeleteFunc(opts, func(p vbase.ProjectOpt) bool { return !strings.HasPrefix(p.Label, vm.Org.Slug+"/") })
	}
	vm.Projects = opts
	from := r.URL.Query().Get("proyecto")
	i := slices.IndexFunc(opts, func(p vbase.ProjectOpt) bool { return strings.EqualFold(p.Label, from) })
	if i < 0 {
		return
	}
	p, err := s.q.GetProjectByID(r.Context(), opts[i].ID)
	if err != nil {
		s.logErr(r, err)
		return
	}
	if !p.ArchivedAt.Valid && s.authz.CanGrant(r.Context(), c.Actor, p, agenteNuevo(u, vm.Org), authz.RoleReader) {
		vm.Projects[i].Checked = true
	} else {
		vm.NoGrant = opts[i].Label
	}
}

// accesoDeAlta es el proyecto que pide el formulario de alta.
type accesoDeAlta struct {
	project *store.Project // nil: no se pidió ninguno
	label   string
	role    authz.Role
}

// pedidoDeAlta lee el proyecto y el rol del formulario antes de crear nada: lo que no se va a poder dar no deja un agente a
// medias. why dice por qué no; ok falso es que ya respondió.
func (s *Server) pedidoDeAlta(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org *store.Organization) (x accesoDeAlta, why string, ok bool) {
	ctx := r.Context()
	id := formVal(r, "proyecto_acceso")
	if id == "" {
		return x, "", true
	}
	x.role = authz.Role(formVal(r, "rol_proyecto"))
	if !x.role.Valid() || x.role == authz.RoleOwner {
		return x, textos.RevisionAgentesLoteEligeRol.T(ctx), true
	}
	projects, why, ok := s.batchProjects(w, r, u, c, []string{id})
	if !ok || why != "" {
		return x, why, ok
	}
	p := projects[0]
	o, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return x, textos.RevisionAgentesLoteOrgDeProyecto.T(ctx), true
	}
	x.project, x.label = &p, ui.FullName(o.Slug, p.Slug)
	switch {
	case p.ArchivedAt.Valid:
		why = textos.CuentasAltaArchivado.T(ctx, x.label)
	case !s.authz.CanGrant(ctx, c.Actor, p, agenteNuevo(u, org), x.role):
		why = textos.CuentasAltaNoPuedes.T(ctx, x.label)
	}
	return x, why, true
}

// terminarAlta da el acceso pedido al agente recién creado y lleva a su página, con el proyecto a la vista.
func (s *Server) terminarAlta(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, a store.User, page string, x accesoDeAlta, created string) {
	if x.project == nil {
		s.finish(w, r, page, nil, created)
		return
	}
	ctx := r.Context()
	note, err := s.giveProject(ctx, c, u, *x.project, a, x.role)
	if err != nil {
		s.avisoSet(w, "aviso", textos.CuentasAltaSinAcceso.T(ctx, x.label, batchProblem(ctx, err)))
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	msg := textos.CuentasAltaCreado.T(ctx, x.label)
	if note != "" { // el acceso espera a que se acepte
		msg = note
	}
	s.finish(w, r, page+"?proyecto="+url.QueryEscape(x.label)+"#conectar", nil, msg)
}

// proyectoDeConexion es el proyecto del que hablan las órdenes: el de ?proyecto=, el único marcado al crear el token o el único
// al que llega el agente.
func proyectoDeConexion(r *http.Request, vm *vbase.AgentVM) string {
	if from := r.URL.Query().Get("proyecto"); from != "" {
		return from
	}
	if ids := r.PostForm["proyecto"]; r.PostFormValue("alcance") == "algunos" && len(ids) == 1 {
		if id, err := uuid.Parse(ids[0]); err == nil {
			for _, p := range vm.Tokens.Projects {
				if p.ID == id {
					return p.Label
				}
			}
		}
	}
	if len(vm.Access) == 1 {
		return vm.Access[0].Project
	}
	return ""
}

// conexionDeAgente arma «Conectarlo» en la página de un agente que u gestiona.
func (s *Server) conexionDeAgente(r *http.Request, u store.User, c accounts.Caller, a store.User, vm *vbase.AgentVM) {
	ctx := r.Context()
	x := &vm.Connect
	if found, err := aparatos.New(s.pool, s.authz).Summaries(ctx, c.Actor, []uuid.UUID{a.ID}); err != nil {
		slog.WarnContext(ctx, "agentes: no se pudo leer la última señal", "error", err)
		x.Unread = true
	} else {
		x.LastUsed = found[a.ID].LastUsed
	}
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	// En una sola línea: pegadas en varias, `read` se quedaría con la siguiente como token.
	x.Token = "read -rs JIGHUB_TOKEN && export JIGHUB_TOKEN && claude mcp add --transport http jighub " + base + `/mcp --header "Authorization: Bearer $JIGHUB_TOKEN"`
	label := proyectoDeConexion(r, vm)
	if label == "" {
		return
	}
	orgSlug, slug, _ := strings.Cut(label, "/")
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		return
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if err != nil || !s.canView(ctx, p, &u) {
		return // lo que no se ve no se nombra
	}
	x.Project = ui.FullName(org.Slug, p.Slug)
	i := slices.IndexFunc(vm.Access, func(row vbase.AgentRoleRow) bool { return strings.EqualFold(row.Project, x.Project) })
	if i < 0 {
		if s.authz.CanGrant(ctx, c.Actor, p, a, authz.RoleReader) {
			x.AccessHref = vbase.ProjectRef{Org: org, Project: p}.Base() + "/ajustes/acceso"
		}
		return
	}
	role := vm.Access[i].Role
	s.tokenDeProyecto(r, vm, p.ID, role)
	if !role.AtLeast(authz.RoleContributor) || p.JigdProject == "" || p.JigdUnlinkedName != nil || p.JigdDoubtMs != nil || vbase.CodeClosed(ctx) || s.jd.ReceiveOnly(ctx, p.JigdProject) {
		return
	}
	if remote := s.cfg.JigdRemoteURL(); remote != "" {
		steps := onboarding.RemoteStepsIn(ctx, base, remote, "/"+x.Project, p.JigdProject) // instalar, PATH, entrar, clonar y pedir carpeta
		x.Jig = strings.Join([]string{steps[0].Command, steps[1].Command + " JIG_AGENT=" + a.Handle, steps[2].Command, steps[3].Command, steps[4].Command}, "\n")
		x.Approve = base + "/dispositivo"
	} else if s.jigFolders() {
		x.Jig = "export JIG_AGENT=" + a.Handle + "\njig --project " + p.JigdProject + ` start "` + textos.EntregaDTaskPlaceholder.T(ctx) + `"`
	}
}

// tokenDeProyecto deja puesto el formulario del primer token de quien llega del alta: solo ese proyecto, leer y, si su rol da
// para más que leer, proponer (lo mismo que al crear varios agentes). Los permisos no salen de la dirección.
func (s *Server) tokenDeProyecto(r *http.Request, vm *vbase.AgentVM, project uuid.UUID, role authz.Role) {
	if r.Method != http.MethodGet || r.URL.Query().Get("proyecto") == "" || len(vm.Tokens.Rows) > 0 {
		return
	}
	i := slices.IndexFunc(vm.Tokens.Projects, func(p vbase.ProjectOpt) bool { return p.ID == project })
	if i < 0 {
		return
	}
	vm.Tokens.Projects[i].Checked, vm.Tokens.Some, vm.Tokens.Form.Name = true, true, tokenDeAlta
	want := map[string]bool{string(authz.ProjectRead): true, string(authz.ProjectPropose): role.AtLeast(authz.RoleContributor)}
	vm.Tokens.Perms = permOpts(r.Context(), want, false)
}
