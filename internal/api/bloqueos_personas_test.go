package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
)

func init() {
	const web = "la propia cuenta, de una persona"
	escrituras["PUT /api/v1/user/blocks/{user}"] = struct{ api, web string }{"user.blocks", web}
	escrituras["DELETE /api/v1/user/blocks/{user}"] = struct{ api, web string }{"user.blocks", web}
}

// Cada persona ve y cambia sus bloqueos: otra cuenta no los ve ni los quita, y un agente no puede.
func TestBloqueosSoloLosPropios(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.a.SetCommunity(api.CommunityTools{Com: community.New(m.pool, m.q)})
	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.UserBlocks)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.UserBlocks)
	plain := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.UserRead, authz.UserCommunity)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserBlocks)

	const route = "/api/v1/user/blocks"
	list := func(token string) string {
		t.Helper()
		code, obj, _ := m.send("GET", route, token, "")
		if code != http.StatusOK {
			t.Fatalf("listar: %d %v", code, obj)
		}
		b, err := json.Marshal(obj["blocks"])
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	blocked := func() bool {
		t.Helper()
		got, err := community.New(m.pool, m.q).Blocked(ctx, m.ana, m.mara)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	for _, who := range []string{plain, bot} {
		for _, x := range [][2]string{{"GET", route}, {"PUT", route + "/mara"}, {"DELETE", route + "/mara"}} {
			if code, obj, _ := m.send(x[0], x[1], who, ""); code != http.StatusForbidden {
				t.Fatalf("%v sin poder: %d %v", x, code, obj)
			}
		}
	}
	if blocked() {
		t.Fatal("se bloqueó sin permiso")
	}

	if code, obj, _ := m.send("PUT", route+"/mara", ana, ""); code != http.StatusOK || obj["blocked"] != true {
		t.Fatalf("bloquear: %d %v", code, obj)
	}
	if !blocked() || !strings.Contains(list(ana), `"handle":"mara"`) {
		t.Fatalf("no quedó el bloqueo: %s", list(ana))
	}

	// Otra cuenta no lo ve, y quitar «el mismo» desde la suya no toca el ajeno.
	if got := list(beto); got != "[]" {
		t.Fatalf("Beto ve los bloqueos de Ana: %s", got)
	}
	m.send("DELETE", route+"/mara", beto, "")
	if !blocked() {
		t.Fatal("Beto quitó el bloqueo de Ana")
	}
	// Ni la persona bloqueada lo ve en su lista.
	if got := list(m.token(t, m.mara, m.mara, authz.UserBlocks)); got != "[]" {
		t.Fatalf("la bloqueada ve el bloqueo: %s", got)
	}

	if code, obj, _ := m.send("PUT", route+"/ana", ana, ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("bloquearse a sí misma: %d %v", code, obj)
	}
	if code, obj, _ := m.send("PUT", route+"/nadie-con-este-nombre", ana, ""); code != http.StatusNotFound {
		t.Fatalf("cuenta que no existe: %d %v", code, obj)
	}
	if code, obj, _ := m.send("DELETE", route+"/mara", ana, ""); code != http.StatusOK || obj["blocked"] != false || blocked() {
		t.Fatalf("desbloquear: %d %v", code, obj)
	}
}
