package web_test

import (
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// conAgente es una tarea aceptada, bea que puede entrar cambios y su agente «robot», con lo mismo.
func conAgente(t *testing.T) (r *revision, bea, robot store.User) {
	t.Helper()
	r = newRevision(t, map[string]any{"run": "true"})
	r.aceptar()
	r.sql(t, `UPDATE users SET is_instance_admin = true WHERE id = $1`, r.ana.ID)
	bea = r.colaboradora()
	robot, err := r.q.CreateAgent(r.ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleUserID: &bea.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.q.AddOrgMember(r.ctx, store.AddOrgMemberParams{OrgID: r.proj.OrgID, UserID: robot.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := r.q.SetProjectUserRole(r.ctx, store.SetProjectUserRoleParams{OrgID: r.proj.OrgID, ProjectID: r.proj.ID, UserID: &robot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	return r, bea, robot
}

// enMarcha lanza la tarea y hace que jig dé su trabajo por tomado.
func (r *revision) enMarcha(u store.User) store.TaskRun {
	r.t.Helper()
	run := r.lanzar(u, "revisar")
	r.con(func() { r.jig.estados[run.JobID] = "claimed" })
	r.tick()
	if run = r.run(run.ID); run.State != tasks.RunRunning {
		r.t.Fatalf("no está en marcha: %s", run.State)
	}
	return run
}

func (r *revision) cancelado(job string) (ok bool) {
	r.con(func() { ok = slices.Contains(r.jig.cancels, job) })
	return ok
}

func (r *revision) quedo(run store.TaskRun, state, detail string) {
	r.t.Helper()
	if got := r.run(run.ID); got.State != state || got.Detail != detail {
		r.t.Errorf("ejecución de %s: %s %q; se esperaba %s %q", got.ActorName, got.State, got.Detail, state, detail)
	}
}

func (r *revision) intacta(run store.TaskRun) {
	r.t.Helper()
	if got := r.run(run.ID); got.State != run.State || got.CancelAt.Valid || got.Detail != run.Detail || r.cancelado(got.JobID) {
		r.t.Errorf("la tarea de otra cuenta cambió: %s %q (cancelación pedida: %v)", got.State, got.Detail, got.CancelAt.Valid)
	}
}

func (r *revision) desdeElServidor(handle string, disabled bool) {
	r.t.Helper()
	svc := accounts.New(r.pl, authz.New(r.q))
	if _, err := svc.SetDisabledFromServer(r.ctx, handle, disabled); err != nil {
		r.t.Fatal(err)
	}
}

func TestDesactivarUnAgentePara(t *testing.T) {
	for name, c := range map[string]struct {
		alMomento bool
		cambia    func(t *testing.T, r *revision, bea store.User, disabled bool)
	}{
		"en su página": {true, func(t *testing.T, r *revision, bea store.User, disabled bool) {
			r.sessionFor(t, bea.ID)
			state := map[bool]string{true: "desactivar", false: "activar"}[disabled]
			expect(t, r.postForm(t, "/ajustes/agentes/robot/estado", url.Values{"estado": {state}}), 303)
		}},
		"en administración": {true, func(t *testing.T, r *revision, _ store.User, disabled bool) {
			action := map[bool]string{true: "desactivar", false: "reactivar"}[disabled]
			expect(t, r.postForm(t, "/admin/cuentas/robot/"+action, url.Values{}), 303)
		}},
		"desde el servidor": {false, func(_ *testing.T, r *revision, _ store.User, disabled bool) { r.desdeElServidor("robot", disabled) }},
	} {
		t.Run(name, func(t *testing.T) {
			r, bea, robot := conAgente(t)
			marcha := r.enMarcha(robot)
			espera := r.lanzar(robot, "revisar")
			ajena := r.enMarcha(r.ana)
			const why = "El agente se desactivó."

			c.cambia(t, r, bea, true)
			if !r.run(marcha.ID).CancelAt.Valid {
				t.Fatal("no se pidió cancelar la que estaba en marcha")
			}
			if c.alMomento {
				if !r.cancelado(marcha.JobID) || !r.cancelado(espera.JobID) {
					t.Fatal("jig no recibió la cancelación al momento")
				}
				r.quedo(espera, tasks.RunCanceled, why)
			}
			r.intacta(ajena)
			r.tick()
			if !r.cancelado(marcha.JobID) || !r.cancelado(espera.JobID) {
				t.Fatal("jig no recibió la cancelación")
			}
			r.quedo(espera, tasks.RunCanceled, why)
			r.con(func() { r.jig.estados[marcha.JobID] = "canceled" })
			r.tick()
			r.quedo(marcha, tasks.RunCanceled, why)
			r.intacta(ajena)
			if n := r.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'task.run.canceled'`); n != 2 {
				t.Errorf("auditadas: %d", n)
			}

			c.cambia(t, r, bea, false)
			r.tick()
			r.quedo(marcha, tasks.RunCanceled, why)
			r.quedo(espera, tasks.RunCanceled, why)
			if n := taskRows(t, r.env, "true"); n != 3 {
				t.Errorf("reactivar lanzó algo: %d ejecuciones", n)
			}
			r.sessionFor(t, r.ana.ID)
			expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones/"+marcha.ID.String()), 200, why, "cancelada")
		})
	}
}

// Quien responde deja de estar activa: paran lo suyo y lo de su agente; lo de los demás sigue.
func TestDesactivarAQuienRespondePara(t *testing.T) {
	for name, apaga := range map[string]func(t *testing.T, r *revision){
		"desactivada": func(t *testing.T, r *revision) {
			expect(t, r.postForm(t, "/admin/cuentas/bea/desactivar", url.Values{}), 303)
		},
		"suspendida": func(t *testing.T, r *revision) {
			expect(t, r.postForm(t, "/admin/cuentas/suspender", url.Values{"cuenta": {"bea"}, "motivo": {"prueba"}, "confirmar": {"si"}}), 303)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, bea, robot := conAgente(t)
			suya := r.enMarcha(bea)
			delAgente := r.enMarcha(robot)
			ajena := r.enMarcha(r.ana)
			apaga(t, r)
			if !r.cancelado(suya.JobID) || !r.cancelado(delAgente.JobID) {
				t.Fatal("jig no recibió las dos cancelaciones")
			}
			r.intacta(ajena)
			r.con(func() { r.jig.estados[suya.JobID], r.jig.estados[delAgente.JobID] = "canceled", "canceled" })
			r.tick()
			r.quedo(suya, tasks.RunCanceled, "La cuenta se desactivó.")
			r.quedo(delAgente, tasks.RunCanceled, "Se desactivó quien responde por el agente.")
			r.intacta(ajena)
		})
	}
}

// La que corría en una máquina que se va con la cuenta queda cancelada, no perdida.
func TestDesactivarConSuPropiaMaquinaNoEsUnFallo(t *testing.T) {
	r, bea, _ := conAgente(t)
	r.sql(t, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk) VALUES ($1, $2, 'caja', 'huella-caja', '{}')`, r.proj.OrgID, bea.ID)
	var runner string
	if err := r.pl.QueryRow(r.ctx, `SELECT id::text FROM runners`).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	r.con(func() { r.jig.maquina = "runner:" + runner })
	suya := r.enMarcha(bea)
	expect(t, r.postForm(t, "/admin/cuentas/bea/desactivar", url.Values{}), 303)
	r.con(func() { r.jig.estados[suya.JobID] = "lost" })
	r.tick()
	r.quedo(suya, tasks.RunCanceled, "La cuenta se desactivó.")
}

// Acabar justo mientras se cancela: un solo resultado, entero, y el motivo de la parada solo si de verdad se canceló.
func TestDesactivarCuandoLaTareaAcaba(t *testing.T) {
	zero, three := 0, 3
	for name, c := range map[string]struct {
		code          *int // nil: jig dice que la canceló
		state, detail string
	}{
		"acaba bien": {&zero, tasks.RunOK, ""},
		"acaba mal":  {&three, tasks.RunFailed, ""},
		"se cancela": {nil, tasks.RunCanceled, "El agente se desactivó."},
	} {
		t.Run(name, func(t *testing.T) {
			r, _, robot := conAgente(t)
			marcha := r.enMarcha(robot)
			r.desdeElServidor("robot", true)
			// Otro camino que anota por qué no pisa el motivo de la parada.
			if err := r.q.SetTaskRunDetail(r.ctx, store.SetTaskRunDetailParams{ID: marcha.ID, Detail: "otra cosa"}); err != nil {
				t.Fatal(err)
			}
			r.con(func() {
				if c.code != nil {
					r.jig.salidas[marcha.JobID] = *c.code
				} else {
					r.jig.estados[marcha.JobID] = "canceled"
				}
			})
			r.tick()
			r.quedo(marcha, c.state, c.detail)
			first := r.run(marcha.ID).FinishedAt.Time
			// Lo que diga jig después ya no cambia nada.
			r.con(func() { r.jig.salidas[marcha.JobID] = 7 })
			r.srv.TaskRuns().StopRequested(r.ctx, []uuid.UUID{marcha.ID})
			r.tick()
			r.quedo(marcha, c.state, c.detail)
			if got := r.run(marcha.ID).FinishedAt.Time; !got.Equal(first) {
				t.Errorf("cambió de resultado dos veces: %v y %v", first, got)
			}
			if n := taskRows(t, r.env, "state IN ('queued', 'running')"); n != 0 {
				t.Errorf("quedó a medias: %d", n)
			}
		})
	}
}

// La que ya había acabado no se toca.
func TestDesactivarNoTocaLoTerminado(t *testing.T) {
	r, _, robot := conAgente(t)
	hecha := r.enMarcha(robot)
	r.acaba(hecha, 0)
	r.desdeElServidor("robot", true)
	r.tick()
	if got := r.run(hecha.ID); got.State != tasks.RunOK || got.CancelAt.Valid || got.Detail != "" {
		t.Fatalf("%s %q %v", got.State, got.Detail, got.CancelAt.Valid)
	}
}
