package web_test

// Al renovar la sesión de una máquina justo después de un cambio de acceso, el token nuevo ya vale y lleva lo de ahora; lo
// firmado antes del corte sigue sin valer. jigd rechaza lo que tiene `iat` anterior al `before` del corte.

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/cortejigd"
)

// cortesVistos es un jigd que apunta hasta cuándo se le mandó cortar a cada cuenta.
type cortesVistos struct {
	mu    sync.Mutex
	antes map[string]int64
}

func (c *cortesVistos) Call(_ context.Context, op string, args map[string]any, _ any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	sub, _ := args["sub"].(string)
	if before, ok := args["before"].(int64); ok && op == "token_revoke" {
		c.antes[sub] = max(c.antes[sub], before)
	}
	return nil
}

func (c *cortesVistos) de(sub string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.antes[sub]
}

type sesionDeBeto struct {
	*devEnv
	m        maquina
	refresco string
	jigd     *cortesVistos
}

func entraBeto(t *testing.T) *sesionDeBeto {
	t.Helper()
	s := &sesionDeBeto{devEnv: newDeviceEnv(t), m: nuevaMaquina(t, "203.0.113.7"), jigd: &cortesVistos{antes: map[string]int64{}}}
	device, user := s.begin(t, s.m, "jig")
	s.as(t, "beto")
	form := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {s.jig.ID.String()}}
	expect(t, s.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada")
	got, out := s.poll(t, s.m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	s.refresco = out["refresh_token"].(string)
	s.sql(t, `DELETE FROM jigd_cortes`)
	return s
}

// renueva pide un token nuevo y da su `iat` y su alcance.
func (s *sesionDeBeto) renueva(t *testing.T) (int64, string) {
	t.Helper()
	got, out := s.refresh(t, s.m, "jig", s.refresco)
	if got != 200 {
		t.Fatalf("renovar: %d %v", got, out)
	}
	s.refresco = out["refresh_token"].(string)
	c := jwtClaims(t, out)
	scope, _ := c["scope"].(string)
	return int64(c["iat"].(float64)), scope
}

func (s *sesionDeBeto) manda(t *testing.T) {
	t.Helper()
	if err := (&cortejigd.Cortes{DB: s.pl, JigD: s.jigd}).Pasar(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func alEmpezarUnSegundo() int64 {
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + 20*time.Millisecond)))
	return time.Now().Unix()
}

func TestRenovarTrasCambiarElRol(t *testing.T) {
	for _, caso := range []struct {
		nombre  string
		mandado bool // el corte ya salió cuando se pide el token
	}{{"corte mandado en este segundo", true}, {"corte por mandar", false}} {
		t.Run(caso.nombre, func(t *testing.T) {
			s := entraBeto(t)
			if _, scope := s.renueva(t); !strings.Contains(scope, "project:jig:land") {
				t.Fatalf("control: %q", scope)
			}
			alEmpezarUnSegundo()
			s.role(t, "beto", s.jig, "reader")
			s.sql(t, `INSERT INTO jigd_cortes (sub) VALUES ('beto')`)
			var iat int64
			var scope string
			if caso.mandado {
				s.manda(t)
				iat, scope = s.renueva(t)
			} else {
				enviado := make(chan struct{})
				go func() {
					defer close(enviado)
					time.Sleep(1200 * time.Millisecond) // sale en otro segundo que el de la petición
					s.manda(t)
				}()
				iat, scope = s.renueva(t)
				<-enviado
			}
			if before := s.jigd.de("beto"); before == 0 || iat < before {
				t.Errorf("el token nuevo no vale: iat %d, corte %d", iat, before)
			}
			if strings.Contains(scope, "project:jig:land") || !strings.Contains(scope, "project:jig:read") {
				t.Errorf("alcance: %q", scope)
			}
		})
	}
}

func TestElCorteAlcanzaLoFirmadoEnSuSegundo(t *testing.T) {
	s := entraBeto(t)
	for intento := 1; ; intento++ {
		s.sql(t, `DELETE FROM jigd_cortes`)
		alEmpezarUnSegundo()
		iat, _ := s.renueva(t)
		s.sql(t, `INSERT INTO jigd_cortes (sub) VALUES ('beto')`)
		s.manda(t)
		before := s.jigd.de("beto")
		if iat >= before {
			t.Fatalf("lo firmado antes sigue valiendo: iat %d, corte %d", iat, before)
		}
		if before == iat+1 { // firmado y cortado en el mismo segundo, que es lo que se mira
			return
		}
		if intento == 3 {
			t.Fatalf("no cayeron en el mismo segundo: iat %d, corte %d", iat, before)
		}
	}
}

func TestRenovarSinCambiosPropiosNoEspera(t *testing.T) {
	s := entraBeto(t)
	for _, apunte := range []string{"", `INSERT INTO jigd_cortes (sub) VALUES ('carla')`} {
		if apunte != "" {
			s.sql(t, apunte)
		}
		pedido := alEmpezarUnSegundo()
		if iat, _ := s.renueva(t); iat != pedido {
			t.Errorf("%q: firmado en %d, pedido en %d", apunte, iat, pedido)
		}
	}
}
