package web_test

import (
	"net/url"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func (r *revision) conAvisos() {
	bus := live.NewBus()
	r.srv.SetVivo(notify.New(r.q, notify.AuthzDirectory{Q: r.q, A: authz.New(r.q)}, bus), bus, nil)
}

func (r *revision) avisos(u store.User, kind, title string) int {
	r.t.Helper()
	return r.cuenta(r.t, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = $2 AND title LIKE $3`, u.ID, kind, title+"%")
}

// Lo que espera aprobación avisa una vez a quien administra, y lo decidido vuelve a quien lo pidió.
func TestTareasEnEsperaAvisan(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "bash revisar.sh", "paths": []any{"revisar.sh", "scripts/"}})
	r.conAvisos()
	r.maquinaConSecretos()
	bea := r.colaboradora()
	for range 3 {
		if _, err := r.ejecutar(bea, 3); err == nil {
			t.Fatal("corrió sin aprobar")
		}
	}
	if a, b := r.avisos(r.ana, "tarea-espera", "La tarea"), r.avisos(bea, "tarea-espera", ""); a != 1 || b != 0 {
		t.Fatalf("esperando: ana %d, bea %d", a, b)
	}
	r.aceptar()
	if n := r.avisos(bea, "tarea-espera", "Aprobada"); n != 1 {
		t.Fatalf("a quien la pidió: %d", n)
	}
	if n := r.cuenta(t, `SELECT count(*) FROM task_marks WHERE kind LIKE 'pide:%'`); n != 0 {
		t.Fatalf("quien la pidió sigue anotada: %d", n)
	}

	// El guion cambia: se vuelve a avisar, y quitar la aceptación es la negativa.
	r.con(func() { r.jig.tip, r.jig.changed = 5, []string{"scripts/sube.sh"} })
	if _, err := r.ejecutar(bea, 5); err == nil {
		t.Fatal("corrió con el guion cambiado")
	}
	if n := r.avisos(r.ana, "tarea-espera", "La tarea"); n != 2 {
		t.Fatalf("tras el cambio: %d", n)
	}
	expect(t, r.postForm(t, "/equipo/jig/tareas/retirar", url.Values{"tarea": {"revisar"}}), 303)
	if n := r.avisos(bea, "tarea-espera", "Sin aprobación"); n != 1 {
		t.Fatalf("la negativa: %d", n)
	}
}

// Quien dejó el proyecto no recibe lo que se decidió.
func TestTareasDecisionNoLlegaAQuienSeFue(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "bash revisar.sh"})
	r.conAvisos()
	r.maquinaConSecretos()
	bea := r.colaboradora()
	if _, err := r.ejecutar(bea, 3); err == nil {
		t.Fatal("corrió sin aprobar")
	}
	r.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, bea.ID)
	r.sql(t, `DELETE FROM org_members WHERE user_id = $1`, bea.ID)
	r.aceptar()
	if n := r.avisos(bea, "tarea-espera", ""); n != 0 {
		t.Fatalf("avisó a quien ya no está: %d", n)
	}
}

// Una tarea con secretos que sale sola y no está aprobada avisa una vez, no en cada vuelta del reloj.
func TestTareasSolaEnEsperaAvisaUnaVez(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "on": []any{"land"}, "secrets": []any{"TOKEN"}})
	r.conAvisos()
	for range 3 {
		r.trigger()
	}
	if n := r.avisos(r.ana, "tarea-espera", "La tarea"); n != 1 {
		t.Fatalf("avisos: %d", n)
	}
}

// Un fallo avisa a quien la lanzó; el de una que sale sola, una vez por racha y a quien la aceptó.
func TestTareasFalloAvisa(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "false", "on": []any{"land"}})
	r.conAvisos()
	r.maquinaConSecretos() // lo que sale solo solo se lanza en proyectos con máquina
	r.aceptar()
	bea := r.colaboradora()
	run, err := r.ejecutar(bea, 3)
	if err != nil {
		t.Fatal(err)
	}
	r.con(func() { r.jig.state = "done" }) // sin código de salida: fallo
	r.tick()
	r.tick()
	if got := r.run(run.ID); got.State != "failed" {
		t.Fatalf("estado: %s", got.State)
	}
	if a, b := r.avisos(bea, "tarea-fallo", "Falló"), r.avisos(r.ana, "tarea-fallo", "Falló"); a != 1 || b != 1 {
		// ana: la que salió sola en el primer tick.
		t.Fatalf("bea %d, ana %d", a, b)
	}
	r.con(func() { r.jig.tip = 4 })
	r.tick()
	r.tick()
	if n := r.avisos(r.ana, "tarea-fallo", "Falló"); n != 1 {
		t.Fatalf("la racha avisó otra vez: %d", n)
	}
}
