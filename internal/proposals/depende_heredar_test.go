package proposals_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Repartir no suelta una dependencia: las partes y lo que queda no se unen antes que aquello de lo que dependía la original, y
// quien propuso no quita de ninguna la que puso quien puede unir.
func TestRepartirHeredaDependencias(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	first, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Antes", Files: []proposals.FileInput{text("docs/antes.md", "antes\n")}})
	if err != nil {
		t.Fatal(err)
	}
	orig, err := svc.Create(ctx, p, ana, threeFiles())
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddDependency(ctx, p, carmen, orig.Number, first.Number); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Split(ctx, p, ana, orig.Number, proposals.SplitInput{Version: 1, Groups: groups("README.md", "lib/")})
	if err != nil {
		t.Fatal(err)
	}
	before := len(fj.lands)
	for _, n := range []int{res.Into[0].Number, res.Into[1].Number, orig.Number} {
		if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, n, revOf(ctx, svc, p, n)); !proposals.IsUserError(err) || len(fj.lands) != before {
			t.Fatalf("#%d se unió o llegó a jig: %v", n, err)
		}
		if err := svc.RemoveDependency(ctx, p, ana, n, first.Number); !proposals.IsUserError(err) {
			t.Fatalf("#%d: quien propuso quitó la de quien puede unir (%v)", n, err)
		}
	}
}

// Quien esperaba a la repartida espera también a las partes: unir lo poco que quedó en la original no la suelta.
func TestRepartirNoSueltaALaQueEsperaba(t *testing.T) {
	for name, paths := range map[string][]string{"queda algo": {"README.md", "lib/"}, "se cierra": {"README.md", "main.go", "lib/"}} {
		t.Run(name, func(t *testing.T) {
			ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
			setRole(t, store.New(pool), p, carmen, "maintainer")
			orig, err := svc.Create(ctx, p, ana, threeFiles())
			if err != nil {
				t.Fatal(err)
			}
			waiter, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Después", Files: []proposals.FileInput{text("docs/despues.md", "después\n")}})
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.AddDependency(ctx, p, carmen, waiter.Number, orig.Number); err != nil {
				t.Fatal(err)
			}
			res, err := svc.Split(ctx, p, ana, orig.Number, proposals.SplitInput{Version: 1, Groups: groups(paths...)})
			if err != nil {
				t.Fatal(err)
			}
			if !res.Closed {
				if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, orig.Number, revOf(ctx, svc, p, orig.Number)); err != nil {
					t.Fatal(err)
				}
			}
			before := len(fj.lands)
			if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, waiter.Number, revOf(ctx, svc, p, waiter.Number)); !proposals.IsUserError(err) || len(fj.lands) != before {
				t.Fatalf("se unió o llegó a jig: %v", err)
			}
			deps, err := svc.Dependencies(ctx, waiter)
			if err != nil || len(deps.Unmet()) != len(res.Into) {
				t.Fatalf("espera a: %+v %v", deps, err)
			}
			for _, d := range deps.Unmet() {
				if !d.Protected || d.Agent != uuid.Nil {
					t.Fatalf("#%d perdió quién la puso: %+v", d.Number, d)
				}
			}
		})
	}
}

// Una cerrada que iba encima de la repartida, reabierta, espera también a las partes: lo suyo estaba hecho sobre todo ello.
func TestRepartirNoSueltaALaCerradaDeEncima(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	orig, err := svc.Create(ctx, p, ana, threeFiles())
	if err != nil {
		t.Fatal(err)
	}
	high, err := svc.Create(ctx, p, ana, on(orig.Number, "Encima", text("docs/encima.md", "encima\n")))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, ana, high.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Split(ctx, p, ana, orig.Number, proposals.SplitInput{Version: 1, Groups: groups("README.md", "lib/")})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := svc.Get(ctx, p, high.Number)
	if err != nil {
		t.Fatal(err)
	}
	deps, err := svc.Dependencies(ctx, closed)
	if err != nil || len(deps.Unmet()) != len(res.Into) {
		t.Fatalf("espera a: %+v %v", deps, err)
	}
}
