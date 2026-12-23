package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
)

// Pedir un pase no deja entrar nada; lo aprueba en la web otra persona que administra, y solo entonces vale.
func TestPedirUnPase(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	freeze := congelacion.New(f.pool, authz.New(f.q))
	f.a.SetFreeze(freeze)
	w, err := freeze.Create(ctx, f.caller(f.ana), f.priv, congelacion.Input{Ends: time.Now().Add(2 * time.Hour), Reason: "entrega"})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/cerrado/freezes"
	token := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	code, obj, _ := f.send("POST", base+"/"+w.ID.String()+"/pass-requests", token, `{"reason":"arreglo urgente"}`)
	if code != 201 {
		t.Fatalf("pedir: %d %v", code, obj)
	}
	id := obj["id"].(string)
	// Pedido no es abierto.
	list, err := freeze.List(ctx, f.priv.ID)
	if err != nil || len(list) != 1 || len(list[0].Passes) != 0 {
		t.Fatalf("un pase pedido no vale: %v %+v", err, list)
	}
	if code, obj, _ = f.send("POST", base+"/"+w.ID.String()+"/pass-requests", token, `{"reason":"otra vez"}`); code != 409 {
		t.Fatalf("repetido: %d %v", code, obj)
	}
	asked, err := freeze.Requests(ctx, f.priv.ID)
	if err != nil || len(asked) != 1 || asked[0].ID.String() != id {
		t.Fatalf("peticiones: %v %+v", err, asked)
	}
	// Nadie se aprueba a sí mismo.
	if _, err := freeze.ApprovePass(ctx, f.caller(f.ana), f.priv, asked[0].ID); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("aprobarse: %v", err)
	}
	if code, obj, _ = f.send("DELETE", base+"/pass-requests/"+id, token, ""); code != 204 {
		t.Fatalf("retirar: %d %v", code, obj)
	}
}
