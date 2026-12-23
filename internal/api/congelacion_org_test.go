package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/store"
)

// Congelar toda la organización por la API: un dueño con org.freeze marcado; ni sin la marca ni la cuenta de un agente.
func TestCongelarLaOrganizacionPorLaAPI(t *testing.T) {
	f := setup(t)
	f.a.SetFreeze(congelacion.New(f.pool, authz.New(f.q)))
	const path = "/api/v1/orgs/acme/freezes"
	body := `{"ends_at":"` + time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339) + `","reason":"cierre"}` // una ventana dura como mucho 92 días
	role := func(u store.User, r authz.Role) {
		t.Helper()
		if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: string(r)}); err != nil {
			t.Fatal(err)
		}
	}
	role(f.ana, authz.RoleOwner)
	if code, obj, _ := f.send("POST", path, f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectSettings), body); code != 403 {
		t.Fatalf("sin org.freeze: %d %v", code, obj)
	}
	// Un agente no es de la organización porque lo sea quien responde por él; siéndolo, tampoco congela.
	agent := f.token(t, f.bot, f.ana, authz.OrgFreeze)
	if code, obj, _ := f.send("POST", path, agent, body); code != 404 {
		t.Fatalf("un agente que no es de la organización: %d %v", code, obj)
	}
	role(f.bot, authz.RoleMaintainer)
	if code, obj, _ := f.send("POST", path, agent, body); code != 403 {
		t.Fatalf("un agente: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", path, f.token(t, f.beto, f.beto, authz.OrgFreeze, authz.OrgRead), body); code != 403 {
		t.Fatalf("quien no es dueño: %d %v", code, obj)
	}
	out, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", path, f.token(t, out, out, authz.OrgFreeze, authz.OrgRead), body); code != 404 {
		t.Fatalf("alguien de fuera: %d %v", code, obj)
	}
	owner := f.token(t, f.ana, f.ana, authz.OrgFreeze, authz.OrgRead)
	code, obj, _ := f.send("POST", path, owner, body)
	if code != 201 || obj["projects"].(float64) < 1 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	id := obj["id"].(string)
	if code, obj, _ = f.send("DELETE", path+"/"+id, owner, ""); code != 204 {
		t.Fatalf("quitar: %d %v", code, obj)
	}
	if code, _, data := f.send("GET", path, owner, ""); code != 200 || len(data) != 0 {
		t.Fatalf("tras quitarla: %d %v", code, data)
	}
}
