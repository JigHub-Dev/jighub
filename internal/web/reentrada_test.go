package web_test

// Un agente que vuelve a entrar en la misma máquina: la sesión nueva vale desde el principio y la anterior deja de valer.

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"testing"

	"jighub/internal/store"
)

// jigdDeCortes hace de jigd para token_revoke: por nombre, no vale lo firmado antes de la hora más tardía que le mandaron.
type jigdDeCortes struct {
	mu    sync.Mutex
	antes map[string]int64
	falla string // la cuenta cuyo corte no llega
}

func (j *jigdDeCortes) Call(_ context.Context, op string, args map[string]any, _ any) error {
	if op != "token_revoke" || args["sub"] == "jighub-sonda" {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.falla == args["sub"] {
		return errors.New("jigd no contesta")
	}
	sub, before := args["sub"].(string), args["before"].(int64)
	j.antes[sub] = max(j.antes[sub], before)
	return nil
}

func (j *jigdDeCortes) vale(t *testing.T, out map[string]any) bool {
	t.Helper()
	c := jwtClaims(t, out)
	j.mu.Lock()
	defer j.mu.Unlock()
	return int64(c["iat"].(float64)) >= j.antes[c["sub"].(string)]
}

func (j *jigdDeCortes) cortado(sub string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.antes[sub] != 0
}

type reentrada struct {
	*devEnv
	jigd *jigdDeCortes
}

func nuevaReentrada(t *testing.T) *reentrada {
	t.Helper()
	e := &reentrada{devEnv: newDeviceEnv(t), jigd: &jigdDeCortes{antes: map[string]int64{}}}
	e.srv.Cuts().JigD = e.jigd
	return e
}

// agente da de alta un agente de beto que entra cambios en «jig».
func (e *reentrada) agente(t *testing.T, handle string) store.User {
	t.Helper()
	ctx := context.Background()
	beto := mustUser(t, e.env, "beto")
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleUserID: &beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.equipo.ID, ProjectID: e.jig.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	return bot
}

// entra es un `jig login` entero de esa máquina, aprobado por beto en nombre de «como» (vacío: en el suyo).
func (e *reentrada) entra(t *testing.T, m maquina, como string) map[string]any {
	t.Helper()
	device, user := e.begin(t, m, "jig")
	e.as(t, "beto")
	form := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"todo"}}
	if como != "" {
		form.Set("como", mustUser(t, e.env, como).ID.String())
	}
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	return out
}

func (e *reentrada) pasar(t *testing.T) {
	t.Helper()
	if err := e.srv.Cuts().Pasar(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAgenteVuelveAEntrarEnLaMismaMaquina(t *testing.T) {
	e := nuevaReentrada(t)
	e.agente(t, "bot-uno")
	m := nuevaMaquina(t, "203.0.113.60")
	primera := e.entra(t, m, "bot-uno")
	e.pasar(t)
	if !e.jigd.vale(t, primera) {
		t.Fatal("la primera entrada tiene que valer")
	}
	segunda := e.entra(t, m, "bot-uno")
	// Con jigd sin contestar, el reintento conserva la hora.
	e.jigd.falla = "bot-uno"
	if err := e.srv.Cuts().Pasar(context.Background()); err == nil {
		t.Fatal("esperaba el fallo de jigd")
	}
	e.jigd.falla = ""
	e.pasar(t)
	if !e.jigd.vale(t, segunda) {
		t.Fatalf("la sesión nueva tiene que valer: iat %v, cortes %v", jwtClaims(t, segunda)["iat"], e.jigd.antes)
	}
	if e.jigd.vale(t, primera) {
		t.Fatal("la sesión anterior no puede valer")
	}
	got, out := e.refresh(t, m, "jig", primera["refresh_token"].(string))
	want(t, got, out, 400, "invalid_grant")
	got, out = e.refresh(t, m, "jig", segunda["refresh_token"].(string))
	if got != 200 || !e.jigd.vale(t, out) {
		t.Fatalf("renovar la nueva: %d %v", got, out)
	}
}

func TestAgenteVuelveAEntrarDosVecesSeguidas(t *testing.T) {
	e := nuevaReentrada(t)
	e.agente(t, "bot-uno")
	m := nuevaMaquina(t, "203.0.113.61")
	// Sin pasar los cortes entre medias: los dos reemplazos van en la misma tanda.
	a, b, c := e.entra(t, m, "bot-uno"), e.entra(t, m, "bot-uno"), e.entra(t, m, "bot-uno")
	e.pasar(t)
	if e.jigd.vale(t, a) || e.jigd.vale(t, b) || !e.jigd.vale(t, c) {
		t.Fatalf("solo la última: %v %v %v, cortes %v", jwtClaims(t, a)["iat"], jwtClaims(t, b)["iat"], jwtClaims(t, c)["iat"], e.jigd.antes)
	}
}

func TestAgenteEnDosMaquinasVuelveAEntrarEnUna(t *testing.T) {
	e := nuevaReentrada(t)
	e.agente(t, "bot-uno")
	m1, m2 := nuevaMaquina(t, "203.0.113.62"), nuevaMaquina(t, "203.0.113.63")
	a, b := e.entra(t, m1, "bot-uno"), e.entra(t, m2, "bot-uno")
	e.pasar(t)
	if !e.jigd.vale(t, a) || !e.jigd.vale(t, b) || e.jigd.cortado("bot-uno") {
		t.Fatalf("entrar en otra máquina no corta nada: %v", e.jigd.antes)
	}
	c := e.entra(t, m1, "bot-uno")
	e.pasar(t)
	// jigd corta por cuenta y hora: lo firmado antes para la otra máquina también cae, y su sesión sigue viva.
	if e.jigd.vale(t, a) || e.jigd.vale(t, b) || !e.jigd.vale(t, c) {
		t.Fatalf("cortes %v", e.jigd.antes)
	}
	got, out := e.refresh(t, m2, "jig", b["refresh_token"].(string))
	if got != 200 || !e.jigd.vale(t, out) {
		t.Fatalf("la otra máquina renueva: %d %v", got, out)
	}
}

func TestAgentesDeUnaPersonaVuelvenAEntrarPorSeparado(t *testing.T) {
	e := nuevaReentrada(t)
	e.agente(t, "bot-uno")
	e.agente(t, "bot-dos")
	m1, m2, m3 := nuevaMaquina(t, "203.0.113.64"), nuevaMaquina(t, "203.0.113.65"), nuevaMaquina(t, "203.0.113.66")
	e.entra(t, m1, "bot-uno")
	dos, persona := e.entra(t, m2, "bot-dos"), e.entra(t, m3, "")
	nuevo := e.entra(t, m1, "bot-uno")
	otraPersona := e.entra(t, m3, "")
	e.pasar(t)
	if !e.jigd.vale(t, nuevo) || !e.jigd.vale(t, dos) || !e.jigd.vale(t, persona) || !e.jigd.vale(t, otraPersona) {
		t.Fatalf("cortes %v", e.jigd.antes)
	}
	if e.jigd.cortado("bot-dos") || e.jigd.cortado("beto") {
		t.Fatalf("solo se toca el agente que volvió a entrar: %v", e.jigd.antes)
	}

	// Vuelven a entrar los dos y un corte llega y el otro no: el que queda para reintentar conserva su hora.
	unoNuevo, dosNuevo := e.entra(t, m1, "bot-uno"), e.entra(t, m2, "bot-dos")
	e.jigd.falla = "bot-uno"
	if err := e.srv.Cuts().Pasar(context.Background()); err == nil {
		t.Fatal("esperaba el fallo de jigd")
	}
	e.jigd.falla = ""
	e.pasar(t)
	if !e.jigd.vale(t, unoNuevo) || !e.jigd.vale(t, dosNuevo) || e.jigd.vale(t, nuevo) || e.jigd.vale(t, dos) {
		t.Fatalf("tras reintentar: %v", e.jigd.antes)
	}
	if e.jigd.cortado("beto") {
		t.Fatalf("la persona no se toca: %v", e.jigd.antes)
	}
}

func TestTrasVolverAEntrarQuitarElAccesoSigueCortando(t *testing.T) {
	for _, c := range []struct{ name, sql string }{
		{"cerrar la sesión", `UPDATE oauth_grants SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`},
		{"quitar el rol", `DELETE FROM project_roles WHERE user_id = $1`},
		{"desactivar la cuenta", `UPDATE users SET disabled_at = now() WHERE id = $1`},
	} {
		for _, juntos := range []bool{false, true} { // juntos: en la misma tanda que el corte del reemplazo
			nombre := c.name
			if juntos {
				nombre += " antes de mandar los cortes"
			}
			t.Run(nombre, func(t *testing.T) {
				e := nuevaReentrada(t)
				bot := e.agente(t, "bot-uno")
				m := nuevaMaquina(t, "203.0.113.67")
				e.entra(t, m, "bot-uno")
				nueva := e.entra(t, m, "bot-uno")
				if !juntos {
					e.pasar(t)
					if !e.jigd.vale(t, nueva) {
						t.Fatal("la sesión nueva tiene que valer")
					}
				}
				e.sql(t, c.sql, bot.ID)
				e.pasar(t)
				if e.jigd.vale(t, nueva) {
					t.Fatalf("tiene que cortar: iat %v, cortes %v", jwtClaims(t, nueva)["iat"], e.jigd.antes)
				}
			})
		}
	}
}
