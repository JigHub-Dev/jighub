package web

// Contener a un agente (/agentes/{handle}/contener): quien puede pararlo lo para, suelta
// lo que tiene tomado, cancela sus tareas, retira sus notas y avisos y pasa a borrador sus propuestas, con una confirmación.
// Cada paso pide su propio permiso, el mismo que hacerlo a mano; lo que no se puede hacer se dice. Nada se borra: la parada se
// reanuda, el issue vuelve a la cola, la nota se puede fijar otra vez y el borrador se marca listo (un aviso de intención dura
// horas y solo se quita). Ejecutar es de una persona en la web: la API, `jh` y MCP leen el informe del agente.

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/parte"
	"jighub/internal/proposals"
	"jighub/internal/revert"
	"jighub/internal/rls"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /agentes/{handle}/contener", s.acct(s.containView))
		g.HandleFunc("POST /agentes/{handle}/contener", s.acct(s.containRun))
	})
	vbase.AuditLabels[audit.AgentContained] = textos.OrgBAuditContuvo.En(idioma.ES)
}

const (
	// containMax es cuántas tareas tomadas y propuestas abiertas suyas se miran en un proyecto.
	containMax = 500
	// containReasonMax es lo más largo del motivo que dejan lo soltado y las notas retiradas.
	containReasonMax = 200
	// containAuditMax es cuántos pasos hechos se nombran en la auditoría.
	containAuditMax = 100
)

// containHref es el enlace del informe a «contener».
func (s *Server) containHref(r *http.Request, u store.User, vm vbase.AgentReportVM) string {
	if _, token := ctxActor(r.Context()); token {
		return ""
	}
	agent, err := s.q.GetUserByHandle(r.Context(), strings.ToLower(vm.R.Agent))
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.logErr(r, err)
		}
		return ""
	}
	may, err := s.accounts.MayStopAgent(r.Context(), accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}, agent)
	if err != nil {
		s.logErr(r, err)
	}
	if !may {
		return ""
	}
	return "/agentes/" + url.PathEscape(agent.Handle) + "/contener" + periodQuery(vm.Form)
}

// containReason es lo que queda escrito en lo que se suelta o se retira.
func containReason(agent, motive string) string {
	t := "Contención de @" + agent // idioma: no (se guarda)
	if motive = strings.Join(strings.Fields(motive), " "); motive != "" {
		t += ": " + motive
	}
	if r := []rune(t); len(r) > containReasonMax {
		return string(r[:containReasonMax-1]) + "…"
	}
	return t
}

// containLoad arma lo que hay que contener. Solo quien puede parar al agente; a los demás, como si no existiera.
func (s *Server) containLoad(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, motive string) (vadmin.ContainVM, store.User, bool) {
	ctx := r.Context()
	vm := vadmin.ContainVM{Reason: motive}
	// Se ejecuta en la web y con la sesión de una persona: con un token (API, `jh`, MCP) solo se lee el informe.
	if _, token := ctxActor(ctx); token {
		s.notFound(w, r)
		return vm, store.User{}, false
	}
	agent, err := s.q.GetUserByHandle(ctx, strings.ToLower(r.PathValue("handle")))
	may := false
	switch {
	case err == nil:
		may, err = s.accounts.MayStopAgent(ctx, c, agent)
	case errors.Is(err, pgx.ErrNoRows):
		err = nil
	}
	if err != nil {
		s.containBroken(w, r, err)
		return vm, agent, false
	}
	if !may {
		s.notFound(w, r)
		return vm, agent, false
	}
	base := "/agentes/" + url.PathEscape(agent.Handle)
	q := r.URL.Query()
	vm.Agent, vm.Report = agent.Handle, base+"/informe"
	vm.Form = vbase.SwarmReportVM{Base: base + "/contener", NoMark: true, Since: q.Get("desde"), Hours: q.Get("horas")}
	now := time.Now()
	per, err := parte.Parse(vm.Form.Since, vm.Form.Hours, time.Time{}, now)
	if err != nil {
		vm.Form.Error = textos.OrgBPeriodoNoVale.T(ctx)
		vm.Form.Since, vm.Form.Hours = "", ""
		if per, err = parte.Parse("", "", time.Time{}, now); err != nil {
			s.containBroken(w, r, err)
			return vm, agent, false
		}
	}
	vm.Period = per
	vm.Action = vm.Form.Base + periodQuery(vm.Form)
	vm.Revert = base + "/revertir" + periodQuery(vm.Form)

	rep, err := s.swarmReportSources().Agent(ctx, c.Actor, agent.Handle, per)
	if errors.Is(err, parte.ErrNoAgent) { // puede pararlo, pero no ve nada suyo
		err = nil
	}
	if err != nil {
		s.containBroken(w, r, err)
		return vm, agent, false
	}
	vm.Omitted = rep.Omitted

	account, err := s.containAccount(ctx, c, agent, motive)
	if err != nil {
		s.containBroken(w, r, err)
		return vm, agent, false
	}
	vm.Groups, vm.AgentHref = []vadmin.ContainGroup{account}, account.Steps[0].Href
	for _, p := range rep.Projects {
		org, err := s.q.GetOrg(ctx, p.Row.OrgID)
		if err != nil {
			s.containBroken(w, r, err)
			return vm, agent, false
		}
		ref := vbase.ProjectRef{Org: org, Project: p.Row}
		group, err := s.containProject(rls.WithOrg(ctx, p.Row.OrgID), u, c, agent, ref, p, motive)
		if err != nil {
			s.containBroken(w, r, err)
			return vm, agent, false
		}
		if len(group.Steps)+len(group.Missing) > 0 {
			vm.Groups = append(vm.Groups, group)
		}
		s.containLanded(r.WithContext(rls.WithOrg(ctx, p.Row.OrgID)), &vm, u, ref, p)
	}
	slices.SortStableFunc(vm.Landed, func(a, b vadmin.ContainLanded) int {
		return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Project, b.Project), cmp.Compare(b.Tx, a.Tx))
	})
	return vm, agent, true
}

func (s *Server) containBroken(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "contener a un agente", "error", err)
	s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoAbrirPantalla.T(r.Context()),
		textos.OrgBFalloLecturaContener.T(r.Context()))
}

// inSpanish es el contexto de lo que se guarda: la auditoría va en español.
func inSpanish() context.Context { return idioma.Con(context.Background(), string(idioma.ES)) }

// containAccount es lo de la cuenta: pararla. Va primero para que no tome nada mientras se suelta lo demás.
func (s *Server) containAccount(ctx context.Context, c accounts.Caller, agent store.User, motive string) (vadmin.ContainGroup, error) {
	href := "/ajustes/agentes/" + url.PathEscape(agent.Handle)
	if agent.ResponsibleOrgID != nil {
		org, err := s.q.GetOrg(ctx, *agent.ResponsibleOrgID)
		if err != nil {
			return vadmin.ContainGroup{}, err
		}
		href = "/orgs/" + url.PathEscape(org.Slug) + "/agentes/" + url.PathEscape(agent.Handle)
	}
	es := inSpanish()
	halt := vadmin.ContainStep{Href: href, What: textos.OrgBParar.T(ctx, agent.Handle), Record: textos.OrgBLaCuenta.T(es) + ": " + textos.OrgBParar.T(es, agent.Handle)}
	if agent.HaltedAt.Valid {
		halt.What, halt.Done = textos.OrgBYaParadoDesde.T(ctx, agent.Handle, idioma.DiaHora(ctx, agent.HaltedAt.Time.Local())), true
	} else {
		halt.Run = func(ctx context.Context) (string, error) {
			already, err := s.accounts.HaltAgent(ctx, c, agent, containReason(agent.Handle, motive))
			if already {
				return textos.OrgBYaParado.T(ctx), err
			}
			return "", err
		}
	}
	return vadmin.ContainGroup{Title: textos.OrgBLaCuenta.T(ctx), Steps: []vadmin.ContainStep{halt}}, nil
}

// containProject son los pasos de un proyecto. ctx lleva su organización.
func (s *Server) containProject(ctx context.Context, u store.User, c accounts.Caller, agent store.User, ref vbase.ProjectRef, p parte.AgentProject, motive string) (vadmin.ContainGroup, error) {
	g := vadmin.ContainGroup{ProjectV: ref.Project.ID, Title: p.Name, Href: p.Path, Missing: p.Missing}
	project, orgID := ref.Project, ref.Project.OrgID
	actor := c.Actor
	member := s.isMember(ctx, project, &u)
	land := s.can(ctx, &u, authz.ProjectLand, ref)
	why := containReason(agent.Handle, motive)
	es := inSpanish()
	record := func(what func(context.Context) string) string { return p.Name + ": " + what(es) }

	// add apunta un paso que pide permiso; sin él, con su porqué.
	add := func(step vadmin.ContainStep, may bool, no string, run func(context.Context) (string, error)) {
		switch {
		case project.ArchivedAt.Valid:
			step.Why = textos.OrgBProyectoArchivado.T(ctx)
		case !may:
			step.Why = no
		default:
			step.Run = func(ctx context.Context) (string, error) { return run(rls.WithOrg(ctx, orgID)) }
		}
		g.Steps = append(g.Steps, step)
	}

	if member && !secciones.Off(project, secciones.Issues) {
		rows, err := s.q.ReportAgentHolding(ctx, store.ReportAgentHoldingParams{ProjectID: project.ID, Agent: agent.ID, MaxRows: containMax})
		if err != nil {
			return g, err
		}
		answers := agent.ResponsibleUserID != nil && *agent.ResponsibleUserID == u.ID
		for _, h := range rows {
			number := int(h.Number)
			n := strconv.Itoa(number)
			what := func(c context.Context) string { return textos.OrgBSoltarTarea.T(c, n, parte.Line(h.Title)) }
			add(vadmin.ContainStep{What: what(ctx), Record: record(what), Href: ref.Base() + "/issues/" + n},
				land || answers, textos.OrgBSueltaQuien.T(ctx),
				func(ctx context.Context) (string, error) {
					by := issues.Releaser{User: u.ID, Force: land, Person: true}
					err := s.issues.Release(ctx, convProject(ref), number, convActor(u), by, why)
					if errors.Is(err, issues.ErrNotHolder) || errors.Is(err, issues.ErrNotQueued) {
						return textos.OrgBYaNoLaTenia.T(ctx), nil
					}
					return "", err
				})
		}
	}

	if runs := s.TaskRuns(); runs != nil {
		for _, x := range p.Runs {
			run, err := runs.Get(ctx, project, x.ID)
			if err != nil {
				if accounts.KindOf(err) == accounts.KindNotFound {
					continue
				}
				return g, err
			}
			what := func(c context.Context) string { return textos.OrgBCancelarEjecucion.T(c, x.Task) }
			step := vadmin.ContainStep{What: what(ctx), Record: record(what), Href: ref.Base() + "/tareas/ejecuciones/" + x.ID.String()}
			if run.CancelAt.Valid {
				step.Note, step.Done = textos.OrgBCancelYaPedida.T(ctx), true
				g.Steps = append(g.Steps, step)
				continue
			}
			id := x.ID
			add(step, runs.MayCancel(ctx, project, actor, run), textos.OrgBCancelaQuien.T(ctx),
				func(ctx context.Context) (string, error) {
					return textos.OrgBCortaMaquina.T(ctx), runs.Cancel(ctx, project, actor, c.IP, id)
				})
		}
	}

	for _, x := range p.Notes {
		what := func(c context.Context) string { return textos.OrgBRetirarNota.T(c, x.Text) }
		step := vadmin.ContainStep{What: what(ctx), Record: record(what), Href: ref.Base() + "/notas-agentes"}
		if x.Pinned {
			step.Why = textos.OrgBNotaFijada.T(ctx)
			g.Steps = append(g.Steps, step)
			continue
		}
		id := x.ID
		add(step, member && land, textos.OrgBRetirarPide.T(ctx), func(ctx context.Context) (string, error) {
			err := s.issues.RetireSwarmNote(ctx, convProject(ref), id, issues.SwarmHand{User: u.ID}, why)
			if errors.Is(err, issues.ErrSwarmNoteRetired) || errors.Is(err, issues.ErrNoSwarmNote) {
				return textos.OrgBYaNoSeEntregaba.T(ctx), nil
			}
			return "", err
		})
	}

	for _, x := range p.Intents {
		what := func(c context.Context) string { return textos.OrgBQuitarAvisoTocar.T(c, x.Path) }
		add(vadmin.ContainStep{What: what(ctx), Record: record(what)}, x.User == u.ID || member && land,
			textos.OrgBQuitarAvisoPide.T(ctx, parte.Stamp(x.ExpiresAt)),
			func(ctx context.Context) (string, error) {
				return "", autoria.WithdrawIntent(ctx, s.pool, project.ID, x.User, x.Agent, x.Path)
			})
	}

	rows, err := s.q.ReportAgentProposals(ctx, store.ReportAgentProposalsParams{ProjectID: project.ID, Agent: agent.ID, MaxRows: containMax})
	if err != nil {
		return g, err
	}
	for _, x := range rows {
		number := int(x.Number)
		pr, err := s.props.Get(ctx, project, number)
		if err != nil {
			return g, err
		}
		n := strconv.Itoa(number)
		what := func(c context.Context) string { return textos.OrgBPasarBorrador.T(c, n, parte.Line(pr.Title)) }
		step := vadmin.ContainStep{What: what(ctx), Record: record(what), Href: ref.Base() + "/propuestas/" + n}
		if pr.Draft {
			step.Note, step.Done = textos.OrgBYaBorrador.T(ctx), true
			g.Steps = append(g.Steps, step)
			continue
		}
		may, no := s.canEditProp(ctx, ref, u, pr), textos.OrgBBorradorQuien.T(ctx)
		if may && pr.PendingApproval != "" {
			may, no = false, textos.OrgBEsperaZona.T(ctx)
		}
		add(step, may, no, func(ctx context.Context) (string, error) {
			return "", s.props.MarkDraft(ctx, project, u, number)
		})
	}

	// Lo que no se toca, dicho.
	for _, x := range p.Held {
		g.Steps = append(g.Steps, vadmin.ContainStep{What: textos.OrgBCambioRetenido.T(ctx, x.Ref, x.Title, x.State), Href: ref.Base() + "/enjambre",
			Why: textos.OrgBNoSeToca.T(ctx)})
	}
	for _, x := range p.Folders {
		g.Steps = append(g.Steps, vadmin.ContainStep{What: textos.OrgBCarpetaOcupada.T(ctx, x.Name, textos.OrgBArchivosSinEntrar.T(ctx, x.Drafts)),
			Why: textos.OrgBNoLiberaCarpetas.T(ctx)})
	}
	return g, nil
}

// containLanded apunta lo que ya entró y, a quien puede, cómo revertirlo. r lleva la organización del proyecto.
func (s *Server) containLanded(r *http.Request, vm *vadmin.ContainVM, u store.User, ref vbase.ProjectRef, p parte.AgentProject) {
	undone := map[uint64]uint64{}
	for _, x := range p.Reverted {
		undone[x.OfTx] = x.Tx
	}
	var txs []uint64
	for _, x := range p.Landed {
		l := vadmin.ContainLanded{Project: p.Name, Tx: x.Tx, Motive: x.Motive, At: x.At, Href: vbase.TxHref(ref.Base(), x.Tx)}
		if by := undone[x.Tx]; by != 0 {
			l.RevertedBy, l.RevertedHref = by, vbase.TxHref(ref.Base(), by)
		} else if l.RevertHref = s.revertHref(r, ref, &u, x.Tx); l.RevertHref != "" {
			txs = append(txs, x.Tx)
		}
		vm.Landed = append(vm.Landed, l)
	}
	if len(txs) > 1 {
		n := min(len(txs), revert.MaxBatch)
		vm.Together = append(vm.Together, vadmin.ContainTogether{Project: p.Name, Href: vrevision.RevertManyLink(ref.Base(), txs[:n]), Count: n, Left: len(txs) - n})
	}
	if more := p.Lands - len(p.Landed); more > 0 {
		vm.More = append(vm.More, vadmin.ContainMore{Project: p.Name, Href: ref.Base() + "/tronco", Count: more})
	}
}

func (s *Server) containRender(w http.ResponseWriter, r *http.Request, u store.User, vm vadmin.ContainVM, status int) {
	vm.Page = s.pageFor(w, r, u, textos.OrgBContenerA.T(r.Context(), vm.Agent), "", vbase.Crumb{Label: textos.OrgBAgenteMiga.T(r.Context(), vm.Agent)}, vbase.Crumb{Label: textos.OrgBInforme.T(r.Context()), Href: vm.Report}, vbase.Crumb{Label: textos.OrgBContener.T(r.Context())})
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, status, vadmin.ContainPage(vm))
}

func (s *Server) containView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if vm, _, good := s.containLoad(w, r, u, c, ""); good {
		s.containRender(w, r, u, vm, http.StatusOK)
	}
}

// containRun hace los pasos pendientes. Lo que se lee y lo que se hace salen de la misma lista.
func (s *Server) containRun(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	motive := formVal(r, "motivo")
	vm, agent, good := s.containLoad(w, r, u, c, motive)
	if !good {
		return
	}
	switch {
	case utf8.RuneCountInString(motive) > containReasonMax:
		vm.Alert = textos.OrgBMotivoLargo.T(r.Context(), strconv.Itoa(containReasonMax))
	case r.PostFormValue("confirmar") != "si":
		vm.Alert = textos.OrgBMarcaConfirmacion.T(r.Context())
	}
	if vm.Alert != "" {
		s.containRender(w, r, u, vm, http.StatusUnprocessableEntity)
		return
	}
	// Un navegador que se cierra a media contención no la deja a medias.
	ctx := context.WithoutCancel(r.Context())
	var did []string        // lo hecho, para la auditoría: un aviso de intención quitado no queda en otro sitio
	var touched []uuid.UUID // los proyectos donde se hizo algo, para agent.contained
	stopped := true         // el primer paso es la parada: sin ella no se suelta nada, volvería a tomarlo
	for i := range vm.Groups {
		for k := range vm.Groups[i].Steps {
			step := &vm.Groups[i].Steps[k]
			if step.Run == nil {
				if !step.Done {
					vm.NotDoneN++
				}
				continue
			}
			run := step.Run
			step.Run = nil
			if !stopped {
				step.Why = textos.OrgBPrimeroParar.T(r.Context())
				vm.NotDoneN++
				continue
			}
			note, err := run(ctx)
			if err != nil {
				step.Why = s.containWhy(r, err)
				vm.NotDoneN++
				stopped = i != 0
				continue
			}
			step.Done, step.Note = true, note
			vm.DoneN++
			if id := vm.Groups[i].ProjectV; id != uuid.Nil && !slices.Contains(touched, id) {
				touched = append(touched, id)
			}
			if len(did) < containAuditMax {
				did = append(did, step.Record)
			}
		}
	}
	vm.Ran = true
	s.audit.Log(ctx, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentContained, ResourceKind: "agent", ResourceID: agent.Handle, IP: c.IP,
		Detail: map[string]any{"motivo": motive, "hechas": vm.DoneN, "sin_hacer": vm.NotDoneN, "hecho": did}}.By(c.Actor))
	if vm.DoneN > 0 {
		s.bridge.AgentContained(ctx, agent.ID, u.ID, touched)
	}
	s.containRender(w, r, u, vm, http.StatusOK)
}

// containWhy es el porqué de un paso que falló, para la pantalla.
func (s *Server) containWhy(r *http.Request, err error) string {
	if proposals.IsUserError(err) || isUserFacing(err) {
		return idioma.Mensaje(r.Context(), err)
	}
	s.logErr(r, err)
	return textos.OrgBFalloNoSabemos.T(r.Context())
}
