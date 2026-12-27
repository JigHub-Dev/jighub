package web

// Los avisos de las tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md, «Avisos»): lo que espera aprobación, a quien puede
// aprobarlo; lo decidido, a quien lo pidió; y los fallos, a quien la lanzó. internal/tasks dice cuándo; aquí, a quién y con qué texto.

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
)

func (s *Server) wireTaskNotices(runs *tasks.Runs) {
	runs.OnHold = s.taskHeld
	runs.OnDecision = s.taskDecided
	runs.OnEnd = s.taskEnded
}

// otherCtx es ctx para preguntar por los permisos de una cuenta que no hace la petición.
func otherCtx(ctx context.Context) context.Context {
	return authz.WithoutOrigin(authz.WithSession(ctx, nil))
}

// taskAdmins son las personas que pueden aprobar una tarea: las que administran el proyecto.
func (s *Server) taskAdmins(ctx context.Context, p store.Project) []uuid.UUID {
	members, err := s.vivo.hub.Members(ctx, p)
	if err != nil {
		slog.Warn("tareas: no se pudo saber quién administra", "proyecto", p.Slug, "error", err)
		return nil
	}
	var out []uuid.UUID
	for _, id := range members {
		u, err := s.q.GetUser(ctx, id)
		if err == nil && !u.DisabledAt.Valid && s.taskSecrets.CanAdmin(otherCtx(ctx), authz.ActorOf(u), p) {
			out = append(out, id)
		}
	}
	return out
}

// taskRecipients es a quién contarle algo de una cuenta: a ella o, si es un agente, a quien responde por él (una organización:
// quien administra). Las ejecuciones son de miembros: quien dejó de serlo no recibe nada.
func (s *Server) taskRecipients(ctx context.Context, p store.Project, id uuid.UUID) []uuid.UUID {
	u, err := s.q.GetUser(ctx, id)
	if err != nil {
		return nil
	}
	if u.Kind == "agent" {
		if u.ResponsibleUserID == nil {
			return s.taskAdmins(ctx, p)
		}
		if u, err = s.q.GetUser(ctx, *u.ResponsibleUserID); err != nil {
			return nil
		}
	}
	if u.DisabledAt.Valid || !s.authz.Member(otherCtx(ctx), authz.ActorOf(u), authz.ProjectRes(p)) {
		return nil
	}
	return []uuid.UUID{u.ID}
}

// projectPath es «/organización/proyecto»; vacío si no se pudo leer (y no se avisa: el enlace no llevaría a ningún sitio).
func (s *Server) projectPath(ctx context.Context, p store.Project) string {
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.Warn("tareas: sin organización para el aviso", "proyecto", p.Slug, "error", err)
		return ""
	}
	return "/" + org.Slug + "/" + p.Slug
}

func (s *Server) publishTask(ctx context.Context, ev notify.Event) {
	if _, err := s.vivo.hub.Publish(ctx, ev); err != nil {
		slog.Warn("tareas: no se pudo avisar", "proyecto", ev.Project.Slug, "asunto", ev.Subject, "error", err)
	}
}

// taskLang es ctx con el idioma en que escribir un aviso que leen targets: el de todos si coinciden; si no, el de omisión. El
// aviso se guarda ya escrito y es el mismo para todos.
func (s *Server) taskLang(ctx context.Context, targets []uuid.UUID) context.Context {
	var shared idioma.Lengua
	for _, id := range targets {
		u, err := s.q.GetUser(ctx, id)
		if err != nil {
			continue
		}
		l := idioma.Actual(idioma.Con(ctx, u.Language))
		if shared == "" {
			shared = l
		} else if shared != l {
			return idioma.Con(ctx, "")
		}
	}
	return idioma.Con(ctx, string(shared))
}

func holdSubject(task string) string { return tasks.HoldSubject(task) }

// taskHeld avisa a quien administra, una vez por definición y por código aprobado: los cambios que sigan entrando mientras
// nadie decide no vuelven a avisar.
func (s *Server) taskHeld(ctx context.Context, p store.Project, d tasks.Definition, h tasks.Hold, asker *uuid.UUID) {
	if s.vivo.hub == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	key := "tarea-espera:" + p.ID.String() + ":" + d.Name + ":" + d.Fingerprint() + ":" + strconv.FormatUint(h.Since, 10)
	// El reloj pasa por aquí en cada vuelta mientras espera: lo ya contado no se vuelve a preparar.
	if done, err := s.q.HubEventExists(ctx, key); err != nil || done {
		if err != nil {
			slog.Warn("tareas: no se pudo mirar si ya se avisó", "proyecto", p.Slug, "tarea", d.Name, "error", err)
		}
		return
	}
	s.bridge.TaskWaiting(ctx, p, d.Name, h.Since, key)
	base := s.projectPath(ctx, p)
	if base == "" {
		return
	}
	targets := s.taskAdmins(ctx, p)
	if asker != nil { // lo acaba de leer en la respuesta
		targets = slices.DeleteFunc(targets, func(id uuid.UUID) bool { return id == *asker })
	}
	in := s.taskLang(ctx, targets)
	body := h.WhyIn(in)
	if n := len(h.Changed); n > 0 {
		body += textos.EntregaAArchivosVigilados.T(in, n)
	}
	s.publishTask(ctx, notify.Event{Project: p, Kind: notify.KindTaskHold, Subject: holdSubject(d.Name), Key: key, Coalesce: true,
		Title: textos.EntregaATareaEspera.T(in, d.Name), Body: body + textos.EntregaALaApruebaAdmin.T(in),
		Href: base + "/tareas", Targets: targets})
}

// taskDecided cierra el aviso de espera y se lo cuenta a quienes la habían pedido.
func (s *Server) taskDecided(ctx context.Context, p store.Project, task string, approved bool, by authz.Actor, askers []uuid.UUID) {
	s.vivo.scripts.Delete(p.ID) // el vigilante vuelve a contar las que esperan
	if s.vivo.hub == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	s.vivo.hub.Resolve(ctx, p, notify.KindTaskHold, holdSubject(task))
	var targets []uuid.UUID
	for _, asker := range askers {
		for _, to := range s.taskRecipients(ctx, p, asker) {
			if to != by.ID && !slices.Contains(targets, to) {
				targets = append(targets, to)
			}
		}
	}
	base := s.projectPath(ctx, p)
	if len(targets) == 0 || base == "" {
		return
	}
	in := s.taskLang(ctx, targets)
	title, body := textos.EntregaATareaAprobada.T(in, task), textos.EntregaAYaSePuede.T(in, by.Handle)
	if !approved {
		title, body = textos.EntregaATareaSinAprobar.T(in, task), textos.EntregaARetiroAceptacion.T(in, by.Handle)
	}
	s.publishTask(ctx, notify.Event{Project: p, Kind: notify.KindTaskHold, Subject: "tarea " + task + " decidida",
		Key: "tarea-decidida:" + uuid.NewString(), Actor: by.Handle, Title: title, Body: body, Href: base + "/tareas", Targets: targets})
}

// taskEnded avisa de un fallo. El de una ejecución lanzada, a quien la lanzó. El de una que salió sola, a quien la aceptó (o a
// quien administra) y una sola vez por racha: el aviso se cierra cuando vuelve a ir bien. El registro no va en el aviso.
func (s *Server) taskEnded(ctx context.Context, p store.Project, run store.TaskRun, streak bool) {
	s.bridge.TaskRunFinished(ctx, p, run)
	if s.vivo.hub == nil {
		return
	}
	auto := tasks.Automatic(run)
	subject := "ejecucion " + run.ID.String()
	if auto {
		subject = "tarea " + run.Task + " sola"
		if run.State == tasks.RunOK {
			s.vivo.hub.Resolve(ctx, p, notify.KindTaskFailed, subject)
		}
	}
	if !tasks.Failed(run.State) || streak {
		return
	}
	var targets []uuid.UUID
	switch {
	case !auto:
		if run.ActorID != nil {
			targets = s.taskRecipients(ctx, p, *run.ActorID)
		}
	default:
		accept, err := s.q.GetTaskAccept(ctx, store.GetTaskAcceptParams{ProjectID: p.ID, Task: run.Task})
		if err == nil && accept.AcceptedBy != nil {
			targets = s.taskRecipients(ctx, p, *accept.AcceptedBy)
		}
		if len(targets) == 0 {
			targets = s.taskAdmins(ctx, p)
		}
	}
	base := s.projectPath(ctx, p)
	if len(targets) == 0 || base == "" {
		return
	}
	in := s.taskLang(ctx, targets)
	title := textos.EntregaATareaFallo.T(in, run.Task, run.Tx)
	switch run.State {
	case tasks.RunExpired:
		title = textos.EntregaATareaCaduco.T(in, run.Task, run.Tx)
	case tasks.RunLost:
		title = textos.EntregaATareaPerdida.T(in, run.Task, run.Tx)
	}
	body := textos.AvisoGuardado(in, "ejecucion", run.Detail)
	if run.ExitCode != nil && *run.ExitCode != 0 {
		body = strings.TrimSpace(body + textos.EntregaASalioCon.T(in, int(*run.ExitCode)))
	}
	// Por la mañana, con el aviso basta para saber por dónde empezar (tasks/diagnostico.go). El registro no va.
	if runs := s.TaskRuns(); runs != nil {
		if diag, err := runs.Diagnose(ctx, p, run); err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo diagnosticar para el aviso", "ejecución", run.ID, "error", err)
		} else if len(diag.Summary) > 0 {
			body = strings.TrimSpace(body + " " + strings.Join(diag.Summary, " "))
		}
	}
	if auto {
		body = strings.TrimSpace(body + textos.EntregaASaleSola.T(in))
	}
	s.publishTask(ctx, notify.Event{Project: p, Kind: notify.KindTaskFailed, Tx: uint64(run.Tx), Actor: run.ActorName, Subject: subject,
		Key: "tarea-fallo:" + run.ID.String(), Title: title, Body: body, Href: base + "/tareas/ejecuciones/" + run.ID.String(), Targets: targets})
}
