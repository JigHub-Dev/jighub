package tokens_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Durante una actualización hay dos procesos: rotar a la vez nunca deja sin clave activa, y el JWKS de uno publica la del otro.
func TestRotarEnDosProcesos(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	master := make([]byte, 32)
	a, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	b, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		for _, k := range []*tokens.Keyring{a, b} {
			wg.Go(func() {
				if _, err := k.Rotate(ctx); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	nuevo, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := nuevo.Active(ctx); err != nil {
		t.Fatal(err)
	}
	kid, err := b.Rotate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range a.JWKS(ctx).Keys {
		if j.Kid == kid {
			return
		}
	}
	t.Fatal("el otro proceso no publica la clave nueva")
}

// Ataque: un emisor que no pregunta a authz pide firma para quien ya no tiene a nadie que responda por él.
func TestMintNoFirmaSinQuienResponda(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	claims := func(u store.User) tokens.Claims {
		c := tokens.AccountClaims(ctx, x.q, u)
		c.Iss, c.Aud, c.ClientID, c.Scope = issuer, aud, "nuevo-emisor", "project:cerrado:land"
		return c
	}
	sign := func(c tokens.Claims, backer uuid.UUID) error {
		_, _, err := x.keys.Mint(ctx, c, backer, time.Now())
		return err
	}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, tokens.ErrNobody) {
			t.Errorf("%s: se esperaba ErrNobody, salió %v", what, err)
		}
	}
	if err := sign(claims(x.person), uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if err := sign(claims(x.agent), uuid.Nil); err != nil {
		t.Fatal(err)
	}
	ghost := claims(x.person)
	ghost.UID = uuid.NewString()
	refused("cuenta que no existe", sign(ghost, uuid.Nil))
	nameless := claims(x.person)
	nameless.UID = ""
	refused("sin cuenta y sin ser el servicio", sign(nameless, uuid.Nil))

	bot, err := x.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "casa", DisplayName: "casa", ResponsibleOrgID: &x.org.ID})
	if err != nil {
		t.Fatal(err)
	}
	refused("agente de organización sin quien lo pida", sign(claims(bot), uuid.Nil))
	refused("agente de organización pedido por quien no la administra", sign(claims(bot), x.other.ID))

	if _, err := x.pool.Exec(ctx, "UPDATE users SET disabled_at = now() WHERE id = $1", x.person.ID); err != nil {
		t.Fatal(err)
	}
	refused("persona desactivada", sign(claims(x.person), uuid.Nil))
	refused("agente de una persona desactivada", sign(claims(x.agent), uuid.Nil))
}

// Solo Mint firma: un emisor nuevo dentro del paquete que llamase a la firma por su cuenta se saltaría la comprobación.
func TestSoloMintFirma(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "jws.go" || f == "jwt.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "signEd25519(") {
			t.Errorf("%s firma sin pasar por Keyring.Mint", f)
		}
	}
}
