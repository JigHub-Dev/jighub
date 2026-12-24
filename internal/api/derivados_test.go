package api_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// jigSinCopias es un jig al que no debería llegar ninguna copia: todo lo de esta prueba se niega antes.
type jigSinCopias struct{ t *testing.T }

func (j jigSinCopias) CopyProject(context.Context, jigd.CopyInput) (jigd.Copied, error) {
	j.t.Error("se pidió una copia a jig sin permiso")
	return jigd.Copied{}, jigd.ErrUnavailable
}

func (j jigSinCopias) ProjectInfo(context.Context, string) (jigd.Info, error) {
	return jigd.Info{}, jigd.ErrUnavailable
}

func (j jigSinCopias) ProjectList(context.Context) (jigd.ProjectList, error) {
	return jigd.ProjectList{}, nil
}

func TestAgenteNoDerivaNiTraeSinPermisoNiDeOtroDueno(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	f.a.SetForks(api.ForkTools{Jig: jigSinCopias{t}, Props: &proposals.Service{}})
	f.maintains(t, f.bot, f.priv)
	ajeno, err := f.acc.CreateAgent(context.Background(), f.caller(f.beto), accounts.AgentInput{Handle: "claude-beto"})
	if err != nil {
		t.Fatal(err)
	}

	soloLee := f.token(t, f.bot, f.ana, authz.ProjectRead)
	sinCrear := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	soloLeeYCrea := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectCreate)
	// Ana es contribuidora de la organización: ni con el permiso en el token crea su agente donde ella no puede.
	masQueAna := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectCreate)
	deOtro := f.token(t, ajeno, f.beto, authz.ProjectRead, authz.ProjectLand, authz.ProjectCreate)

	const cerrado, abierto = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	for _, c := range []struct {
		que, method, path, token, body string
		code                           int
	}{
		{"derivar un privado sin project.land", "POST", cerrado + "/forks", soloLeeYCrea, `{"slug":"copia"}`, 403},
		{"derivar sin project.create", "POST", cerrado + "/forks", sinCrear, `{"slug":"copia"}`, 403},
		{"derivar un público sin project.create", "POST", abierto + "/forks", soloLee, `{"slug":"copia"}`, 403},
		{"derivar donde quien responde no puede crear", "POST", cerrado + "/forks", masQueAna, `{"slug":"copia"}`, 403},
		{"derivar lo que su dueño no ve", "POST", cerrado + "/forks", deOtro, `{"slug":"copia"}`, 404},
		{"ver lo nuevo sin project.land", "GET", cerrado + "/upstream", soloLee, "", 403},
		{"traer sin project.land", "POST", cerrado + "/upstream", soloLee, `{"from":1,"to":2}`, 403},
		{"ver lo nuevo desde otra cuenta", "GET", cerrado + "/upstream", deOtro, "", 404},
		{"traer desde otra cuenta", "POST", cerrado + "/upstream", deOtro, `{"from":1,"to":2}`, 404},
	} {
		if code, o, _ := f.send(c.method, c.path, c.token, c.body); code != c.code {
			t.Errorf("%s: %d %v, se esperaba %d", c.que, code, o, c.code)
		}
	}
	// Quien nombra una organización donde no puede se entera de dónde sí; aquí, en ninguna.
	if _, o, _ := f.send("POST", cerrado+"/forks", masQueAna, `{"slug":"copia"}`); !strings.Contains(fmt.Sprint(o), "ninguna de tus organizaciones") {
		t.Errorf("sin guía de destino: %v", o)
	}
	// Quien no está en ninguna organización no tiene un problema de token: no hay dónde dejar el derivado y se dice qué hacer.
	sinOrg, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	suelto := f.token(t, sinOrg, sinOrg, authz.ProjectRead, authz.ProjectCreate)
	for _, body := range []string{`{"org":"fuera","slug":"copia"}`, `{"slug":"copia"}`} {
		if _, o, _ := f.send("POST", abierto+"/forks", suelto, body); !strings.Contains(fmt.Sprint(o), "No eres miembro de ninguna organización") {
			t.Errorf("sin organización %s: %v", body, o)
		}
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM projects").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("no debía crearse ningún proyecto: hay %d", n)
	}
}

// jigAnota apunta el nombre de cada copia que se le pide y no contesta: basta para ver en qué organización iba a quedar.
type jigAnota struct {
	jigSinCopias
	pedidas []string
}

func (j *jigAnota) CopyProject(_ context.Context, in jigd.CopyInput) (jigd.Copied, error) {
	j.pedidas = append(j.pedidas, in.As)
	return jigd.Copied{}, jigd.ErrUnavailable
}

// Sin `org`, el derivado de un público va al espacio personal de quien lo pide. Un privado, quien no tiene espacio y un agente
// (aunque quien responde por él lo tenga) se quedan en la organización del original, con el permiso de siempre.
func TestDerivarSinDestinoVaAlEspacioPersonal(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	jig := &jigAnota{jigSinCopias: jigSinCopias{t}}
	f.a.SetForks(api.ForkTools{Jig: jig, Cloud: true, Props: &proposals.Service{}})
	f.acc.OpenOrgCreation = true
	if err := f.acc.CreatePersonalSpace(context.Background(), f.ana, "203.0.113.1"); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectCreate}
	ana, beto, bot := f.token(t, f.ana, f.ana, perms...), f.token(t, f.beto, f.beto, perms...), f.token(t, f.bot, f.ana, perms...)
	for _, c := range []struct {
		que, path, token, body string
		code                   int
	}{
		{"privado", "/api/v1/projects/acme/cerrado/forks", ana, `{"slug":"uno"}`, 403},
		{"sin espacio", "/api/v1/projects/acme/abierto/forks", beto, `{"slug":"dos"}`, 403},
		{"agente", "/api/v1/projects/acme/abierto/forks", bot, `{"slug":"tres"}`, 403},
		{"con espacio", "/api/v1/projects/acme/abierto/forks", ana, `{"slug":"cuatro"}`, 503},
	} {
		if code, o, _ := f.send("POST", c.path, c.token, c.body); code != c.code {
			t.Errorf("%s: %d %v, se esperaba %d", c.que, code, o, c.code)
		}
	}
	if want := []string{"ana.cuatro"}; !slices.Equal(jig.pedidas, want) {
		t.Errorf("copias pedidas a jig: %v, se esperaba %v", jig.pedidas, want)
	}
}
