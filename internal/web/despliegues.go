package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/deployments"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Entornos y despliegues (docs/diseno/despliegues.md): /{org}/{proj}/entornos y sus ajustes. Las reglas están en
// internal/deployments; aquí se pinta, se encaminan los formularios y se enganchan los avisos. Solo para quien pertenece al
// proyecto o a su organización, aunque el proyecto sea público.

func init() {
	// Se engancha aquí (como las demás piezas) para no tocar New ni routes en server.go.
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		s.wireDeployments()
		g.HandleFunc("GET /orgs/{org}/entornos", s.acct(s.orgEnvironments)) // despliegues_org.go
		s.routesDeployments(p)
	})
	vbase.AuditText(audit.EnvironmentSaved, textos.EntregaBAudGuardoEntorno)
	vbase.AuditText(audit.EnvironmentRemoved, textos.EntregaBAudQuitoEntorno)
	vbase.AuditText(audit.DeploymentApproved, textos.EntregaBAudDioVisto)
	vbase.AuditText(audit.DeploymentRejected, textos.EntregaBAudRechazo)
	vbase.AuditText(audit.DeploymentRequested, textos.EntregaBAudPidio)
	vbase.AuditText(audit.DeploymentStatus, textos.EntregaBAudEstado)
	vbase.AuditText(audit.DeploymentWaitSkipped, textos.EntregaBAudSaltoEspera)
	vbase.AuditText(audit.EnvironmentLocked, textos.EntregaBAudBloqueo)
	vbase.AuditText(audit.EnvironmentUnlocked, textos.EntregaBAudDesbloqueo)
}

// wireDeployments crea el servicio y lo engancha a los webhooks, los avisos y la API.
func (s *Server) wireDeployments() {
	s.deploys = deployments.New(s.q, s.pool, s.authz, s.audit)
	s.deploys.OnEvent = func(ctx context.Context, p store.Project, d deployments.Deployment, action string, who deployments.Who) {
		ctx = context.WithoutCancel(ctx)
		s.bridge.DeploymentChanged(ctx, p, d, action, who.Actor.Handle, who.Actor.ID)
		s.deploymentNotice(ctx, p, d, action, who)
		s.fixShippedNotice(ctx, p, d, who) // despliegues_arreglos.go
	}
	s.deploys.OnLock = func(ctx context.Context, p store.Project, environment string, locked bool, reason string, who deployments.Who) {
		s.bridge.EnvironmentLockChanged(context.WithoutCancel(ctx), p, environment, locked, reason, who)
	}
	s.deploys.Verified = func(ctx context.Context, p store.Project) (uint64, error) {
		st, err := s.loadStatus(ctx, p)
		return max(st.Green, st.GreenFull), err
	}
	s.deploys.ByVerifier = s.byVerifier
	s.deploys.Frozen = s.deployFreeze
	s.api.SetDeployments(api.DeploymentTools{
		Deployments: s.deploys,
		Tip: func(ctx context.Context, p store.Project) (uint64, error) {
			st, err := s.loadStatus(ctx, p)
			return st.Tip, err
		},
		Refresh: s.refreshInline,
	})
}

func (s *Server) routesDeployments(p *http.ServeMux) {
	const b = "/{org}/{proj}"
	p.HandleFunc("GET "+b+"/entornos", s.project(s.envOverview))
	p.HandleFunc("GET "+b+"/entornos/aprobaciones.csv", s.project(s.envDecisionsCSV)) // un nombre de entorno no lleva punto
	p.HandleFunc("GET "+b+"/entornos/{name}", s.project(s.envPage))
	p.HandleFunc("GET "+b+"/entornos/{name}/subida", s.project(s.envShip))
	p.HandleFunc("POST "+b+"/entornos/{name}/desplegar", s.project(s.writer(authz.ProjectDeploy, s.envDeploy)))
	p.HandleFunc("POST "+b+"/entornos/{name}/volver", s.project(s.writer(authz.ProjectDeploy, s.envRollback)))
	p.HandleFunc("POST "+b+"/entornos/{name}/bloquear", s.project(s.writer(authz.ProjectDeploy, s.envLock)))
	// Desbloquear lo puede además quien ajusta el proyecto, aunque no despliegue.
	p.HandleFunc("POST "+b+"/entornos/{name}/desbloquear", s.project(s.writer(authz.ProjectRead, s.envUnlock)))
	p.HandleFunc("GET "+b+"/despliegues/{id}", s.project(s.deploymentPage)) // despliegues_detalle.go
	p.HandleFunc("POST "+b+"/despliegues/{id}/estado", s.project(s.writer(authz.ProjectDeploy, s.deploymentState)))
	// Cancelar lo puede además quien ajusta el proyecto, aunque no despliegue.
	p.HandleFunc("POST "+b+"/despliegues/{id}/cancelar", s.project(s.writer(authz.ProjectRead, s.deploymentCancel)))
	p.HandleFunc("POST "+b+"/despliegues/{id}/decidir", s.project(s.writer(authz.ProjectApprove, s.deploymentDecide)))
	p.HandleFunc("POST "+b+"/despliegues/{id}/saltar", s.project(s.writer(authz.ProjectSettings, s.deploymentSkip)))
	p.HandleFunc("GET "+b+"/ajustes/entornos", s.project(s.envSettings))
	p.HandleFunc("POST "+b+"/ajustes/entornos", s.project(s.writer(authz.ProjectSettings, s.envSave)))
	p.HandleFunc("POST "+b+"/ajustes/entornos/{name}/quitar", s.project(s.writer(authz.ProjectSettings, s.envRemove)))
}

// deployFreeze es la congelación de todo el proyecto o del tronco principal que rige ahora y acaba más tarde.
func (s *Server) deployFreeze(ctx context.Context, p store.Project) (reason string, until time.Time, err error) {
	if s.freeze == nil {
		return "", time.Time{}, nil
	}
	list, err := s.freeze.List(ctx, p.ID)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now()
	for _, w := range list {
		if w.Active(now) && (w.Trunk == "" || w.Trunk == congelacion.Principal) && w.Ends.After(until) {
			reason, until = w.Reason, w.Ends
		}
	}
	return reason, until, nil
}

// TickDeployments es la pasada periódica de los despliegues (internal/jobs): avisa de los que ya pueden empezar.
func (s *Server) TickDeployments(ctx context.Context) error {
	if s.deploys == nil {
		return nil
	}
	return s.deploys.Tick(ctx)
}

// ---------- avisos ----------

// deploymentNotice avisa en la bandeja: lo que espera visto bueno o una vuelta atrás, a quien lo resuelve; el resultado de un
// visto bueno o un fallo, a quien lo pidió (y a quien responde de él). El texto lleva nombres de usuario, el entorno y el @N.
func (s *Server) deploymentNotice(ctx context.Context, p store.Project, d deployments.Deployment, action string, who deployments.Who) {
	if s.vivo.hub == nil {
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.Warn("despliegues: sin organización para el aviso", "error", err)
		return
	}
	subject := "despliegue " + d.ID.String()
	// El aviso se guarda ya escrito: title y body lo escriben en el idioma de quienes lo leen (taskLang).
	var title, body func(context.Context) string
	at := func(in context.Context) string { return textos.EntregaBAvEn.T(in, d.Tx, d.Environment) }
	said := func(x idioma.Con1[string]) func(context.Context) string {
		return func(in context.Context) string { return x.T(in, at(in)) }
	}
	ev := notify.Event{Project: p, Kind: notify.KindDeployment, Tx: d.Tx, Actor: who.Actor.Handle, Subject: subject,
		Href: "/" + org.Slug + "/" + p.Slug + "/entornos/" + d.Environment, Key: "despliegue:" + d.ID.String() + ":" + d.State}
	rollback := action == deployments.ActionAuthorized && d.Rollback && d.DecidedAt.IsZero()
	if d.Released {
		ev.Key += ":listo"
	}
	if action == deployments.ActionApproval {
		return // sigue esperando: el aviso de «espera visto bueno» no se quita
	}
	if action == deployments.ActionReminder {
		ev.Key += ":recordatorio:" + time.Now().UTC().Format("2006-01-02")
	}
	if action != deployments.ActionRequested && action != deployments.ActionReminder && !rollback {
		s.vivo.hub.Resolve(ctx, p, notify.KindDeployment, subject) // ya no espera a nadie
	}
	switch {
	case action == deployments.ActionRequested || action == deployments.ActionReminder:
		title = said(textos.EntregaBAvEspera)
		if action == deployments.ActionReminder {
			title = said(textos.EntregaBAvSigue)
		}
		var retired uint64 // lo puesto ahora, si aprobar retira cambios
		body = func(in context.Context) string {
			out := textos.EntregaBAvLoPidio.T(in, d.RequestedBy)
			if d.Rollback && d.Automatic() {
				out = textos.EntregaBNotaGuardada(in, d.Note)
			}
			if d.Required > 1 {
				out += " " + textos.EntregaBAvLleva.T(in, d.Approvals, d.Required)
			}
			if retired > 0 {
				out += " " + textos.EntregaBAvRetira.T(in, retired)
			}
			return out
		}
		ev.Except = append(d.Responsible(), d.ApprovedBy()...) // no pueden aprobar lo suyo, ni dos veces
		// Con personas elegidas en el entorno, el aviso es solo para ellas.
		chosen, err := s.deploys.Approvers(ctx, p, d.Environment)
		if err != nil {
			slog.Warn("despliegues: no se pudo ver quién aprueba", "entorno", d.Environment, "error", err)
		}
		excluded, err := s.deploys.ExcludesAuthors(ctx, p, d)
		if err != nil {
			slog.Warn("despliegues: no se pudo ver quién no aprueba", "entorno", d.Environment, "error", err)
		}
		if excluded { // tampoco quienes escribieron lo que entra
			people := chosen
			if len(people) == 0 {
				if people, err = s.vivo.hub.Approvers(ctx, p); err != nil {
					slog.Warn("despliegues: no se pudo ver quién aprueba", "entorno", d.Environment, "error", err)
				}
			}
			authors, err := s.deploys.Authors(ctx, p, d, people)
			if err != nil {
				slog.Warn("despliegues: no se pudo ver quién escribió lo que entra", "entorno", d.Environment, "error", err)
			}
			ev.Except = append(ev.Except, authors...)
		}
		for _, id := range chosen {
			if slices.Contains(ev.Except, id) {
				continue
			}
			u, err := s.q.GetUser(ctx, id)
			if err == nil && s.deploys.CanView(ctx, authz.ActorOf(u), p) { // puede haber dejado el proyecto
				ev.Targets = append(ev.Targets, id)
			}
		}
		if len(chosen) > 0 && len(ev.Targets) == 0 {
			return
		}
		if back, err := s.deploys.Retreat(ctx, p, d); err == nil && back != nil {
			retired = back.CurrentTx
		}
	case rollback:
		title = said(textos.EntregaBVolverA)
		body = func(in context.Context) string { return textos.EntregaBAvLoPidioGuion.T(in, d.RequestedBy) }
		if d.Automatic() { // con su porqué: atras.go
			title = said(textos.EntregaBAvAtrasAuto)
			body = func(in context.Context) string { return textos.EntregaBNotaGuardada(in, d.Note) }
		}
		ev.Except = []uuid.UUID{who.Actor.ID}
		if env, err := s.deploys.Environment(ctx, p, d.Environment); err == nil && env.PeopleOnly {
			chosen, err := s.deploys.DeployerIDs(ctx, env)
			if err != nil {
				slog.Warn("despliegues: no se pudo ver quién despliega", "entorno", d.Environment, "error", err)
			}
			for _, id := range chosen {
				if id == who.Actor.ID {
					continue
				}
				// Puede seguir elegido y haber dejado el proyecto: en uno público le llegaría igual.
				u, err := s.q.GetUser(ctx, id)
				if err == nil && s.deploys.CanView(ctx, authz.ActorOf(u), p) {
					ev.Targets = append(ev.Targets, id)
				}
			}
			if len(ev.Targets) == 0 {
				return
			}
		}
	default:
		switch {
		case action == deployments.ActionRejected:
			title = said(textos.EntregaBAvSinVisto)
			body = func(in context.Context) string { return textos.EntregaBAvRechazo.T(in, who.Actor.Handle) }
		case action == deployments.ActionReady:
			title = said(textos.EntregaBAvYaSePuede)
			body = textos.EntregaBAvTerminoEspera.T
			if d.SkippedBy != "" {
				body = func(in context.Context) string { return textos.EntregaBSaltoEspera.T(in, d.SkippedBy) }
			}
		case action == deployments.ActionAuthorized && !d.DecidedAt.IsZero():
			title = said(textos.EntregaBAvVistoPara)
			body = func(in context.Context) string {
				out := textos.EntregaBAvLoDio.T(in, who.Actor.Handle)
				if d.Waiting {
					out += " " + textos.EntregaBAvTodaviaEspera.T(in)
				}
				return out
			}
		case d.State == deployments.StateCancelled && d.OutcomeNote != "":
			title = said(textos.EntregaBAvCancelado)
			body = func(in context.Context) string { return textos.EntregaBNotaGuardada(in, d.OutcomeNote) }
		case d.State == deployments.StateFailed:
			title = said(textos.EntregaBAvFallo)
			body = func(in context.Context) string { return textos.EntregaBAvLoApunto.T(in, who.Actor.Handle) }
		default:
			return
		}
		ev.Subject = subject + " resultado"
		for _, id := range d.Responsible() {
			if id == who.Actor.ID {
				continue
			}
			u, err := s.q.GetUser(ctx, id)
			if err == nil && s.deploys.CanView(ctx, authz.ActorOf(u), p) { // puede haber dejado el proyecto
				ev.Targets = append(ev.Targets, id)
			}
		}
		if len(ev.Targets) == 0 {
			return
		}
	}
	readers := ev.Targets
	if len(readers) == 0 { // lo reparte la política: quienes aprueban
		if readers, err = s.vivo.hub.Approvers(ctx, p); err != nil {
			slog.Warn("despliegues: no se pudo ver quién aprueba", "entorno", d.Environment, "error", err)
		}
	}
	in := s.taskLang(ctx, readers)
	ev.Title, ev.Body = title(in), body(in)
	if _, err := s.vivo.hub.Publish(ctx, ev); err != nil {
		slog.Warn("despliegues: no se pudo avisar", "entorno", d.Environment, "error", err)
	}
}

// ---------- lo que se pinta ----------

func (s *Server) depWho(r *http.Request, u *store.User) deployments.Who {
	return deployments.Who{Actor: actorOf(u), IP: clientIP(r)}
}

// depTip es la punta del tronco con el índice al día; si jig no responde, hasta donde llegó el índice.
func (s *Server) depTip(ctx context.Context, p store.Project, pg vbase.Page) uint64 {
	if pg.Status != nil {
		s.refreshInline(ctx, p, pg.Status.Tip)
		return pg.Status.Tip
	}
	state, err := s.q.GetIndexState(ctx, p.ID)
	if err != nil {
		return 0
	}
	return uint64(state.IndexedTip)
}

func (s *Server) envCards(ctx context.Context, p store.Project, who deployments.Who, list []deployments.EnvStatus) []vcodigo.EnvCard {
	envs := make([]deployments.Environment, len(list))
	for i, st := range list {
		envs[i] = st.Environment
	}
	can := s.deploys.Deploys(ctx, p, envs, who)
	configure := s.deploys.CanConfigure(ctx, who.Actor, p)
	out := make([]vcodigo.EnvCard, 0, len(list))
	for _, st := range list {
		c := vcodigo.EnvCard{S: st, Can: can[st.Name]}
		c.Unlock = st.Locked() && s.deploys.MayUnlock(ctx, p, who, st.Environment)
		for _, d := range st.Open {
			row := vcodigo.DeployRow{D: d, Cancel: !p.ArchivedAt.Valid && (c.Can || configure)}
			if d.State == deployments.StateRequested {
				row.Approve = s.deploys.MayApprove(ctx, p, who, d) == nil
				var err error
				if !row.Approve {
					if row.NoApprover, err = s.deploys.NoApproverIn(ctx, p, d); err != nil {
						slog.WarnContext(ctx, "despliegues: no se pudo ver si queda quien apruebe", "despliegue", d.ID, "error", err)
					}
				}
				if row.Retreat, err = s.deploys.Retreat(ctx, p, d); err != nil {
					// Sin saber qué retira no se ofrece aprobar.
					slog.WarnContext(ctx, "despliegues: no se pudo ver qué retira", "despliegue", d.ID, "error", err)
					row.Approve = false
				}
			} else {
				row.Run = c.Can
			}
			h, err := s.deploys.Holding(ctx, p, st.Environment, d)
			if err != nil {
				slog.WarnContext(ctx, "despliegues: no se pudo ver si espera", "despliegue", d.ID, "error", err)
			}
			if row.Hold = h; h != nil {
				row.Skip = configure && who.Actor.IsHuman() && !st.Locked()
				if d.State == deployments.StateAuthorized {
					row.Run = false // empezar o darlo por bueno se negaría
				}
			}
			c.Open = append(c.Open, row)
		}
		out = append(out, c)
	}
	return out
}

func (s *Server) depHistory(ctx context.Context, r *http.Request, p store.Project, env *uuid.UUID, path string) (vcodigo.DeployHistory, error) {
	h := vcodigo.DeployHistory{Path: path}
	var before *uuid.UUID
	if raw := r.URL.Query().Get("antes"); raw != "" {
		if id, err := uuid.Parse(raw); err == nil {
			before, h.Later = &id, true
		}
	}
	rows, next, err := s.deploys.History(ctx, p, env, before, deployments.PageSize)
	if err != nil {
		var e *deployments.Error
		if before == nil || !errors.As(err, &e) {
			return h, err
		}
		h.Later = false // un punto que ya no existe: se enseña el principio
		rows, next, err = s.deploys.History(ctx, p, env, nil, deployments.PageSize)
		if err != nil {
			return h, err
		}
	}
	h.Rows = rows
	if next != nil {
		h.Next = next.String()
	}
	return h, nil
}

func (s *Server) depBroken(w http.ResponseWriter, r *http.Request, err error) {
	s.logErr(r, err)
	s.fail(w, r, http.StatusInternalServerError, textos.EntregaBNoLeimos.T(r.Context()), textos.EntregaBFalloBase.T(r.Context()))
}

func (s *Server) envOverview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	pg, err := s.dbPage(ctx, ref, u, "entornos", textos.BarraEntornos.T(ctx), vbase.Crumb{Label: textos.BarraEntornos.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	who := s.depWho(r, u)
	vm := vcodigo.EnvOverviewVM{Page: pg, Base: ref.Base(), Member: s.deploys.CanView(ctx, who.Actor, p)}
	if !vm.Member {
		s.render(w, r, http.StatusOK, vcodigo.EnvOverviewView(vm))
		return
	}
	if s.authz.Can(ctx, who.Actor, authz.OrgRead, authz.OrgRes(p.OrgID)) {
		org, _, _ := strings.Cut(strings.TrimPrefix(ref.Base(), "/"), "/")
		vm.OrgHref = "/orgs/" + org + "/entornos"
	}
	vm.Configure = s.deploys.CanConfigure(ctx, who.Actor, p)
	vm.Tip = s.depTip(ctx, p, vm.Page)
	list, err := s.deploys.Overview(ctx, p, vm.Tip)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	vm.Envs = s.envCards(ctx, p, who, list)
	vm.Guarded = slices.ContainsFunc(list, func(e deployments.EnvStatus) bool { return e.Protected() || e.Locked() })
	if vm.History, err = s.depHistory(ctx, r, p, nil, ref.Base()+"/entornos"); err != nil {
		s.depBroken(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.EnvOverviewView(vm))
}

func (s *Server) envPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	who := s.depWho(r, u)
	name := r.PathValue("name")
	if !s.deploys.CanView(ctx, who.Actor, p) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "entornos", name, vbase.Crumb{Label: textos.BarraEntornos.T(ctx), Href: ref.Base() + "/entornos"}, vbase.Crumb{Label: name})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm := vcodigo.EnvPageVM{Page: pg, Base: ref.Base()}
	vm.Tip = s.depTip(ctx, p, vm.Page)
	list, err := s.deploys.Overview(ctx, p, vm.Tip)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	i := slices.IndexFunc(list, func(e deployments.EnvStatus) bool { return e.Name == name })
	if i < 0 {
		s.notFound(w, r)
		return
	}
	vm.E = s.envCards(ctx, p, who, list[i:i+1])[0]
	if vm.E.S.PublicBadge {
		vm.Badge = envBadgeMarkdown(s.cfg.BaseURL, ref.Base(), vm.E.S.Name)
	}
	var from uint64
	if vm.E.S.Current != nil {
		from = vm.E.S.Current.Tx
	}
	if vm.Missing, vm.MissingTotal, err = s.deploys.Changes(ctx, p, from, vm.Tip); err != nil {
		s.depBroken(w, r, err)
		return
	}
	if vm.E.S.BehindPrev > 0 {
		if vm.FromPrev, vm.FromPrevTotal, err = s.deploys.Changes(ctx, p, from, vm.E.S.PreviousTx); err != nil {
			s.depBroken(w, r, err)
			return
		}
	}
	id := vm.E.S.ID
	if vm.Stats, err = s.deploys.Stats(ctx, p, vm.E.S.Environment, deployments.StatsDays); err != nil {
		s.depBroken(w, r, err)
		return
	}
	if vm.History, err = s.depHistory(ctx, r, p, &id, ref.Base()+"/entornos/"+name); err != nil {
		s.depBroken(w, r, err)
		return
	}
	if vm.Status != nil {
		vm.Green = max(vm.Status.Green, vm.Status.GreenFull)
	}
	switch {
	case vm.E.S.RequiresPrevious && vm.E.S.PreviousTx > 0:
		vm.FormTx = strconv.FormatUint(vm.E.S.PreviousTx, 10)
	case vm.E.S.VerifiedOnly && vm.Green > 0:
		vm.FormTx = strconv.FormatUint(vm.Green, 10)
	case vm.Tip > 0 && !vm.E.S.VerifiedOnly:
		vm.FormTx = strconv.FormatUint(vm.Tip, 10)
	}
	s.render(w, r, http.StatusOK, vcodigo.EnvPageView(vm))
}

// envDecisionsCSV descarga el historial de decisiones sobre despliegues.
func (s *Server) envDecisionsCSV(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	if !s.deploys.CanView(ctx, s.depWho(r, u).Actor, p) {
		s.notFound(w, r)
		return
	}
	list, _, err := s.deploys.Decisions(ctx, p, nil, 0, deployments.MaxExport)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="aprobaciones-de-despliegue.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_ = deployments.WriteDecisionsCSV(w, list)
}

// ---------- a la vista fuera de Entornos ----------

// homeEnvs son los entornos para la portada; nil para quien no ve los despliegues. Un fallo aquí no tumba la portada.
func (s *Server) homeEnvs(ctx context.Context, ref vbase.ProjectRef, u *store.User, st vbase.Status) []vbase.HomeEnv {
	if s.deploys == nil || u == nil || !s.deploys.CanView(ctx, actorOf(u), ref.Project) {
		return nil
	}
	list, err := s.deploys.Overview(ctx, ref.Project, st.Tip)
	if err != nil {
		slog.WarnContext(ctx, "despliegues: no se pudo leer para la portada", "error", err)
		return nil
	}
	out := make([]vbase.HomeEnv, 0, len(list))
	for _, e := range list {
		h := vbase.HomeEnv{Name: e.Name, Behind: e.Behind, Failed: e.Failed != nil}
		if e.Current != nil {
			h.Tx, h.At = e.Current.Tx, e.Current.FinishedAt
		}
		out = append(out, h)
	}
	return out
}

// envChips pone junto a su @N, en el Tronco, los entornos que están exactamente ahí. Solo para quien ve los despliegues.
func (s *Server) envChips(ctx context.Context, ref vbase.ProjectRef, u *store.User, marks map[uint64][]ui.MarkerChip) {
	if s.deploys == nil || u == nil || !s.deploys.CanView(ctx, actorOf(u), ref.Project) {
		return
	}
	at, err := s.deploys.At(ctx, ref.Project)
	if err != nil {
		slog.WarnContext(ctx, "despliegues: no se pudo leer para el tronco", "error", err)
		return
	}
	for tx, names := range at {
		for _, name := range names {
			marks[tx] = append(marks[tx], ui.MarkerChip{Name: name, Kind: "entorno"})
		}
	}
}

// ---------- formularios ----------

// depDone vuelve a la página con el resultado. Un fallo va como aviso de peligro: con htmx la página (y lo escrito) se queda.
func (s *Server) depDone(w http.ResponseWriter, r *http.Request, to string, err error, ok string) {
	kind, msg := "ok", ok
	if err != nil {
		var e *deployments.Error
		if errors.As(err, &e) {
			kind, msg = "peligro", textos.EntregaAMensaje(r.Context(), err)
			if msg == err.Error() {
				msg = e.Msg
			}
		} else {
			s.logErr(r, err)
			kind, msg = "peligro", textos.EntregaBFalloNuestroLista.T(r.Context())
		}
	}
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// depStateSaid es un estado de despliegue dentro de una frase; el que no se conoce, como llega.
func depStateSaid(ctx context.Context, state string) string {
	if t, ok := depStates[state]; ok {
		return strings.ToLower(t.T(ctx))
	}
	return strings.ReplaceAll(state, "_", " ")
}

var depStates = map[string]idioma.Texto{deployments.StateRequested: textos.EntregaBEstadoPedido, deployments.StateAuthorized: textos.EntregaBAutorizado,
	deployments.StateRunning: textos.EntregaBEnCurso, deployments.StateOK: textos.EntregaBCorrecto, deployments.StateFailed: textos.EntregaBFallido,
	deployments.StateRejected: textos.EntregaBRechazado, deployments.StateCancelled: textos.EntregaBCancelado}

// envBack es la página desde la que se envió el formulario, si es de los entornos de este proyecto.
func envBack(r *http.Request, ref vbase.ProjectRef) string {
	all := ref.Base() + "/entornos"
	if v := r.FormValue("volver"); v == all || strings.HasPrefix(v, all+"/") && !strings.ContainsAny(v, "\r\n?#\\") {
		return v
	}
	return all
}

func (s *Server) envDeploy(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	to := ref.Base() + "/entornos/" + r.PathValue("name")
	raw := strings.TrimSpace(r.FormValue("cambio"))
	tx, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 64)
	// Lo que no es un número puede ser la etiqueta de una versión publicada.
	if err != nil && raw != "" && !strings.HasPrefix(raw, "@") && s.rels != nil {
		tag := raw
		if strings.EqualFold(raw, "latest") { // la última publicada que no es preliminar, como en la API
			last, lerr := s.rels.Latest(ctx, ref.Project.ID)
			if lerr == nil && last == nil {
				s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindInvalid, Msg: textos.EntregaBSinVersionEstable.T(r.Context())}, "")
				return
			}
			if lerr == nil {
				tag = last.Tag
			}
		}
		rel, gerr := s.rels.Get(ctx, ref.Project.ID, tag)
		if gerr == nil {
			tx, err = rel.DeployTx()
			if err != nil {
				s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindInvalid, Msg: textos.EntregaBVersionNoDespliega.T(r.Context())}, "")
				return
			}
		}
	}
	if err != nil || tx == 0 {
		s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindInvalid, Msg: textos.EntregaBEscribeTx.T(r.Context())}, "")
		return
	}
	s.landExists(ctx, ref, tx) // un @N recién entrado se indexa antes de apuntarlo
	d, err := s.deploys.Request(ctx, ref.Project, s.depWho(r, &u), deployments.Request{Environment: r.PathValue("name"), Tx: tx, LogURL: r.FormValue("registro"), Note: r.FormValue("nota")})
	msg := textos.EntregaBApuntado.T(ctx)
	if d.Waiting {
		msg = textos.EntregaBApuntadoEspera.T(ctx)
	}
	if d.State == deployments.StateRequested {
		msg = textos.EntregaBPedidoEspera.T(ctx)
	}
	s.depDone(w, r, to, err, msg)
}

func (s *Server) envRollback(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	d, err := s.deploys.Rollback(r.Context(), ref.Project, s.depWho(r, &u), r.PathValue("name"))
	msg := textos.EntregaBPedidaVuelta.T(r.Context(), d.Tx)
	if d.State == deployments.StateRequested {
		msg = textos.EntregaBPedidaVueltaVisto.T(r.Context(), d.Tx)
	}
	s.depDone(w, r, envBack(r, ref), err, msg)
}

// deploymentID es el identificador de la ruta; si no vale, ya respondió.
func (s *Server) deploymentID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) deploymentState(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	to := r.FormValue("estado")
	_, err := s.deploys.SetState(r.Context(), ref.Project, s.depWho(r, &u), id, to, "", "")
	s.depDone(w, r, envBack(r, ref), err, textos.EntregaBMarcadoComo.T(r.Context(), depStateSaid(r.Context(), to)))
}

func (s *Server) deploymentCancel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	_, err := s.deploys.SetState(r.Context(), ref.Project, s.depWho(r, &u), id, deployments.StateCancelled, "", "")
	s.depDone(w, r, envBack(r, ref), err, textos.EntregaBCanceladoOk.T(r.Context()))
}

func (s *Server) deploymentDecide(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	var approve bool
	switch r.FormValue("que") {
	case "aprobar":
		approve = true
	case "rechazar":
	default:
		s.depDone(w, r, envBack(r, ref), &deployments.Error{Kind: deployments.KindInvalid, Msg: textos.EntregaBEligeDecision.T(r.Context())}, "")
		return
	}
	seen, _ := strconv.ParseUint(r.FormValue("retira"), 10, 64) // solo lo manda el formulario que enseñó lo que se retira
	done, err := s.deploys.Decide(r.Context(), ref.Project, s.depWho(r, &u), id, approve, r.FormValue("nota"), seen)
	msg := textos.EntregaBRechazadoOk.T(r.Context())
	if approve {
		msg = textos.EntregaBVistoDado.T(r.Context())
		if done.State == deployments.StateRequested {
			msg = textos.EntregaBVistoVan.T(r.Context(), done.Approvals, done.Required)
		}
	}
	s.depDone(w, r, envBack(r, ref), err, msg)
}

func (s *Server) deploymentSkip(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	_, err := s.deploys.Skip(r.Context(), ref.Project, s.depWho(r, &u), id, r.FormValue("motivo"))
	s.depDone(w, r, envBack(r, ref), err, textos.EntregaBEsperaSaltada.T(r.Context()))
}

// ---------- ajustes ----------

func (s *Server) envSettings(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "entornos", textos.BarraEntornos.T(r.Context()))
	if !ok {
		return
	}
	envs, err := s.deploys.Environments(r.Context(), ref.Project)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.EnvSettingsView(vcodigo.EnvSettingsVM{ProjectSettingsVM: base, Envs: envs}))
}

func (s *Server) envSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	to := ref.Base() + "/ajustes/entornos"
	position := 0
	if raw := strings.TrimSpace(r.FormValue("orden")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindInvalid, Msg: textos.EntregaBOrden.T(r.Context())}, "")
			return
		}
		position = n
	}
	in := deployments.EnvironmentInput{Name: r.FormValue("nombre"), URL: r.FormValue("direccion"), Position: position,
		PeopleOnly: r.FormValue("quien") == "elegidas", NeedsApproval: r.FormValue("aprobacion") == "1", VerifiedOnly: r.FormValue("verificados") == "1",
		Deployers:      strings.FieldsFunc(r.FormValue("personas"), func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\r' || c == '\t' }),
		RespectsFreeze: r.FormValue("congelacion") == "1", WindowZone: r.FormValue("zona"), WindowFrom: r.FormValue("desde"), WindowTo: r.FormValue("hasta")}
	in.OneAtATime = r.FormValue("uno") == "1"
	in.RequiresPrevious, in.ReleasedOnly = r.FormValue("anterior") == "1", r.FormValue("versiones") == "1"
	in.AutoRequest = r.FormValue("solo")
	in.AutoRollback = r.FormValue("atras-sola") == "1"
	in.PublicBadge = r.FormValue("insignia") == "1"
	in.AuthorsExcluded = r.FormValue("autores") == "1"
	vars, err := deployments.ParseVariables(r.FormValue("variables"))
	if err != nil {
		s.depDone(w, r, to, err, "")
		return
	}
	in.Variables = vars
	in.Approvers = strings.FieldsFunc(r.FormValue("aprueban"), func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\r' || c == '\t' })
	for field, dst := range map[string]*int{"espera": &in.WaitMinutes, "en-anterior": &in.PreviousMinutes, "vistos": &in.ApprovalsRequired, "caduca": &in.ExpireHours, "limite": &in.RunTimeoutMinutes} {
		if raw := strings.TrimSpace(r.FormValue(field)); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindInvalid, Msg: textos.EntregaBSonEnteros.T(r.Context())}, "")
				return
			}
			*dst = n
		}
	}
	for _, v := range r.Form["dia"] { // FormValue ya leyó el formulario
		if n, err := strconv.Atoi(v); err == nil {
			in.WindowDays = append(in.WindowDays, time.Weekday(n))
		}
	}
	who := s.depWho(r, &u)
	// «Crear» no pisa uno que ya existe con ese nombre.
	if r.FormValue("nuevo") == "1" {
		if _, err := s.deploys.Environment(r.Context(), ref.Project, in.Name); err == nil {
			s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindConflict, Msg: textos.EntregaBYaHayEntorno.T(r.Context())}, "")
			return
		}
	}
	env, created, err := s.deploys.SaveEnvironment(r.Context(), ref.Project, who, in)
	msg := textos.EntregaBGuardado.T(r.Context(), env.Name)
	if created {
		msg = textos.EntregaBCreado.T(r.Context(), env.Name)
	}
	s.depDone(w, r, to, err, msg)
}

func (s *Server) envRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	name := r.PathValue("name")
	err := s.deploys.RemoveEnvironment(r.Context(), ref.Project, s.depWho(r, &u), name)
	s.depDone(w, r, ref.Base()+"/ajustes/entornos", err, textos.EntregaBQuitado.T(r.Context(), name))
}
