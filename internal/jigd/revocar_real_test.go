package jigd_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"lukechampine.com/blake3"

	"jighub/internal/authz"
	"jighub/internal/cortejigd"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// emitidoUnaVez devuelve siempre el primer token de cada alcance: es lo que ya estaba entregado cuando se quita el acceso.
type emitidoUnaVez struct {
	auth jigd.Auth
	mu   sync.Mutex
	tok  map[string]string
}

func (a *emitidoUnaVez) Token(ctx context.Context, r jigd.TokenRequest) (string, time.Time, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if tok, ok := a.tok[r.Scope]; ok {
		return tok, time.Now().Add(time.Minute), nil
	}
	tok, exp, err := a.auth.Token(ctx, r)
	if err == nil {
		a.tok[r.Scope] = tok
	}
	return tok, exp, err
}

// Contra un jigd real y con el emisor de jighub: revocar corta una subida a medias sin dejar nada, el token siguiente vale, y la
// cuarentena pone y quita solo su ventana.
func TestRealRevocarYCuarentena(t *testing.T) {
	jigdtest.Binary(t)
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	jd.Create("e2e", map[string]string{"a.txt": "a\n"})

	client := func(auth jigd.Auth) *jigd.Client {
		c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: auth})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	issuer := &jigdauth.Issuer{Iss: "https://jighub.e2e.test", Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	server := client(issuer)
	if !(&cortejigd.Cortes{JigD: server}).Puede(ctx) {
		t.Skip("este jigd no tiene token_revoke")
	}
	person := scopedAuth{keys: keys, aud: public, ana: ana, grant: func(asked string) string { return asked }}
	held := client(&emitidoUnaVez{auth: person, tok: map[string]string{}})

	content := bytes.Repeat([]byte("x"), 3<<20)
	sum := blake3.Sum256(content)
	part := func(c *jigd.Client, from, to int) error {
		return c.Call(ctx, "blob_put", map[string]any{"project": "e2e", "hash": hex.EncodeToString(sum[:]), "offset": from,
			"data": content[from:to], "last": to == len(content)}, nil)
	}
	if err := part(held, 0, 2<<20); err != nil {
		t.Fatalf("la primera parte: %v", err)
	}
	if err := cortejigd.Revocar(ctx, server, cortejigd.Corte{Sub: "ana"}); err != nil {
		t.Fatalf("revocar: %v", err)
	}
	var je *jigd.Error
	if err := part(held, 2<<20, len(content)); !errors.As(err, &je) || je.Code != "Unauthenticated" {
		t.Fatalf("la segunda parte con el token ya emitido: %v", err)
	}
	if err := server.Call(ctx, "cat", map[string]any{"project": "e2e", "path": "big.bin"}, nil); err == nil {
		t.Error("entró lo que se cortó a medias")
	}
	// J4 sin anunciar: no se envía nada, que cortaría la cuenta entera.
	time.Sleep(2 * time.Second) // `iat` va en segundos y el corte alcanza el segundo siguiente
	fresh := client(person)
	if err := part(fresh, 0, 2<<20); err != nil {
		t.Fatalf("el token emitido después: %v", err)
	}
	if err := cortejigd.Revocar(ctx, server, cortejigd.Corte{Sub: "ana", Proyecto: "e2e"}); errors.Is(err, cortejigd.ErrSinCorteFino) {
		if err := part(fresh, 0, 2<<20); err != nil {
			t.Errorf("se cortó de más: %v", err)
		}
	} else if err != nil {
		t.Fatalf("corte de un proyecto: %v", err)
	}

	if on, err := server.FreezeWindows(ctx); err != nil || !on {
		t.Skipf("este jigd no congela: %v", err)
	}
	sys := authz.AsSystem(ctx)
	other, err := server.SetFreeze(sys, "e2e", jigd.JigFreeze{FromMs: time.Now().UnixMilli(), UntilMs: time.Now().Add(time.Hour).UnixMilli(), Reason: "entrega"})
	if err != nil {
		t.Fatal(err)
	}
	reasons := func() (out []string) {
		t.Helper()
		list, err := server.Freezes(sys, "e2e")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range list {
			out = append(out, f.Reason)
		}
		slices.Sort(out)
		return out
	}
	for range 2 {
		if err := server.SyncQuarantine(ctx, "e2e", true); err != nil {
			t.Fatal(err)
		}
	}
	if got := reasons(); !slices.Equal(got, []string{other.Reason, jigd.QuarantineReason}) {
		t.Fatalf("en cuarentena: %v", got)
	}
	if err := server.SyncQuarantine(ctx, "e2e", false); err != nil {
		t.Fatal(err)
	}
	if got := reasons(); !slices.Equal(got, []string{"entrega"}) {
		t.Errorf("al salir: %v", got)
	}
}
