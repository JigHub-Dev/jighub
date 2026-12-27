package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/oauthsrv"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Máquinas conectadas (docs/CUENTAS-Y-PERMISOS.md): /dispositivo aprueba el código de `jig login`, `jig runner login` y el del
// programa de terminal, y
// Ajustes → Máquinas lista las sesiones y los runners. Las reglas están en internal/oauthsrv e internal/runners.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /oauth/device_authorization", s.oauth.HandleDeviceAuthorization)
		g.HandleFunc("GET "+vbase.DevicePath, s.acct(s.deviceForm))
		g.HandleFunc("POST "+vbase.DevicePath, s.acct(s.deviceLookup))
		g.HandleFunc("POST "+vbase.DevicePath+"/aprobar", s.acct(s.deviceMarked(s.fresh(s.deviceApprove))))
		g.HandleFunc("POST "+vbase.DevicePath+"/rechazar", s.acct(s.deviceDeny))
		// Recargar, volver atrás o regresar de «Confirma que eres tú» pide estas direcciones con GET.
		g.HandleFunc("GET "+vbase.DevicePath+"/aprobar", s.acct(s.deviceRestart))
		g.HandleFunc("GET "+vbase.DevicePath+"/rechazar", s.acct(s.deviceRestart))

		g.HandleFunc("GET "+vbase.MachinesPath, s.acct(s.machinesView))
		g.HandleFunc("POST "+vbase.MachinesPath+"/sesiones/{id}/revocar", s.acct(s.machineRevoke))
		g.HandleFunc("GET "+vbase.MachinesPath+"/runners/{id}", s.acct(s.runnerView))
		g.HandleFunc("POST "+vbase.MachinesPath+"/runners/{id}/proyectos", s.acct(s.runnerAssign))
		g.HandleFunc("POST "+vbase.MachinesPath+"/runners/{id}/proyectos/{project}/quitar", s.acct(s.runnerUnassign))
		g.HandleFunc("POST "+vbase.MachinesPath+"/runners/{id}/revocar", s.acct(s.runnerRevoke))
	})
	for k, v := range map[string]idioma.Texto{
		audit.DeviceApproved:       textos.CuentasRegistroAudDeviceApproved,
		audit.DeviceDenied:         textos.CuentasRegistroAudDeviceDenied,
		audit.DeviceRevoked:        textos.CuentasRegistroAudDeviceRevoked,
		audit.DeviceReuse:          textos.CuentasRegistroAudDeviceReuse,
		audit.DeviceRejected:       textos.CuentasRegistroAudDeviceRejected,
		audit.RunnerRegistered:     textos.CuentasRegistroAudRunnerRegistered,
		audit.RunnerProjectAdded:   textos.CuentasRegistroAudRunnerProjectAdded,
		audit.RunnerProjectRemoved: textos.CuentasRegistroAudRunnerProjectRemoved,
		audit.RunnerRevoked:        textos.CuentasRegistroAudRunnerRevoked,
	} {
		vbase.AuditText(k, v)
	}
}

// ---------- /dispositivo ----------

func (s *Server) devicePage(w http.ResponseWriter, r *http.Request, u store.User, title string) vbase.Page {
	noStore(w)
	return s.pageFor(w, r, u, title, "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.CuentasConectarMaquinas.T(r.Context()), Href: vbase.MachinesPath}, vbase.Crumb{Label: textos.CuentasConectarConectar.T(r.Context())})
}

// deviceRestart vuelve a la caja del código sin aprobar ni rechazar nada.
func (s *Server) deviceRestart(w http.ResponseWriter, r *http.Request, _ store.User, _ accounts.Caller) {
	noStore(w)
	http.Redirect(w, r, vbase.DevicePath, http.StatusSeeOther)
}

// deviceForm solo enseña la caja del código: nada de lo que venga en la dirección se rellena ni se busca.
func (s *Server) deviceForm(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.render(w, r, http.StatusOK, vcuentas.DeviceCodePage(vcuentas.DeviceCodeVM{Page: s.devicePage(w, r, u, textos.CuentasConectarConectarMaquina.T(r.Context()))}))
}

// deviceFail vuelve a la caja del código con el motivo.
func (s *Server) deviceFail(w http.ResponseWriter, r *http.Request, u store.User, code string, err error) {
	if accounts.KindOf(err) == 0 {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasConectarNoPudimosAtender.T(r.Context()), textos.CuentasConectarFalloNuestro.T(r.Context()))
		return
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, oauthsrv.ErrTooManyGuesses):
		status = http.StatusTooManyRequests
	case errors.Is(err, oauthsrv.ErrNoSuchCode):
		status = http.StatusNotFound
	}
	s.render(w, r, limitStatus(w, r, err, status), vcuentas.DeviceCodePage(vcuentas.DeviceCodeVM{Page: s.devicePage(w, r, u, textos.CuentasConectarConectarMaquina.T(r.Context())), Code: code, Error: deviceMessage(r.Context(), err)}))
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
	title := textos.CuentasConectarConectarMaquina.T(ctx)
	if req.Runner {
		title = textos.CuentasConectarRegistrarRunner.T(ctx)
	} else if req.Terminal {
		title = textos.CuentasConectarConectarTerminal.T(ctx)
	}
	vm := vcuentas.DeviceApproveVM{Page: s.devicePage(w, r, u, title), Code: oauthsrv.FormatUserCode(code), Req: req, MyIP: c.IP, Handle: u.Handle, Error: msg,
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
		vm.Wanted = formVal(r, "proyecto_nombre")
		shortcut, pressed := terminalShortcuts[formVal(r, "marcar")]
		switch vm.MarkedAll = formVal(r, "marcar") == "todo"; {
		case pressed: // marca exactamente lo del atajo; aprobar sigue siendo otro paso
			vm.Shortcut, vm.All, vm.Marked = formVal(r, "marcar"), shortcut.all, nil
			for _, p := range shortcut.perms {
				vm.Marked = append(vm.Marked, string(p))
			}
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
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasConectarNoPudimosProyectos.T(ctx), textos.CuentasConectarFalloNuestro.T(ctx))
		return
	}
	if !req.Runner && !req.Terminal {
		s.markWithoutRole(ctx, u, c.Actor, projects, vm.Projects)
	}
	// Con uno solo no hay nada que elegir: la primera vez sale marcado, si tienes rol en él. Con varios no se marca ninguno. A un
	// runner no se le marca ninguno nunca: ejecuta código, y ese único proyecto puede ser uno al que otra persona acaba de sumarte.
	// «Todos» no viene marcado en ningún caso: alcanza también los de organizaciones que te den después.
	if msg == "" && formVal(r, "marcar") == "" && !req.Runner && len(vm.Projects) == 1 && s.hasOwnProject(ctx, c.Actor, projects) {
		vm.Projects[0].Checked = true
	}
	if req.Terminal {
		if vm.Shortcut != "" && vm.Wanted != "" {
			vm.Unknown = !markTyped(vm.Wanted, vm.Projects)
		}
		checkedFirst(vm.Projects)
	}
	if !req.Runner {
		vm.SSOOrgs = s.ssoPending(ctx, u.ID)
	}
	if req.Terminal {
		s.render(w, r, status, vcuentas.DeviceTerminalPage(vm))
		return
	}
	s.render(w, r, status, vcuentas.DeviceApprovePage(vm))
}

// markWithoutRole señala los públicos en los que no hay rol: se ven, pero el token de la máquina no los lleva.
func (s *Server) markWithoutRole(ctx context.Context, u store.User, actor authz.Actor, projects []store.Project, options []vcuentas.ProjectOption) {
	public := slices.DeleteFunc(slices.Clone(projects), func(p store.Project) bool { return p.Visibility != authz.VisPublic })
	if len(public) == 0 {
		return
	}
	roles, err := s.authz.Tanda(ctx, u.ID, public)
	if err != nil {
		slog.WarnContext(ctx, "dispositivo: papeles", "error", err)
		return
	}
	for _, p := range public {
		if ok, err := roles.HasRole(ctx, actor, authz.ProjectRes(p)); err == nil && !ok {
			if i := slices.IndexFunc(options, func(o vcuentas.ProjectOption) bool { return o.ID == p.ID }); i >= 0 {
				options[i].NoRole, options[i].Checked = true, false
			}
		}
	}
}

// projectOptions son los proyectos con su organización, en orden.
func (s *Server) projectOptions(r *http.Request, projects []store.Project, checked []string) ([]vcuentas.ProjectOption, error) {
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	rows, err := s.q.GetProjectNamesByID(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	out := make([]vcuentas.ProjectOption, len(rows))
	for i, p := range rows {
		out[i] = vcuentas.ProjectOption{ID: p.ID, Label: ui.FullName(p.OrgSlug, p.Slug), Checked: slices.Contains(checked, p.ID.String())}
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
		msg := textos.CuentasConectarNoAprobo.T(r.Context())
		if req.Runner {
			msg = textos.CuentasConectarNoRegistro.T(r.Context())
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
			// El mensaje ya va en el idioma de quien mira: deviceFail lo enseña tal cual.
			s.deviceFail(w, r, u, "", &accounts.Error{Kind: accounts.KindInvalid, Msg: textos.CuentasConectarEligeComo.T(r.Context())})
			return
		}
		in.AgentID = id
	}
	done, err := s.oauth.ApproveDevice(r.Context(), c, in)
	if err != nil {
		if accounts.KindOf(err) != 0 && !errors.Is(err, oauthsrv.ErrNoSuchCode) && !errors.Is(err, oauthsrv.ErrTooManyGuesses) {
			// algo de lo marcado: la petición sigue viva, así que se vuelve a la misma pantalla
			if req, ferr := s.oauth.FindDevice(r.Context(), c, in.Code); ferr == nil {
				s.deviceAsk(w, r, u, c, req, in.Code, deviceMessage(r.Context(), err), http.StatusBadRequest)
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
	s.render(w, r, http.StatusOK, vcuentas.DeviceDonePage(vcuentas.DeviceDoneVM{Page: s.devicePage(w, r, u, textos.CuentasConectarMaquinaAprobada.T(r.Context())), Runner: done.Runner, Terminal: done.Terminal, Name: done.Name, As: done.As, Left: done.Left,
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
	s.render(w, r, http.StatusOK, vcuentas.DeviceDonePage(vcuentas.DeviceDoneVM{Page: s.devicePage(w, r, u, textos.CuentasConectarPeticionRechazada.T(r.Context())), Denied: true}))
}

// ---------- Ajustes → Máquinas ----------

// machinePermLabel son las etiquetas de los permisos en español; otros archivos suman las suyas. La pantalla las lee en su
// idioma de textos.CuentasConectarPermisos.
var machinePermLabel = func() map[string]string {
	labels := map[string]string{}
	for permission, text := range textos.CuentasConectarPermisos {
		labels[permission] = text.En(idioma.ES)
	}
	return labels
}()

// machinePerm es la etiqueta de un permiso en el idioma de ctx; vacía si no tiene.
func machinePerm(ctx context.Context, permission string) string {
	if text, ok := textos.CuentasConectarPermisos[permission]; ok {
		return text.T(ctx)
	}
	return machinePermLabel[permission]
}

// deviceMessage es lo que hay que enseñar de un «no» del flujo de dispositivo, con sus cifras si las lleva.
func deviceMessage(ctx context.Context, err error) string {
	var withData interface{ Mensaje(context.Context) string }
	if errors.As(err, &withData) {
		return withData.Mensaje(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

func (s *Server) machinesView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := vcuentas.MachinesVM{Page: s.pageFor(w, r, u, textos.CuentasConectarMaquinasConectadas.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx)}, vbase.Crumb{Label: textos.CuentasConectarMaquinas.T(ctx)})}
	err := func() error {
		grants, err := s.oauth.MachinesOf(ctx, c)
		if err != nil {
			return err
		}
		for _, g := range grants {
			row := vcuentas.MachineRow{ID: g.ID, Terminal: g.ClientID == oauthsrv.ClientTerminal, Name: g.Machine, OS: g.MachineOs, As: g.Handle, Created: g.CreatedAt.Time, LastUsed: g.LastUsedAt.Time}
			row.Expired = aparatos.GrantExpired(row.Created, row.LastUsed, g.TokensUntil.Time)
			if g.ApproverHandle != g.Handle {
				row.ApprovedBy = g.ApproverHandle
			}
			if g.LastUsedIp != nil {
				row.LastIP = *g.LastUsedIp
			}
			var perms []string
			for _, p := range g.Scopes {
				if label := machinePerm(ctx, p); label != "" {
					perms = append(perms, label)
				}
			}
			row.Permissions = vbase.JoinList(perms)
			row.Reach = textos.CuentasConectarProyectosConRol.T(ctx)
			if row.Terminal {
				row.Reach = textos.CuentasConectarProyectosQueVe.T(ctx)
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
				row.Reach = vbase.JoinList(l)
				if len(l) == 0 {
					row.Reach = textos.CuentasConectarProyectosYaNoExisten.T(ctx)
				}
			}
			vm.Sessions = append(vm.Sessions, row)
		}
		slices.SortStableFunc(vm.Sessions, func(a, b vcuentas.MachineRow) int { return expiredLast(a.Expired, b.Expired) })
		s.syncRunners(ctx, u.ID) // lo que jig haya revocado sale ya como «Revocado»
		mine, err := s.q.ListRunnersOfOwner(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, x := range mine {
			row := vcuentas.RunnerRow{ID: x.ID, Name: x.Name, Org: x.OrgName, Owner: x.OwnerHandle, Created: x.CreatedAt.Time, LastOn: x.LastSeenAt.Time,
				Revoked: x.RevokedAt.Valid}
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
			row := vcuentas.RunnerRow{ID: x.ID, Name: x.Name, Org: x.OrgName, Owner: x.OwnerHandle, Created: x.CreatedAt.Time, LastOn: x.LastSeenAt.Time,
				Revoked: x.RevokedAt.Valid}
			if row.Projects, row.Waiting, err = s.runnerProjectList(r, x.OrgID, x.ID); err != nil {
				return err
			}
			vm.Others = append(vm.Others, row)
		}
		return nil
	}()
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasConectarNoPudimosMaquinas.T(ctx), textos.CuentasConectarFalloNuestro.T(ctx))
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.MachinesPage(vm))
}

// syncRunners pregunta a jigd por los runners vivos que la persona ve en «Máquinas» (runners.Service.Sync).
func (s *Server) syncRunners(ctx context.Context, user uuid.UUID) {
	var ids []uuid.UUID
	mine, err := s.q.ListRunnersOfOwner(ctx, user)
	if err == nil {
		for _, x := range mine {
			if !x.RevokedAt.Valid {
				ids = append(ids, x.ID)
			}
		}
	}
	others, err := s.q.ListRunnersOfMyOrgs(ctx, user)
	if err == nil {
		for _, x := range others {
			if !x.RevokedAt.Valid {
				ids = append(ids, x.ID)
			}
		}
	}
	s.runners.Sync(ctx, ids) // si una lectura falló, la de la lista lo dirá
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
		return textos.CuentasConectarRunnerSinProyectos.T(r.Context()), "", nil
	}
	if len(held) > 0 {
		waiting = textos.CuentasConectarRunnerNoRecibeDe.T(r.Context(), vbase.JoinList(held))
	}
	return vbase.JoinList(l), waiting, nil
}

// runnerWaits dice por qué un runner de la organización org no recibe el trabajo de p, o "" si no hay motivo. group es lo que
// jig tiene que saber de p para dárselo (tokens.JigGroup); el repaso de la cola apunta en p.JigOrg lo que ya le dijo.
func runnerWaits(p store.Project, org uuid.UUID, group string) string {
	if text, waits := runnerWaitText(p, org, group); waits {
		return text.En(idioma.ES)
	}
	return ""
}

// runnerWaitText es el motivo de runnerWaits en los dos idiomas.
func runnerWaitText(p store.Project, org uuid.UUID, group string) (idioma.Texto, bool) {
	switch {
	case p.OrgID != org:
		return textos.CuentasConectarRunnerOtraOrg, true
	case p.JigOrg == nil || *p.JigOrg != group:
		return textos.CuentasConectarRunnerFaltaConfirmar, true
	}
	return idioma.Texto{}, false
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
		if text, waits := runnerWaitText(p, org, group); waits {
			why[p.ID] = text.T(ctx)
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
	s.finish(w, r, vbase.MachinesPath, s.oauth.RevokeMachine(r.Context(), c, id), textos.CuentasConectarSesionRevocada.T(r.Context()))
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
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasConectarNoPudimosRunner.T(r.Context()), textos.CuentasConectarFalloNuestro.T(r.Context()))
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
	s.runners.Sync(ctx, []uuid.UUID{x.ID})
	if x, ok = s.runnerVisible(w, r, c); !ok { // jig lo tenía revocado
		return
	}
	vm := vcuentas.RunnerVM{Runner: x, Mine: x.OwnerUserID == u.ID, Fingerprint: oauthsrv.Fingerprint(x.Jkt),
		Page: s.pageFor(w, r, u, x.Name, "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx)}, vbase.Crumb{Label: textos.CuentasConectarMaquinas.T(ctx), Href: vbase.MachinesPath}, vbase.Crumb{Label: x.Name})}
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
			vm.Projects = append(vm.Projects, vcuentas.RunnerProjectRow{ID: p.ID, Label: ui.FullName(p.OrgSlug, p.Slug), CanRemove: vm.Mine && admin[p.ID], Waiting: why[p.ID]})
		}
		if vm.Mine {
			free := slices.DeleteFunc(mine, func(p store.Project) bool { return p.OrgID != x.OrgID || assigned[p.ID] })
			vm.Addable, err = s.projectOptions(r, free, nil)
		}
		return err
	}()
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasConectarNoPudimosRunner.T(r.Context()), textos.CuentasConectarFalloNuestro.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.RunnerPage(vm))
}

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
		s.finish(w, r, vcuentas.RunnerURL(id), errString(textos.CuentasConectarEligeProyecto.T(r.Context())), "")
		return
	}
	s.finish(w, r, vcuentas.RunnerURL(id), s.runners.Assign(r.Context(), c, id, project), textos.CuentasConectarProyectoAsignado.T(r.Context()))
}

func (s *Server) runnerUnassign(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err1 := uuid.Parse(r.PathValue("id"))
	project, err2 := uuid.Parse(r.PathValue("project"))
	if err1 != nil || err2 != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, vcuentas.RunnerURL(id), s.runners.Unassign(r.Context(), c, id, project), textos.CuentasConectarProyectoQuitado.T(r.Context()))
}

func (s *Server) runnerRevoke(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	_, notice, err := s.runners.Revoke(r.Context(), c, id)
	ctx := r.Context()
	msg := textos.CuentasConectarRunnerRevocado.T(ctx)
	switch notice {
	case runners.NoticeSent:
		msg += " " + textos.CuentasConectarJigdNoAcepta.T(ctx)
	case runners.NoticeUnsupported:
		msg += " " + textos.CuentasConectarJigdNoCorta.T(ctx)
	case runners.NoticeFailed:
		msg += " " + textos.CuentasConectarJigdSinAviso.T(ctx)
	}
	s.finish(w, r, vbase.MachinesPath, err, msg)
}
