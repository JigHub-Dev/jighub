package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web/ui"
)

// Máquinas conectadas (docs/CUENTAS-Y-PERMISOS.md): /dispositivo aprueba el código de `jig login`, `jig runner login` y el del
// programa de terminal, y
// Ajustes → Máquinas lista las sesiones y los runners. Las reglas están en internal/oauthsrv e internal/runners.

const (
	devicePath   = "/dispositivo"
	machinesPath = "/ajustes/maquinas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /oauth/device_authorization", s.oauth.HandleDeviceAuthorization)
		g.HandleFunc("GET "+devicePath, s.acct(s.deviceForm))
		g.HandleFunc("POST "+devicePath, s.acct(s.deviceLookup))
		g.HandleFunc("POST "+devicePath+"/aprobar", s.acct(s.deviceMarked(s.fresh(s.deviceApprove))))
		g.HandleFunc("POST "+devicePath+"/rechazar", s.acct(s.deviceDeny))

		g.HandleFunc("GET "+machinesPath, s.acct(s.machinesView))
		g.HandleFunc("POST "+machinesPath+"/sesiones/{id}/revocar", s.acct(s.machineRevoke))
		g.HandleFunc("GET "+machinesPath+"/runners/{id}", s.acct(s.runnerView))
		g.HandleFunc("POST "+machinesPath+"/runners/{id}/proyectos", s.acct(s.runnerAssign))
		g.HandleFunc("POST "+machinesPath+"/runners/{id}/proyectos/{project}/quitar", s.acct(s.runnerUnassign))
		g.HandleFunc("POST "+machinesPath+"/runners/{id}/revocar", s.acct(s.runnerRevoke))
	})
	for k, v := range map[string]string{
		audit.DeviceApproved:       "Conectó una máquina",
		audit.DeviceDenied:         "Rechazó conectar una máquina",
		audit.DeviceRevoked:        "Cerró la sesión de una máquina",
		audit.DeviceReuse:          "Se cerró una máquina por usar un token ya usado",
		audit.DeviceRejected:       "Se rechazó una petición de una máquina",
		audit.RunnerRegistered:     "Registró un runner",
		audit.RunnerProjectAdded:   "Asignó un proyecto a un runner",
		audit.RunnerProjectRemoved: "Quitó un proyecto a un runner",
		audit.RunnerRevoked:        "Revocó un runner",
	} {
		auditLabels[k] = v
	}
}

// ---------- /dispositivo ----------

// DeviceCodeVM es la pantalla donde se escribe el código.
type DeviceCodeVM struct {
	Page
	Code, Error string
}

// ProjectOption es un proyecto marcable.
type ProjectOption struct {
	ID      uuid.UUID
	Label   string // organización/proyecto
	Checked bool
}

// DeviceApproveVM es la pantalla que aprueba o rechaza una petición.
type DeviceApproveVM struct {
	Page
	Code        string
	Req         oauthsrv.DeviceRequest
	MyIP        string
	Handle      string
	Agents      []store.User
	Agent       string // id del agente elegido; vacío: en nombre propio
	Land        bool
	All         bool
	Projects    []ProjectOption
	Name        string
	Error       string
	Fingerprint string
	Marked      []string                    // permisos marcados para el programa de terminal
	MarkedAll   bool                        // se pidió «Todo lo que puede hacer un agente»
	First       bool                        // el programa de terminal y una cuenta sin rol en ningún proyecto
	SSOOrgs     []store.ListSSOGatedOrgsRow // dónde habrá que autorizar la sesión con SSO; un runner, en ninguna
}

// DeviceDoneVM es la pantalla de después de decidir.
type DeviceDoneVM struct {
	Page
	Denied, Runner bool
	Terminal       bool // el programa de terminal
	Name, As       string
	Left           int                         // proyectos que no caben en la sesión
	Empty          bool                        // se aprobó «Todos» y todavía no hay ningún proyecto
	ReadOnly       bool                        // se aprobó sin «Entrar cambios al tronco»
	SSOOrgs        []store.ListSSOGatedOrgsRow // organizaciones donde falta autorizarla con SSO
}

func (s *Server) devicePage(w http.ResponseWriter, r *http.Request, u store.User, title string) Page {
	noStore(w)
	return s.pageFor(w, r, u, title, "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Máquinas", Href: machinesPath}, Crumb{Label: "Conectar"})
}

// deviceForm solo enseña la caja del código: nada de lo que venga en la dirección se rellena ni se busca.
func (s *Server) deviceForm(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.render(w, r, http.StatusOK, deviceCodePage(DeviceCodeVM{Page: s.devicePage(w, r, u, "Conectar una máquina")}))
}

// deviceFail vuelve a la caja del código con el motivo.
func (s *Server) deviceFail(w http.ResponseWriter, r *http.Request, u store.User, code string, err error) {
	if accounts.KindOf(err) == 0 {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos atender la petición", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, oauthsrv.ErrTooManyGuesses):
		status = http.StatusTooManyRequests
	case errors.Is(err, oauthsrv.ErrNoSuchCode):
		status = http.StatusNotFound
	}
	s.render(w, r, limitStatus(w, r, err, status), deviceCodePage(DeviceCodeVM{Page: s.devicePage(w, r, u, "Conectar una máquina"), Code: code, Error: err.Error()}))
}

func (s *Server) deviceLookup(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	code := formVal(r, "user_code")
	req, err := s.oauth.FindDevice(r.Context(), c, code)
	if err != nil {
		s.deviceFail(w, r, u, code, err)
		return
	}
	s.deviceAsk(w, r, u, c, req, code, "", http.StatusOK)
}

// deviceAsk pinta lo que pide la máquina y las opciones; con msg, lo que hubo que corregir y lo ya marcado.
func (s *Server) deviceAsk(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, req oauthsrv.DeviceRequest, code, msg string, status int) {
	ctx := r.Context()
	code, _ = oauthsrv.NormalizeUserCode(code)
	title := "Conectar una máquina"
	if req.Runner {
		title = "Registrar un runner"
	} else if req.Terminal {
		title = "Conectar el programa de terminal"
	}
	vm := DeviceApproveVM{Page: s.devicePage(w, r, u, title), Code: oauthsrv.FormatUserCode(code), Req: req, MyIP: c.IP, Handle: u.Handle, Error: msg,
		Agent: formVal(r, "como"), All: formVal(r, "alcance") == "todo", Name: formVal(r, "nombre")}
	// La primera vez sale marcado para jig: sin él no se puede entrar nada. Al volver por un error manda lo que se marcó.
	vm.Land = !req.Runner && (msg == "" || slices.Contains(r.PostForm["permiso"], string(authz.ProjectLand)))
	var projects []store.Project
	var err error
	if req.Runner {
		projects, err = s.runners.Administered(ctx, c.Actor)
		if msg == "" {
			vm.Name = req.Machine
		}
	} else if req.Terminal {
		projects, err = s.authz.VisibleProjects(ctx, c.Actor)
		vm.Marked = r.PostForm["permiso"]
		vm.First = !s.hasOwnProject(ctx, c.Actor, projects)
		switch vm.MarkedAll = formVal(r, "marcar") == "todo"; {
		case vm.MarkedAll: // vuelve a la pantalla con todo marcado; aprobar sigue siendo otro paso
			vm.Marked = nil
			for _, p := range oauthsrv.TerminalPermissions {
				vm.Marked = append(vm.Marked, string(p))
			}
		case msg == "" && vm.First: // el primer paso (crear el proyecto y subirlo) pide «Todos»: no viene nada marcado
			vm.Marked = nil
		case msg == "":
			vm.Marked = []string{string(authz.ProjectComment), string(authz.ProjectPropose)}
		}
	} else {
		if vm.Agents, err = s.oauth.MyAgents(ctx, c.Actor); err == nil {
			projects, err = s.authz.VisibleProjects(ctx, c.Actor)
		}
		if msg == "" { // lo que la máquina propone, si es un agente tuyo; la persona decide
			for _, a := range vm.Agents {
				if strings.EqualFold(a.Handle, req.AgentHint) {
					vm.Agent = a.ID.String()
				}
			}
		}
	}
	if err == nil {
		vm.Projects, err = s.projectOptions(r, projects, r.PostForm["proyecto"])
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus proyectos", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	// Con uno solo no hay nada que elegir: la primera vez sale marcado, si tienes rol en él. Con varios no se marca ninguno. A un
	// runner no se le marca ninguno nunca: ejecuta código, y ese único proyecto puede ser uno al que otra persona acaba de sumarte.
	// «Todos» no viene marcado en ningún caso: alcanza también los de organizaciones que te den después.
	if msg == "" && !req.Runner && len(vm.Projects) == 1 && s.hasOwnProject(ctx, c.Actor, projects) {
		vm.Projects[0].Checked = true
	}
	if !req.Runner {
		vm.SSOOrgs = s.ssoPending(ctx, u.ID)
	}
	if req.Terminal {
		s.render(w, r, status, deviceTerminalPage(vm))
		return
	}
	s.render(w, r, status, deviceApprovePage(vm))
}

// projectOptions son los proyectos con su organización, en orden.
func (s *Server) projectOptions(r *http.Request, projects []store.Project, checked []string) ([]ProjectOption, error) {
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	rows, err := s.q.GetProjectNamesByID(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectOption, len(rows))
	for i, p := range rows {
		out[i] = ProjectOption{ID: p.ID, Label: ui.FullName(p.OrgSlug, p.Slug), Checked: slices.Contains(checked, p.ID.String())}
	}
	return out, nil
}

func formIDs(values []string) []uuid.UUID {
	var out []uuid.UUID
	for _, v := range values {
		if id, err := uuid.Parse(v); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// hasOwnProject dice si la cuenta tiene rol en alguno: ver uno por ser público o interno no es tener proyectos.
func (s *Server) hasOwnProject(ctx context.Context, actor authz.Actor, projects []store.Project) bool {
	return slices.ContainsFunc(projects, func(p store.Project) bool {
		ok, err := s.authz.HasRole(ctx, actor, authz.ProjectRes(p))
		return err == nil && ok
	})
}

// deviceMarked devuelve a la pantalla, con lo que falta, un «Aprobar» sin ningún proyecto marcado. Va antes de «Confirma que
// eres tú» para no pedirlo por un envío que no puede aprobar nada.
func (s *Server) deviceMarked(next acctFn) acctFn {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		if !s.formOrFail(w, r) {
			return
		}
		if formVal(r, "alcance") == "todo" || len(formIDs(r.PostForm["proyecto"])) > 0 {
			next(w, r, u, c)
			return
		}
		code := formVal(r, "user_code")
		req, err := s.oauth.FindDevice(r.Context(), c, code)
		if err != nil {
			s.deviceFail(w, r, u, code, err)
			return
		}
		msg := "No se aprobó: falta marcar un proyecto o elegir «Todos»."
		if req.Runner {
			msg = "No se registró: falta marcar al menos un proyecto."
		}
		s.deviceAsk(w, r, u, c, req, code, msg, http.StatusOK)
	}
}

func (s *Server) deviceApprove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	in := oauthsrv.DeviceApproval{Code: formVal(r, "user_code"), Scopes: r.PostForm["permiso"], All: formVal(r, "alcance") == "todo",
		ProjectIDs: formIDs(r.PostForm["proyecto"]), RunnerName: formVal(r, "nombre")}
	if raw := formVal(r, "como"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			s.deviceFail(w, r, u, "", &accounts.Error{Kind: accounts.KindInvalid, Msg: "Elige en nombre de quién actúa la máquina."})
			return
		}
		in.AgentID = id
	}
	done, err := s.oauth.ApproveDevice(r.Context(), c, in)
	if err != nil {
		if accounts.KindOf(err) != 0 && !errors.Is(err, oauthsrv.ErrNoSuchCode) && !errors.Is(err, oauthsrv.ErrTooManyGuesses) {
			// algo de lo marcado: la petición sigue viva, así que se vuelve a la misma pantalla
			if req, ferr := s.oauth.FindDevice(r.Context(), c, in.Code); ferr == nil {
				s.deviceAsk(w, r, u, c, req, in.Code, err.Error(), http.StatusBadRequest)
				return
			}
		}
		s.deviceFail(w, r, u, "", err)
		return
	}
	// Lo que actúa como un agente de organización lo gobierna ella: no hay nada que autorizar.
	var pending []store.ListSSOGatedOrgsRow
	if in.AgentID == uuid.Nil {
		pending = s.ssoPending(r.Context(), u.ID)
	} else if agent, err := s.q.GetUser(r.Context(), in.AgentID); err == nil && agent.ResponsibleOrgID == nil {
		pending = s.ssoPending(r.Context(), u.ID)
	}
	s.render(w, r, http.StatusOK, deviceDonePage(DeviceDoneVM{Page: s.devicePage(w, r, u, "Máquina aprobada"), Runner: done.Runner, Terminal: done.Terminal, Name: done.Name, As: done.As, Left: done.Left,
		ReadOnly: !done.Runner && !slices.Contains(in.Scopes, string(authz.ProjectLand)), Empty: !done.Runner && len(done.Scopes) == 0, SSOOrgs: pending}))
}

func (s *Server) deviceDeny(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	if err := s.oauth.DenyDevice(r.Context(), c, formVal(r, "user_code")); err != nil {
		s.deviceFail(w, r, u, "", err)
		return
	}
	s.render(w, r, http.StatusOK, deviceDonePage(DeviceDoneVM{Page: s.devicePage(w, r, u, "Petición rechazada"), Denied: true}))
}

// ---------- Ajustes → Máquinas ----------

// MachineRow es una sesión de `jig login` o del programa de terminal.
type MachineRow struct {
	ID                uuid.UUID
	Terminal          bool
	Name, OS          string
	As, ApprovedBy    string
	Permissions       string
	Reach             string
	Created, LastUsed time.Time
	LastIP            string
}

// RunnerRow es un runner en la lista.
type RunnerRow struct {
	ID              uuid.UUID
	Name, Org       string
	Owner           string
	Projects        string
	Waiting         string // de qué proyectos asignados no recibe trabajo todavía
	Created, LastOn time.Time
}

// MachinesVM es la lista.
type MachinesVM struct {
	Page
	Sessions []MachineRow
	Runners  []RunnerRow
	Others   []RunnerRow // de otras personas, en organizaciones que la persona dirige
}

var machinePermLabel = map[string]string{
	string(authz.ProjectRead): "leer", string(authz.ProjectComment): "comentar", string(authz.ProjectPropose): "proponer",
	string(authz.ProjectLand): "entrar cambios", string(authz.ProjectApprove): "aprobar zonas",
	string(authz.ProjectVisibility): "publicar y cambiar quién ve", string(authz.ProjectSettings): "ajustar",
	string(authz.ProjectChecks): "reportar CI", string(authz.ProjectRename): "renombrar", string(authz.ProjectArchive): "archivar",
	string(authz.ProjectExport): "exportar", string(authz.ProjectTasksRun): "lanzar tareas",
	string(authz.ProjectDeploy): "despliegues", string(authz.OrgRead): "ver la organización",
	string(authz.OrgProjectCreate): "crear proyectos y tableros", string(authz.IssuesExport): "exportar issues",
	string(authz.IssuesImport): "importar issues", string(authz.UserNotifications): "avisos", string(authz.UserCommunity): "destacar y seguir",
	string(authz.OrgCollections): "colecciones", string(authz.UserProfile): "perfil",
	string(authz.OrgExport):   "descargar la organización",
	string(authz.OrgAnnounce): "avisos de organización",
	string(authz.OrgTeams):    "equipos", string(authz.OrgProperties): "definir propiedades", string(authz.OrgInvites): "invitar a organizaciones", string(authz.ProjectInvites): "invitar a proyectos",
	string(authz.UserSnippets): "fragmentos", string(authz.AccountSessions): "sesiones",
	string(authz.UserBlocks): "bloqueos", string(authz.UserNotifySettings): "ajustes de avisos",
	string(authz.OrgAudit): "leer la auditoría", string(authz.OrgSecurityRead): "estado de seguridad",
}

func (s *Server) machinesView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := MachinesVM{Page: s.pageFor(w, r, u, "Máquinas conectadas", "ajustes", Crumb{Label: "Ajustes"}, Crumb{Label: "Máquinas"})}
	err := func() error {
		grants, err := s.oauth.MachinesOf(ctx, c)
		if err != nil {
			return err
		}
		for _, g := range grants {
			row := MachineRow{ID: g.ID, Terminal: g.ClientID == oauthsrv.ClientTerminal, Name: g.Machine, OS: g.MachineOs, As: g.Handle, Created: g.CreatedAt.Time, LastUsed: g.LastUsedAt.Time}
			if g.ApproverHandle != g.Handle {
				row.ApprovedBy = g.ApproverHandle
			}
			if g.LastUsedIp != nil {
				row.LastIP = *g.LastUsedIp
			}
			var perms []string
			for _, p := range g.Scopes {
				if label := machinePermLabel[p]; label != "" {
					perms = append(perms, label)
				}
			}
			row.Permissions = joinList(perms)
			row.Reach = "Todos los proyectos en los que tiene un rol"
			if row.Terminal {
				row.Reach = "Todos los proyectos que puede ver"
			}
			if len(g.ProjectIds) > 0 {
				names, err := s.q.GetProjectNamesByID(ctx, g.ProjectIds)
				if err != nil {
					return err
				}
				var l []string
				for _, p := range names {
					l = append(l, p.OrgSlug+"/"+p.Slug)
				}
				row.Reach = joinList(l)
				if len(l) == 0 {
					row.Reach = "Sus proyectos ya no existen"
				}
			}
			vm.Sessions = append(vm.Sessions, row)
		}
		mine, err := s.q.ListRunnersOfOwner(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, x := range mine {
			row := RunnerRow{ID: x.ID, Name: x.Name, Org: x.OrgName, Owner: x.OwnerHandle, Created: x.CreatedAt.Time, LastOn: x.LastSeenAt.Time}
			if row.Projects, row.Waiting, err = s.runnerProjectList(r, x.OrgID, x.ID); err != nil {
				return err
			}
			vm.Runners = append(vm.Runners, row)
		}
		others, err := s.q.ListRunnersOfMyOrgs(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, x := range others {
			row := RunnerRow{ID: x.ID, Name: x.Name, Org: x.OrgName, Owner: x.OwnerHandle, Created: x.CreatedAt.Time, LastOn: x.LastSeenAt.Time}
			if row.Projects, row.Waiting, err = s.runnerProjectList(r, x.OrgID, x.ID); err != nil {
				return err
			}
			vm.Others = append(vm.Others, row)
		}
		return nil
	}()
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus máquinas", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	s.render(w, r, http.StatusOK, machinesPage(vm))
}

func (s *Server) runnerProjectList(r *http.Request, org, id uuid.UUID) (projects, waiting string, err error) {
	ps, err := s.q.ListRunnerProjects(r.Context(), id)
	if err != nil {
		return "", "", err
	}
	why, err := s.runnerWaiting(r.Context(), org, ps)
	if err != nil {
		return "", "", err
	}
	var l, held []string
	for _, p := range ps {
		l = append(l, p.OrgSlug+"/"+p.Slug)
		if why[p.ID] != "" {
			held = append(held, p.OrgSlug+"/"+p.Slug)
		}
	}
	if len(l) == 0 {
		return "Sin proyectos: no recibe trabajo", "", nil
	}
	if len(held) > 0 {
		waiting = "No recibe trabajo de " + joinList(held) + ". Abre el runner para ver por qué."
	}
	return joinList(l), waiting, nil
}

// runnerWaits dice por qué un runner de la organización org no recibe el trabajo de p, o "" si no hay motivo. group es lo que
// jig tiene que saber de p para dárselo (tokens.JigGroup); el repaso de la cola apunta en p.JigOrg lo que ya le dijo.
func runnerWaits(p store.Project, org uuid.UUID, group string) string {
	switch {
	case p.OrgID != org:
		return "No recibe su trabajo: el proyecto ahora es de otra organización que el runner."
	case p.JigOrg == nil || *p.JigOrg != group:
		return "Todavía no recibe su trabajo: falta confirmar que el proyecto y el runner son del mismo dueño. Suele tardar un minuto; si sigue así, avisa a quien administra la instalación."
	}
	return ""
}

// runnerWaiting aplica runnerWaits a los proyectos asignados a un runner, por proyecto. Con un jig que todavía no distingue
// dueños no hay motivo que dar; solo se le pregunta cuando algo parece faltar.
func (s *Server) runnerWaiting(ctx context.Context, org uuid.UUID, ps []store.ListRunnerProjectsRow) (map[uuid.UUID]string, error) {
	if len(ps) == 0 {
		return nil, nil
	}
	responsible, err := tokens.OrgResponsible(ctx, s.q, org)
	if err != nil {
		return nil, err
	}
	group := tokens.JigGroup(s.exch.Issuer, responsible)
	why := map[uuid.UUID]string{}
	for _, row := range ps {
		p, err := s.q.GetProjectByID(ctx, row.ID)
		if err != nil {
			return nil, err
		}
		if w := runnerWaits(p, org, group); w != "" {
			why[p.ID] = w
		}
	}
	if len(why) > 0 {
		if ok, err := s.jd.SupportsProjectGroup(ctx); err != nil || !ok {
			return nil, nil // sin jigd a mano no se afirma nada
		}
	}
	return why, nil
}

func (s *Server) machineRevoke(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, machinesPath, s.oauth.RevokeMachine(r.Context(), c, id), "Sesión revocada. El token que la máquina ya tenga vale como mucho 5 minutos.")
}

// RunnerProjectRow es un proyecto de un runner; CanRemove, si quien mira puede quitarlo.
type RunnerProjectRow struct {
	ID        uuid.UUID
	Label     string
	CanRemove bool
	Waiting   string // por qué no recibe su trabajo, si no lo recibe
}

// RunnerVM es el detalle de un runner.
type RunnerVM struct {
	Page
	Runner      store.Runner
	Org, Owner  string
	Fingerprint string
	Mine        bool
	Projects    []RunnerProjectRow
	Addable     []ProjectOption
}

// runnerVisible lee un runner vivo que la persona puede ver: el suyo o el de una organización que dirige.
func (s *Server) runnerVisible(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Runner, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return store.Runner{}, false
	}
	x, err := s.q.GetRunner(r.Context(), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		s.notFound(w, r)
		return x, false
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el runner", "Es un fallo nuestro; mira el registro del servidor.")
		return x, false
	case x.RevokedAt.Valid || x.OwnerUserID != c.Actor.ID && !s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(x.OrgID)):
		s.notFound(w, r)
		return x, false
	}
	return x, true
}

func (s *Server) runnerView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	x, ok := s.runnerVisible(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	vm := RunnerVM{Runner: x, Mine: x.OwnerUserID == u.ID, Fingerprint: oauthsrv.Fingerprint(x.Jkt),
		Page: s.pageFor(w, r, u, x.Name, "ajustes", Crumb{Label: "Ajustes"}, Crumb{Label: "Máquinas", Href: machinesPath}, Crumb{Label: x.Name})}
	err := func() error {
		org, err := s.q.GetOrg(ctx, x.OrgID)
		if err != nil {
			return err
		}
		vm.Org = org.Name
		owner, err := s.q.GetUser(ctx, x.OwnerUserID)
		if err != nil {
			return err
		}
		vm.Owner = owner.Handle
		ps, err := s.q.ListRunnerProjects(ctx, x.ID)
		if err != nil {
			return err
		}
		mine, err := s.runners.Administered(ctx, c.Actor)
		if err != nil {
			return err
		}
		admin := map[uuid.UUID]bool{}
		for _, p := range mine {
			admin[p.ID] = true
		}
		why, err := s.runnerWaiting(ctx, x.OrgID, ps)
		if err != nil {
			return err
		}
		assigned := map[uuid.UUID]bool{}
		for _, p := range ps {
			assigned[p.ID] = true
			vm.Projects = append(vm.Projects, RunnerProjectRow{ID: p.ID, Label: ui.FullName(p.OrgSlug, p.Slug), CanRemove: vm.Mine && admin[p.ID], Waiting: why[p.ID]})
		}
		if vm.Mine {
			free := slices.DeleteFunc(mine, func(p store.Project) bool { return p.OrgID != x.OrgID || assigned[p.ID] })
			vm.Addable, err = s.projectOptions(r, free, nil)
		}
		return err
	}()
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el runner", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	s.render(w, r, http.StatusOK, runnerPage(vm))
}

func runnerURL(id uuid.UUID) string { return machinesPath + "/runners/" + id.String() }

func (s *Server) runnerAssign(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !s.formOrFail(w, r) {
		if err != nil {
			s.notFound(w, r)
		}
		return
	}
	project, err := uuid.Parse(formVal(r, "proyecto"))
	if err != nil {
		s.finish(w, r, runnerURL(id), errString("Elige un proyecto."), "")
		return
	}
	s.finish(w, r, runnerURL(id), s.runners.Assign(r.Context(), c, id, project), "Proyecto asignado. Lo recibe con su próximo token, en 5 minutos como mucho.")
}

func (s *Server) runnerUnassign(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err1 := uuid.Parse(r.PathValue("id"))
	project, err2 := uuid.Parse(r.PathValue("project"))
	if err1 != nil || err2 != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, runnerURL(id), s.runners.Unassign(r.Context(), c, id, project), "Proyecto quitado. El token que ya tiene vale como mucho 5 minutos.")
}

func (s *Server) runnerRevoke(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	_, notice, err := s.runners.Revoke(r.Context(), c, id)
	msg := "Runner revocado: no se le renueva el token."
	switch notice {
	case runners.NoticeSent:
		msg += " jigd ya no le acepta resultados."
	case runners.NoticeUnsupported:
		msg += " jigd no lo corta al momento: puede seguir pidiendo y entregando trabajo hasta que caduque su token, como mucho 5 minutos."
	case runners.NoticeFailed:
		msg += " No se pudo avisar a jigd: puede seguir pidiendo y entregando trabajo hasta que caduque su token, como mucho 5 minutos."
	}
	s.finish(w, r, machinesPath, err, msg)
}

// orDash pone una raya donde la máquina no dijo nada.
func orDash(v string) string {
	if v == "" {
		return "—"
	}
	return v
}

func machineName(v string) string {
	if v == "" {
		return "Máquina sin nombre"
	}
	return v
}
