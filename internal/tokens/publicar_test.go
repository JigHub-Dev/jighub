package tokens_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// age envejece todas las claves a la vez: el orden entre ellas no cambia.
func age(t *testing.T, e *env, d time.Duration) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), "UPDATE signing_keys SET created_at = created_at - make_interval(secs => $1)", d.Seconds()); err != nil {
		t.Fatal(err)
	}
}

// signsWith relee la base (JWKS siempre lee) y dice con qué clave se firma.
func signsWith(t *testing.T, k *tokens.Keyring) string {
	t.Helper()
	k.JWKS(context.Background())
	kid, _, err := k.Active(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return kid
}

func published(k *tokens.Keyring) map[string]bool {
	out := map[string]bool{}
	for _, j := range k.JWKS(context.Background()).Keys {
		out[j.Kid] = true
	}
	return out
}

// Una clave nueva se publica antes de firmar con ella; rotar otra vez dentro del plazo sigue firmando con la que jigd ya conoce.
func TestSePublicaAntesDeFirmar(t *testing.T) {
	ctx := context.Background()
	e := &env{pool: dbtest.Pool(t)}
	e.q = store.New(e.pool)
	k, err := tokens.NewKeyring(ctx, e.q, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	first := signsWith(t, k) // instalación nueva: no hay otra, firma la recién creada
	age(t, e, time.Hour)
	second, err := k.Rotate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := signsWith(t, k); got != first || !published(k)[second] {
		t.Fatalf("recién rotada firma la anterior y publica la nueva: %s", got)
	}
	third, err := k.Rotate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := signsWith(t, k); got != first || !published(k)[third] {
		t.Fatalf("dos rotaciones seguidas: sigue la que jigd conoce, salió %s", got)
	}
	age(t, e, tokens.KeyActivateAfter+time.Minute)
	if got := signsWith(t, k); got != third {
		t.Fatalf("pasado el plazo firma la última: %s", got)
	}
}

// La rotación automática mira la edad de la clave actual, no la de la que todavía firma: si no, rotaría en cada pasada.
func TestRotacionAutomaticaNoSeRepite(t *testing.T) {
	ctx := context.Background()
	e := &env{pool: dbtest.Pool(t)}
	e.q = store.New(e.pool)
	k, err := tokens.NewKeyring(ctx, e.q, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	age(t, e, tokens.KeyMaxAge+time.Hour)
	k.JWKS(ctx)
	if rotated, err := k.RotateIfOld(ctx); err != nil || !rotated {
		t.Fatalf("vieja: %v %v", rotated, err)
	}
	if rotated, err := k.RotateIfOld(ctx); err != nil || rotated {
		t.Fatalf("repetida: %v %v", rotated, err)
	}
}

// Clave comprometida: firma la nueva al momento y no queda publicada ninguna otra, tampoco las ya retiradas.
func TestRotarYa(t *testing.T) {
	ctx := context.Background()
	e := &env{pool: dbtest.Pool(t)}
	e.q = store.New(e.pool)
	k, err := tokens.NewKeyring(ctx, e.q, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Rotate(ctx); err != nil {
		t.Fatal(err)
	}
	kid, err := k.RotateNow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := signsWith(t, k); got != kid {
		t.Fatalf("firma %s", got)
	}
	if p := published(k); len(p) != 1 || !p[kid] {
		t.Fatalf("publicadas: %v", p)
	}
}
