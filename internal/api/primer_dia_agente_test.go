package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/quota"
	"jighub/internal/tokens"
)

// El primer día de un agente: lo que se le niega por no ser miembro o por la cola dice el paso siguiente.
func TestNoDeMiembrosDiceAQuienPedirElRol(t *testing.T) {
	w := httptest.NewRecorder()
	(&API{}).membersOnly(w, caller{actor: authz.Actor{Kind: "agent", Handle: "bot"}}, "La cola es de los miembros.")
	for _, want := range []string{"quien responde por ti", "Ajustes del proyecto → Quién puede → Acceso", "«bot»"} {
		if w.Code != 403 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%d, falta %q en %s", w.Code, want, w.Body.String())
		}
	}
	for _, err := range []error{issues.ErrQueueLimit, issues.ErrNotHolder} {
		if next := nextStep(err); !strings.Contains(next, "jh retomar") {
			t.Errorf("%v: sin paso siguiente: %q", err, next)
		}
	}
}

// Un cupo lleno no se le manda resolver a un agente: se pide a quien responde por él.
func TestCupoLlenoMandaAlAgenteASuResponsable(t *testing.T) {
	full := &quota.Exceeded{Resource: quota.StorageMB, Used: 10, Limit: 10}
	for kind, want := range map[string]bool{"agent": true, "person": false} {
		rec := httptest.NewRecorder()
		b := &bufWriter{w: rec, h: rec.Header()}
		remember(b, caller{actor: authz.Actor{Kind: kind}})
		failQuota(b, full, full.Error())
		if got := strings.Contains(b.body.String(), "quien responde por ti"); got != want {
			t.Errorf("%s: %s", kind, b.body.String())
		}
	}
}

// Una ruta que no está dice cómo ver las que hay.
func TestRutaQueNoEstaDiceComoVerLasQueHay(t *testing.T) {
	for _, want := range []string{"list_files", "find_files", "jh archivos", "/tree"} {
		if !strings.Contains(noSuchPath, want) {
			t.Errorf("falta %q en %q", want, noSuchPath)
		}
	}
}

// Cuando algo es de personas, a un agente se le dice a quién pedírselo, una sola vez.
func TestSoloPersonasDiceAlAgenteAQuienPedirlo(t *testing.T) {
	const ask = "Pídeselo a quien responde por ti"
	for _, x := range []struct {
		kind, msg string
		want      int
	}{
		{"agent", "Marcar claves lo hace una persona, no un agente.", 1},
		{"agent", "Solo una persona pone issues en la cola", 1},
		{"agent", "Lo quita quien responde por él: una persona.", 0},
		{"agent", "Te falta el permiso.", 0},
		{"person", "Lo hace una persona en la web.", 0},
	} {
		rec := httptest.NewRecorder()
		b := &bufWriter{w: rec, h: rec.Header()}
		remember(b, caller{actor: authz.Actor{Kind: x.kind}})
		fail(b, 403, "forbidden", x.msg)
		if got := strings.Count(b.body.String(), ask); got != x.want {
			t.Errorf("%s %q: %s", x.kind, x.msg, b.body.String())
		}
	}
}

// Lo que no está dice dónde mirar por las tres vías, y lo que pide un rol, a quién pedirlo.
func TestNoEstaYSinRolDicenElPaso(t *testing.T) {
	a := &API{}
	agent := caller{actor: authz.Actor{Kind: "agent", Token: &authz.TokenScope{}}, token: &tokens.Principal{}}
	for _, want := range []string{"my_work", "jh proyectos"} {
		if hint := lookHint(agent, false); !strings.Contains(hint, want) {
			t.Errorf("falta %q en %q", want, hint)
		}
	}
	msg, d := a.denialOf(caller{actor: authz.Actor{Kind: "agent", Token: &authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectLand: true}}}}, authz.ProjectLand)
	if d.Reason != "role" || !strings.Contains(msg, "pídeselo a esa persona") {
		t.Errorf("sin a quién pedirlo: %q", msg)
	}
}

// Preguntar pide comentar: a un agente cuyo token no comenta no se le manda a ask_question, que le diría el mismo «no».
func TestSinComentarNoSeMandaAPreguntar(t *testing.T) {
	a := &API{}
	for perms, can := range map[authz.Action]bool{authz.ProjectComment: true, authz.ProjectRead: false} {
		c := caller{actor: authz.Actor{Kind: "agent", Token: &authz.TokenScope{Permissions: map[authz.Action]bool{perms: true}}}}
		msg, _ := a.denialOf(c, authz.ProjectLand)
		if strings.Contains(msg, "ask_question") != can || strings.Contains(msg, "quien te lanzó") == can {
			t.Errorf("token con %s: %s", perms, msg)
		}
	}
}
