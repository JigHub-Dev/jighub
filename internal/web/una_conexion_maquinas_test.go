package web_test

// Conectar una máquina y refrescar su sesión con un pool de una conexión. /oauth/token lo llama cualquiera: si recoger el código
// pidiera otra conexión con la fila tomada, unas pocas peticiones a la vez dejarían el sitio entero sin conexiones.

import (
	"net/url"
	"sync"
	"testing"

	"jighub/internal/audit"
)

func TestMaquinaConUnaSolaConexion(t *testing.T) {
	env, one, _ := oneConnEnv(t, fakeJigd(t, t.TempDir()))
	env.login(t)
	jig := publicJig(t, env)
	e := &devEnv{env: env}
	sinSegunda := func(what string) {
		t.Helper()
		if n := one.Stat().CanceledAcquireCount(); n > 0 {
			t.Fatalf("%s: pidió una segunda conexión (%d esperas vencidas)", what, n)
		}
	}
	m, thief := nuevaMaquina(t, "203.0.113.7"), nuevaMaquina(t, "198.51.100.66")
	device, user := e.begin(t, m, "jig")
	got, out := e.poll(t, m, "jig", device)
	want(t, got, out, 400, "authorization_pending")
	got, out = e.poll(t, thief, "jig", device)
	want(t, got, out, 400, "invalid_grant")
	sinSegunda("sondeo")

	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "mini de pruebas")
	form := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {jig.ID.String()}}
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada")
	sinSegunda("aprobación")

	// Muchos sondeos a la vez del código ya aprobado: uno recoge la sesión y los demás lo encuentran gastado.
	const n = 20
	codes := make([]int, n)
	bodies := make([]map[string]any, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], bodies[i] = e.poll(t, m, "jig", device)
		}()
	}
	wg.Wait()
	sinSegunda("recoger a la vez")
	var session map[string]any
	for i := range n {
		if codes[i] == 200 {
			if session != nil {
				t.Fatal("el mismo código dio dos sesiones")
			}
			session = bodies[i]
			continue
		}
		want(t, codes[i], bodies[i], 400, "invalid_grant")
	}
	if session == nil {
		t.Fatalf("nadie recogió la sesión: %v %v", codes, bodies[0])
	}
	first := session["refresh_token"].(string)

	got, out = e.refresh(t, thief, "jig", first)
	want(t, got, out, 400, "invalid_grant")
	got, out = e.refresh(t, m, "jig", first)
	if got != 200 {
		t.Fatalf("refresco: %d %v", got, out)
	}
	sinSegunda("refresco")

	// Los rechazos quedan registrados aunque su transacción se deshaga.
	if k := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = $1`, audit.DeviceRejected); k != 2 {
		t.Errorf("rechazos auditados: %d, se esperaban 2", k)
	}
}
