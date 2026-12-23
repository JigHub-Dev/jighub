package proposals_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// «Depende de #N»: no entra antes que la otra, sin estar hecha sobre ella; ni se admite un círculo.
func TestDependeDeOtraSinSerCadena(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	first, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Otra", Files: []proposals.FileInput{text("main.go", "package main\n\n// dos\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddDependency(ctx, p, ana, second.Number, second.Number); !proposals.IsUserError(err) {
		t.Fatalf("de sí misma: %v", err)
	}
	if err := svc.AddDependency(ctx, p, ana, second.Number, first.Number+100); !proposals.IsUserError(err) {
		t.Fatalf("de una que no existe: %v", err)
	}
	for range 2 { // repetirlo no hace nada
		if err := svc.AddDependency(ctx, p, ana, second.Number, first.Number); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.AddDependency(ctx, p, ana, first.Number, second.Number); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "esperándose") {
		t.Fatalf("un círculo: %v", err)
	}
	deps, err := svc.Dependencies(ctx, second)
	if err != nil || len(deps.DependsOn) != 1 || deps.DependsOn[0].Number != first.Number || len(deps.Unmet()) != 1 {
		t.Fatalf("lo que depende: %+v %v", deps, err)
	}
	if deps, err = svc.Dependencies(ctx, first); err != nil || len(deps.Blocks) != 1 || deps.Blocks[0].Number != second.Number {
		t.Fatalf("quién la espera: %+v %v", deps, err)
	}

	merge := func(number int) error {
		_, err := svc.Merge(ctx, p, "/equipo/app", carmen, number, revOf(ctx, svc, p, number))
		return err
	}
	blocked := func() []int {
		res, err := svc.Search(ctx, p, proposals.ParseQuery("is:bloqueada"))
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, x := range res.Items {
			out = append(out, x.Number)
		}
		return out
	}
	if got := blocked(); len(got) != 1 || got[0] != second.Number {
		t.Fatalf("is:bloqueada: %v", got)
	}
	before := len(fj.lands)
	if err := merge(second.Number); !proposals.IsUserError(err) || !strings.Contains(err.Error(), fmt.Sprintf("primero tiene que entrar #%d", first.Number)) {
		t.Fatalf("antes de tiempo: %v", err)
	}
	if why := svc.AutoMergeBlocked(ctx, p, second); !strings.Contains(why, "depende de") {
		t.Fatalf("unir cuando pase: %q", why)
	}
	if len(fj.lands) != before {
		t.Fatalf("llegó a jig: %+v", fj.lands[before:])
	}
	if err := merge(first.Number); err != nil {
		t.Fatal(err)
	}
	if got := blocked(); len(got) != 0 {
		t.Fatalf("is:bloqueada con la otra dentro: %v", got)
	}
	if err := merge(second.Number); err != nil {
		t.Fatalf("con la otra dentro: %v", err)
	}
}

// Cerrada sin unir aquello de lo que depende, no entra hasta quitar la dependencia.
func TestDependeDeUnaCerrada(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	first, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Otra", Files: []proposals.FileInput{text("main.go", "package main\n\n// dos\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddDependency(ctx, p, ana, second.Number, first.Number); err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, ana, first.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	merge := func() error {
		_, err := svc.Merge(ctx, p, "/equipo/app", carmen, second.Number, revOf(ctx, svc, p, second.Number))
		return err
	}
	if err := merge(); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "se cerró sin entrar") {
		t.Fatalf("de una cerrada: %v", err)
	}
	if err := svc.RemoveDependency(ctx, p, ana, second.Number, first.Number); err != nil {
		t.Fatal(err)
	}
	if err := svc.RemoveDependency(ctx, p, ana, second.Number, first.Number); !proposals.IsUserError(err) {
		t.Fatalf("quitar lo que no está: %v", err)
	}
	if err := merge(); err != nil {
		t.Fatalf("sin la dependencia: %v", err)
	}
}
