package tasks

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Quién puede qué, la aceptación de una definición con secretos y las máquinas que pueden recibirlos.

var (
	ErrDefinitionChanged = errors.New("la tarea cambió desde que la viste: revísala y acéptala otra vez")
	ErrNoSuchRunner      = errors.New("esa máquina no está asignada a este proyecto o está revocada")
)

// person dice si quien pide es una persona con sesión web: ni un agente ni un token.
func person(a authz.Actor) bool { return a.IsHuman() && a.Token == nil }

// CanAdmin dice si es una persona que administra el proyecto.
func (s *Secrets) CanAdmin(ctx context.Context, actor authz.Actor, p store.Project) bool {
	return person(actor) && s.az.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
}

// CanRun dice si puede ejecutar o repetir la tarea: quien puede entrar cambios y, si la tarea usa secretos, una persona con
// su sesión que además administre. Con un token (un agente, `jh`, la API) hace falta además que la definición esté aceptada
// (Runs.request): eso no lo mira aquí.
//
// Con secretos nunca vale un token: la aceptación no cubre los guiones que la orden llama, y quien entra cambios podría
// cambiarlos y lanzarla para leer los secretos.
func (s *Secrets) CanRun(ctx context.Context, actor authz.Actor, p store.Project, d Definition) bool {
	if d.HasSecrets() {
		return s.CanAdmin(ctx, actor, p)
	}
	return !actor.IsAnonymous() && s.az.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
}

// Acceptance es la definición de una tarea que alguien que administra aceptó.
type Acceptance struct {
	Fingerprint string
	Tx          uint64
	By          string // nombre de la cuenta; vacío si ya no existe
	At          time.Time
}

// Covers dice si lo aceptado es esta definición.
func (a Acceptance) Covers(d Definition) bool {
	return a.Fingerprint != "" && a.Fingerprint == d.Fingerprint()
}

// Accepted dice si la tarea puede recibir sus secretos tal como está definida. Sin secretos no hace falta aceptar nada para
// ejecutarla a mano; para que corra sola sí (Approved).
func (s *Secrets) Accepted(ctx context.Context, projectID uuid.UUID, d Definition) (bool, error) {
	if !d.HasSecrets() {
		return true, nil
	}
	return s.Approved(ctx, projectID, d.Name, d.Fingerprint())
}

// Approved dice si alguien que administra tiene aceptada la definición de esa huella. Nada corre solo sin eso, use secretos o
// no: quien entra cambios (también un agente) no decide por su cuenta qué ejecutan las máquinas del proyecto.
func (s *Secrets) Approved(ctx context.Context, projectID uuid.UUID, task, fingerprint string) (bool, error) {
	row, err := s.q.GetTaskAccept(ctx, store.GetTaskAcceptParams{ProjectID: projectID, Task: task})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return fingerprint != "" && row.Fingerprint == fingerprint, nil
}

// Acceptances son las aceptaciones del proyecto por nombre de tarea, vigentes o no (Covers).
func (s *Secrets) Acceptances(ctx context.Context, projectID uuid.UUID) (map[string]Acceptance, error) {
	rows, err := s.q.ListTaskAccepts(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Acceptance, len(rows))
	for _, r := range rows {
		out[r.Task] = Acceptance{Fingerprint: r.Fingerprint, Tx: uint64(r.AcceptedTx), By: r.AcceptedByHandle, At: r.AcceptedAt.Time}
	}
	return out, nil
}

// Accept acepta la definición d, leída en tx. seen es la huella que la persona tenía delante: si la de ahora es otra, no se
// acepta lo que no ha visto.
func (s *Secrets) Accept(ctx context.Context, actor authz.Actor, p store.Project, d Definition, tx uint64, seen, ip string) error {
	if !s.CanAdmin(ctx, actor, p) {
		return ErrAdminOnly
	}
	if err := d.Runnable(); err != nil {
		return err
	}
	fp := d.Fingerprint()
	if seen != fp {
		return ErrDefinitionChanged
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		by := actor.ID
		if err := q.UpsertTaskAccept(ctx, store.UpsertTaskAcceptParams{ProjectID: p.ID, Task: d.Name, Fingerprint: fp, AcceptedTx: int64(tx), AcceptedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, event(p, actor, audit.TaskAccepted, "task", d.Name, ip, map[string]any{"tx": tx, "fingerprint": fp, "secrets": d.Secrets, "paths": d.Paths}))
	})
}

// Unaccept retira la aceptación: la tarea deja de correr sola y de recibir secretos hasta que se acepte otra vez.
func (s *Secrets) Unaccept(ctx context.Context, actor authz.Actor, p store.Project, task, ip string) error {
	if !s.CanAdmin(ctx, actor, p) {
		return ErrAdminOnly
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteTaskAccept(ctx, store.DeleteTaskAcceptParams{ProjectID: p.ID, Task: task})
		if err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, event(p, actor, audit.TaskUnaccepted, "task", task, ip, nil))
	})
}

// RunnerInfo es una máquina del proyecto y si puede recibir secretos.
type RunnerInfo struct {
	ID       uuid.UUID
	Name     string
	OS       string
	LastSeen time.Time // cero: nunca
	Allowed  bool
}

// Runners son las máquinas asignadas al proyecto y sin revocar.
func (s *Secrets) Runners(ctx context.Context, actor authz.Actor, p store.Project) ([]RunnerInfo, error) {
	if !s.CanAdmin(ctx, actor, p) {
		return nil, ErrAdminOnly
	}
	rows, err := s.q.ListTaskRunners(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]RunnerInfo, len(rows))
	for i, r := range rows {
		out[i] = RunnerInfo{ID: r.ID, Name: r.Name, OS: r.MachineOs, LastSeen: r.LastSeenAt.Time, Allowed: r.Allowed}
	}
	return out, nil
}

// AllowRunner autoriza o deja de autorizar a una máquina a recibir los secretos del proyecto.
func (s *Secrets) AllowRunner(ctx context.Context, actor authz.Actor, p store.Project, runner uuid.UUID, allow bool, ip string) error {
	if !s.CanAdmin(ctx, actor, p) {
		return ErrAdminOnly
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		rows, err := q.ListTaskRunners(ctx, p.ID)
		if err != nil {
			return err
		}
		name, found := "", false
		for _, r := range rows {
			if r.ID == runner {
				name, found = r.Name, true
			}
		}
		if !found {
			return ErrNoSuchRunner
		}
		action := audit.TaskRunnerAllowed
		if allow {
			by := actor.ID
			if err := q.AllowTaskRunner(ctx, store.AllowTaskRunnerParams{ProjectID: p.ID, RunnerID: runner, AddedBy: &by}); err != nil {
				return err
			}
		} else {
			action = audit.TaskRunnerDisallowed
			if _, err := q.DisallowTaskRunner(ctx, store.DisallowTaskRunnerParams{ProjectID: p.ID, RunnerID: runner}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, event(p, actor, action, "runner", runner.String(), ip, map[string]any{"name": name}))
	})
}
