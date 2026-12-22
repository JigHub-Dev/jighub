package tokens_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo que jighub ya cerró y jig todavía no, no entra en ningún token; al confirmarse el cierre vuelve a entrar.
func TestCierrePendienteNoEntraEnElToken(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	nombra := func() bool {
		scopes, err := x.ex.ProjectScopes(ctx, authz.ActorOf(x.person))
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(scopes, func(s string) bool { return strings.HasPrefix(s, "project:cerrado:") })
	}
	// El alta privada queda por comprobar en jig, y eso no la saca del token.
	if ok, err := x.q.IsClosePending(ctx, "cerrado"); err != nil || !ok {
		t.Fatalf("alta privada sin apunte: %v %v", ok, err)
	}
	if !nombra() {
		t.Fatal("con su rol entra")
	}
	// Lo apunta la base al dejar de ser público.
	for _, v := range []string{"public", "private"} {
		if _, err := x.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: x.priv.ID, Visibility: v}); err != nil {
			t.Fatal(err)
		}
	}
	if nombra() {
		t.Fatal("pendiente de cerrar: fuera")
	}
	seen, err := x.q.PendingCloseVersion(ctx, "cerrado")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.q.DeletePendingClose(ctx, store.DeletePendingCloseParams{JigdProject: "cerrado", Version: seen}); err != nil {
		t.Fatal(err)
	}
	if !nombra() {
		t.Fatal("confirmado el cierre, vuelve")
	}
}
