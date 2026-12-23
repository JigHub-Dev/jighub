package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/comprobar"
	"jighub/internal/store"
)

func TestCorreoDePruebaSoloAQuienAdministraYASuDireccion(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	var destinos []string
	e.srv.SetMailTest(func(_ context.Context, to string) []comprobar.Resultado {
		destinos = append(destinos, to)
		return []comprobar.Resultado{{Estado: comprobar.Bien, Nombre: "Correo de prueba", Detalle: "enviado"}}
	})
	if res := e.post(t, "/admin/correo/probar", url.Values{"destino": {"otra@ejemplo.com"}}, nil); res.Code != 404 {
		t.Fatalf("sin administrar: %d", res.Code)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	res := e.post(t, "/admin/correo/probar", url.Values{"destino": {"otra@ejemplo.com"}}, nil)
	if res.Code != 200 {
		t.Fatalf("la administradora: %d %s", res.Code, res.Body)
	}
	quiere := ""
	if ana.Email != nil {
		quiere = *ana.Email
	}
	if (quiere == "" && len(destinos) != 0) || (quiere != "" && (len(destinos) != 1 || destinos[0] != quiere)) {
		t.Errorf("destinos: %v, el de la cuenta %q", destinos, quiere)
	}
}
