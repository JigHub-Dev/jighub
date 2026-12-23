package web_test

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/tasks"
)

// En un proyecto con una máquina que recibe secretos, cambiar el código vuelve a pedir la aprobación de una persona.
func TestTareasCodigoCambiadoPideAprobacion(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "bash revisar.sh", "paths": []any{"revisar.sh", "scripts/"}})
	r.maquinaConSecretos()
	runs := r.srv.TaskRuns()
	bea := r.colaboradora()
	if _, err := r.ejecutar(r.ana, 3); err == nil || !strings.Contains(err.Error(), "Espera aprobación") {
		t.Fatalf("sin aprobar no corre, tampoco para quien administra: %v", err)
	}
	r.aceptar()
	if _, err := r.ejecutar(r.ana, 3); err != nil {
		t.Fatal(err)
	}

	// Fuera de lo vigilado no se vuelve a pedir; dentro, sí.
	r.con(func() { r.jig.tip, r.jig.changed = 4, []string{"docs/otra.md"} })
	if _, err := r.ejecutar(bea, 4); err != nil {
		t.Fatal(err)
	}
	r.con(func() { r.jig.tip, r.jig.changed = 5, []string{"scripts/sube.sh"} })
	if _, err := r.ejecutar(bea, 5); err == nil || !strings.Contains(err.Error(), "scripts/sube.sh") {
		t.Fatalf("el guion cambiado corrió o no se dijo cuál: %v", err)
	}

	defs, err := tasks.Load(r.ctx, runs.Jig, r.proj.JigdProject, 0)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := defs.Find("revisar")
	// Ni un agente ni quien no administra este proyecto aprueban.
	agente := authz.ActorOf(r.ana)
	agente.Kind = "agent"
	for name, actor := range map[string]authz.Actor{"agente": agente, "colaboradora": authz.ActorOf(bea)} {
		if err := runs.Approve(r.ctx, actor, r.proj, "revisar", 5, d.Fingerprint(), ""); err != tasks.ErrAdminOnly {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Lo visto ya no es lo que hay: un @N de antes del cambio no vale.
	if err := runs.Approve(r.ctx, authz.ActorOf(r.ana), r.proj, "revisar", 4, d.Fingerprint(), ""); err != tasks.ErrDefinitionChanged {
		t.Fatalf("se aprobó un hash viejo: %v", err)
	}
	expect(t, r.postForm(t, "/equipo/jig/tareas/aceptar", url.Values{"tarea": {"revisar"}, "huella": {d.Fingerprint()}, "tx": {strconv.Itoa(5)}}), 303)
	if _, err := r.ejecutar(bea, 5); err != nil {
		t.Fatal(err)
	}
}

// maquinaConSecretos asigna al proyecto una máquina autorizada a recibir secretos.
func (r *revision) maquinaConSecretos() {
	r.t.Helper()
	r.sql(r.t, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk, machine_os) SELECT org_id, $2, 'caja', 'huella-caja', '{}', 'linux' FROM projects WHERE id = $1`, r.proj.ID, r.ana.ID)
	r.sql(r.t, `INSERT INTO runner_projects (runner_id, project_id, added_by) SELECT id, $1, $2 FROM runners WHERE jkt = 'huella-caja'`, r.proj.ID, r.ana.ID)
	r.sql(r.t, `INSERT INTO task_secret_runners (project_id, runner_id, added_by) SELECT $1, id, $2 FROM runners WHERE jkt = 'huella-caja'`, r.proj.ID, r.ana.ID)
}

// Repetir una tarea que despliega algo anterior a lo puesto lo decide una persona que vio qué se retira.
func TestTareasRepetirUnDespliegueAntiguo(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "bash desplegar.sh", "environment": "produccion"})
	r.aceptar()
	old, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	// Desde entonces se puso @5 en producción.
	r.sql(t, `INSERT INTO task_marks (project_id, task, kind, tx) VALUES ($1, 'revisar', 'deploy:produccion', 5)`, r.proj.ID)
	runs := r.srv.TaskRuns()
	token := authz.ActorOf(r.ana).WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}, Issuer: &r.ana.ID})
	if _, err := runs.Repeat(r.ctx, r.proj, token, "bot", "", old.ID, 5); err == nil || !strings.Contains(err.Error(), "Espera aprobación") {
		t.Fatalf("un token lo repitió: %v", err)
	}
	if _, err := runs.Repeat(r.ctx, r.proj, authz.ActorOf(r.ana), "ana", "", old.ID, 4); err == nil {
		t.Fatal("se repitió sin haber visto lo que hay puesto")
	}
	if _, err := runs.Repeat(r.ctx, r.proj, authz.ActorOf(r.ana), "ana", "", old.ID, 5); err != nil {
		t.Fatal(err)
	}
}
