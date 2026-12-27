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

// ServesCodeSearch contra un `jighubd` real (JIGHUB_E2E_JIGD): encendido por la red, apagado y por el socket.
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
	ask := func(on bool) (net, socket bool) {
		t.Helper()
		var opts []jigdtest.Option
		if on {
			opts = append(opts, jigdtest.Env("JIGHUBD_CODE_SEARCH=true"))
		}
		jd, public, cert := netJigd(t, keys, opts...)
		c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: scopedAuth{keys: keys, aud: public, ana: ana, grant: func(asked string) string { return asked }}})
		if err != nil {
			t.Fatal(err)
		}
		if net, err = c.ServesCodeSearch(ctx); err != nil {
			t.Fatal("por la red: ", err)
		}
		if socket, err = jigd.New(jd.Socket).ServesCodeSearch(ctx); err != nil {
			t.Fatal("por el socket: ", err)
		}
		return net, socket
	}
	if net, socket := ask(false); net || socket {
		t.Fatalf("apagado: por la red %v, por el socket %v", net, socket)
	}
	net, socket := ask(true)
	if !net {
		t.Skip("el binario de JIGHUB_E2E_JIGD no busca código: hace falta un jighubd") // idioma: no: ayuda de las pruebas
	}
	if socket {
		t.Fatal("por el socket también se atiende: el remedio de la salud (OrgGSaludBuscadorRemedio) ya no es verdad")
	}
}
