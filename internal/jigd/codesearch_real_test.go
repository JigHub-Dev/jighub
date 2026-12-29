package jigd_test

import (
	"context"
	"crypto/rand"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// ServesCodeSearch contra un `jighubd` real (JIGHUB_E2E_JIGD): por la red sí y por el socket no.
func TestRealServesCodeSearch(t *testing.T) {
	jigdtest.Binary(t)
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	keys, err := tokens.NewKeyring(ctx, q, secret)
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: scopedAuth{keys: keys, aud: public, ana: ana, grant: func(asked string) string { return asked }}})
	if err != nil {
		t.Fatal(err)
	}
	net, err := c.ServesCodeSearch(ctx)
	if err != nil {
		t.Fatal("por la red: ", err)
	}
	if !net {
		t.Skip("el binario de JIGHUB_E2E_JIGD no busca código: hace falta un jighubd") // idioma: no: ayuda de las pruebas
	}
	socket, err := jigd.New(jd.Socket).ServesCodeSearch(ctx)
	if err != nil {
		t.Fatal("por el socket: ", err)
	}
	if socket {
		t.Fatal("por el socket también se atiende: el remedio de la salud (OrgGSaludBuscadorRemedio) ya no es verdad")
	}
}
