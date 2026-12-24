package api

// El estado de las máquinas de un proyecto y por qué una ejecución no arranca (docs/diseno/TAREAS-EN-RUNNERS.md, «Por qué no
// arranca»). Para miembros, también en un proyecto público; sin claves ni direcciones. Registrar y autorizar máquinas sigue
// siendo de personas, en la web.
//
//	GET /api/v1/projects/{org}/{project}/machines

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

type machineJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	OS         string     `json:"os,omitempty"`
	Owner      string     `json:"owner"` // quien la registró
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"` // sin él, nunca dio señales
	Busy       bool       `json:"busy,omitempty"`
	// CanRun: quien la registró aún administra el proyecto; si no, no recibe nada de él.
	CanRun         bool `json:"can_run"`
	SecretsAllowed bool `json:"secrets_allowed"` // autorizada a recibir secretos de tareas
	// Labels son las que anuncia ahora; faltan si no está conectada.
	Labels        []string   `json:"labels,omitempty"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty"` // jig no le da trabajo hasta entonces
	// Revoked: se revocó en el servidor de jig. Ya no prueba nada ni se le da token; se enseña un mes.
	Revoked bool `json:"revoked,omitempty"`
}

type machineListJSON struct {
	Machines []machineJSON `json:"machines"`
	// Live: jig dijo quién está conectada. Con false, `online` es solo que dio señales hace poco y no hay etiquetas ni ocupación.
	Live bool `json:"live"`
	// OtherOnline son las conectadas a jig que no están registradas en jighub.
	OtherOnline int `json:"other_online"`
}

type taskWaitJSON struct {
	// Code: canceling, project, needs, concurrency, sending, no_machines, offline, no_label, busy, cooldown, pending o unknown.
	Code          string     `json:"code"`
	Reason        string     `json:"reason"`
	Needs         []string   `json:"needs,omitempty"`          // tareas que faltan
	Labels        []string   `json:"labels,omitempty"`         // etiquetas que la máquina tiene que anunciar
	MissingLabels []string   `json:"missing_labels,omitempty"` // las que ninguna conectada anuncia
	Ahead         string     `json:"ahead,omitempty"`          // id de la ejecución que va delante
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
}

// taskWait es el motivo de la espera; nil si no está en espera o no se pudo saber.
func taskWait(ctx context.Context, runs *tasks.Runs, p store.Project, run store.TaskRun) *taskWaitJSON {
	w, err := runs.Why(ctx, p, run)
	if err != nil {
		slog.WarnContext(ctx, "api: no se pudo decir por qué espera", "ejecución", run.ID, "error", err)
		return nil
	}
	if w.Code == "" {
		return nil
	}
	out := &taskWaitJSON{Code: w.Code, Reason: w.Reason, Needs: w.Needs, Labels: w.Labels, MissingLabels: w.Missing}
	if w.Ahead != uuid.Nil {
		out.Ahead = w.Ahead.String()
	}
	if !w.ExpiresAt.IsZero() {
		out.ExpiresAt = &w.ExpiresAt
	}
	return out
}

func (a *API) registerMachines(b string) {
	a.handle("GET "+b+"/machines", a.need(a.machineList))
}

// syncMachines pregunta a jigd por las máquinas del proyecto antes de enseñarlas (runners.Service.Sync).
func (a *API) syncMachines(ctx context.Context, p store.Project) {
	if a.d.Runners == nil {
		return
	}
	rows, err := a.d.Q.ListTaskRunners(ctx, p.ID)
	if err != nil {
		return // la lectura de la lista lo dirá
	}
	ids := make([]uuid.UUID, len(rows))
	for i, m := range rows {
		ids[i] = m.ID
	}
	a.d.Runners.Sync(ctx, ids)
}

func (a *API) machineList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
		fail(w, http.StatusNotFound, "not_found", "Las máquinas de un proyecto las ven sus miembros.")
		return
	}
	var live []jigd.LiveRunner
	answered := false
	if a.t.JD != nil && p.JigdUnlinkedName == nil && p.JigdDoubtMs == nil {
		list, err := a.t.JD.RunnerList(authz.AsSystem(ctx), p.JigdProject)
		if err != nil {
			slog.WarnContext(ctx, "api: jig no dijo qué máquinas hay", "proyecto", p.Slug, "error", err)
		}
		live, answered = list, err == nil
	}
	a.syncMachines(ctx, p)
	fleet, err := runners.TestersOf(a.d.Q).Fleet(ctx, p, live, answered, time.Now())
	if err != nil {
		slog.ErrorContext(ctx, "api: máquinas", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las máquinas.")
		return
	}
	out := machineListJSON{Machines: make([]machineJSON, len(fleet.Machines)), Live: fleet.Live, OtherOnline: len(fleet.Others)}
	stamp := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	for k, m := range fleet.Machines {
		out.Machines[k] = machineJSON{ID: m.ID, Name: m.Name, OS: m.OS, Owner: m.Owner, Online: m.Online, LastSeenAt: stamp(m.LastSeen),
			Busy: m.Busy, CanRun: m.CanRun, SecretsAllowed: m.Secrets, Labels: m.Labels, CooldownUntil: stamp(m.Cooldown)}
	}
	revoked, err := a.d.Q.ListProjectRunnersRevokedByJig(ctx, p.ID)
	if err != nil {
		slog.ErrorContext(ctx, "api: máquinas revocadas", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las máquinas.")
		return
	}
	for _, m := range revoked {
		out.Machines = append(out.Machines, machineJSON{ID: m.ID.String(), Name: m.Name, OS: m.MachineOs, Owner: m.OwnerHandle,
			LastSeenAt: stamp(m.LastSeenAt.Time), Revoked: true})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ok(w, out)
}

func init() {
	docs["GET "+projectGroup+"/machines"] = opDoc{Tag: tVivo, Summary: "Las máquinas del proyecto", Perm: authz.ProjectRead, Resp: machineListJSON{},
		Desc: "Las asignadas al proyecto: si están conectadas, la última señal, sus etiquetas, si están ocupadas y si pueden correrlo y recibir secretos. Sin claves ni direcciones. Solo miembros, también en un proyecto público. Por qué no arranca una ejecución concreta: `waiting` en `GET …/task-runs/{id}`."}
}
