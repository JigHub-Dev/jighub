package proposals_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// threeFiles es una propuesta de tres archivos, para repartir.
func threeFiles() proposals.Input {
	return proposals.Input{Title: "Todo a la vez", Files: []proposals.FileInput{
		text("README.md", "# app\nuno\n"), text("main.go", "package main\n\n// dos\n"), text("lib/util.go", "package lib\n\n// tres\n")}}
}

func groups(paths ...string) []proposals.SplitGroup {
	out := []proposals.SplitGroup{}
	for _, p := range paths {
		out = append(out, proposals.SplitGroup{Title: "Solo " + p, Paths: []string{p}})
	}
	return out
}

func countProposals(t *testing.T, ctx context.Context, svc *proposals.Service, p store.Project, upTo int) int {
	t.Helper()
	n := 0
	for i := 1; i <= upTo; i++ {
		if _, err := svc.Get(ctx, p, i); err == nil {
			n++
		}
	}
	return n
}

// Cada grupo sale como propuesta con la misma autora, lo que no se asigna se queda, y unas y otra se enlazan.
func TestRepartirDejaElRestoEnLaOriginal(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	orig, err := svc.Create(ctx, p, ana, threeFiles())
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Split(ctx, p, ana, orig.Number, proposals.SplitInput{Version: 1, Groups: groups("README.md", "lib/")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Into) != 2 || res.Closed || !slices.Equal(res.Remaining, []string{"main.go"}) {
		t.Fatalf("resultado: %+v", res)
	}
	if res.Original.Rev != 2 || res.Original.Files != 1 || res.Original.State != proposals.StateOpen {
		t.Fatalf("original: %+v", res.Original)
	}
	var numbers []int
	for _, x := range res.Into {
		numbers = append(numbers, x.Number)
		if x.Files != 1 || x.Author.ID != ana.ID || x.Below != 0 {
			t.Errorf("nueva: %+v", x)
		}
		if from, _, err := svc.Splits(ctx, p, x); err != nil || from != orig.Number {
			t.Errorf("de dónde salió #%d: %d %v", x.Number, from, err)
		}
	}
	if _, into, err := svc.Splits(ctx, p, res.Original); err != nil || !slices.Equal(into, numbers) {
		t.Fatalf("en cuáles se repartió: %v %v", into, err)
	}
}

// Si un grupo está mal, no sale ninguna; y quien no puede editar la propuesta no la reparte.
func TestRepartirTodasONinguna(t *testing.T) {
	ctx, svc, p, _, ana, carmen, _ := newEnv(t)
	orig, err := svc.Create(ctx, p, ana, threeFiles())
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]proposals.SplitInput{
		"ruta que no está": {Version: 1, Groups: groups("README.md", "no.go")},
		"solapados":        {Version: 1, Groups: groups("lib/", "lib/util.go")},
		"sin título":       {Version: 1, Groups: []proposals.SplitGroup{{Title: "Bien", Paths: []string{"main.go"}}, {Paths: []string{"README.md"}}}},
		"todo en uno":      {Version: 1, Groups: []proposals.SplitGroup{{Title: "Todo", Paths: []string{"README.md", "main.go", "lib/"}}}},
		"otra versión":     {Version: 2, Groups: groups("main.go")},
		"sin grupos":       {Version: 1},
	} {
		if _, err := svc.Split(ctx, p, ana, orig.Number, in); err == nil {
			t.Errorf("%s: se repartió", name)
		}
	}
	// carmen no es la autora ni puede unir.
	if _, err := svc.Split(ctx, p, carmen, orig.Number, proposals.SplitInput{Version: 1, Groups: groups("main.go")}); !proposals.IsUserError(err) {
		t.Errorf("sin permiso: %v", err)
	}
	if n := countProposals(t, ctx, svc, p, 6); n != 1 || revOf(ctx, svc, p, orig.Number) != 1 {
		t.Fatalf("quedaron cosas a medias: %d propuestas, versión %d", n, revOf(ctx, svc, p, orig.Number))
	}
}

// Repartida entera, la original se cierra. Encadenadas van una sobre otra y no entran fuera de orden.
func TestRepartirEnteraYEncadenada(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	orig, err := svc.Create(ctx, p, ana, threeFiles())
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Split(ctx, p, ana, orig.Number, proposals.SplitInput{Version: 1, Chained: true, Groups: groups("README.md", "main.go", "lib/")})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Closed || res.Original.State != proposals.StateClosed || len(res.Remaining) != 0 || len(res.Into) != 3 {
		t.Fatalf("resultado: %+v", res)
	}
	if res.Into[0].Below != 0 || res.Into[1].Below != res.Into[0].Number || res.Into[2].Below != res.Into[1].Number {
		t.Fatalf("cadena: %d %d %d", res.Into[0].Below, res.Into[1].Below, res.Into[2].Below)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, res.Into[1].Number, 1); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "primero tiene que entrar") {
		t.Fatalf("fuera de orden: %v", err)
	}
	// Con una encima, la de debajo no se reparte.
	two := []proposals.SplitGroup{{Title: "Otra", Paths: []string{"README.md"}}}
	if _, err := svc.Split(ctx, p, ana, res.Into[0].Number, proposals.SplitInput{Version: 1, Groups: two}); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "encima") {
		t.Fatalf("con encima: %v", err)
	}
}

// Repartir no sirve para aprobar lo propio: ni quien la propuso ni quien la repartió pueden dar el visto bueno a las nuevas, y
// los vistos buenos de antes no pasan.
func TestRepartirNoDejaAprobarLoSuyo(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	setRole(t, q, p, ana, "maintainer")
	diego, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "diego", DisplayName: "Diego"})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, q, p, diego, "maintainer")
	orig, err := svc.Create(ctx, p, ana, threeFiles())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitVerdict(ctx, p, diego, orig.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictApprove}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Split(ctx, p, carmen, orig.Number, proposals.SplitInput{Version: 1, Groups: groups("README.md", "lib/")})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range res.Into {
		if x.Author.ID != ana.ID {
			t.Fatalf("la autora no cambia: %+v", x.Author)
		}
		for _, u := range []store.User{ana, carmen} {
			if _, err := svc.SubmitVerdict(ctx, p, u, x.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictApprove}); !proposals.IsUserError(err) {
				t.Errorf("@%s aprobó lo suyo en #%d: %v", u.Handle, x.Number, err)
			}
		}
		st, err := svc.ReviewState(ctx, p, x)
		if err != nil || st.Approvals != 0 {
			t.Errorf("visto bueno heredado en #%d: %+v %v", x.Number, st, err)
		}
	}
}

// Los cambios pedidos que seguían vigentes frenan cada una de las nuevas.
func TestRepartirNoSaltaLosCambiosPedidos(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	orig, err := svc.Create(ctx, p, ana, threeFiles())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitVerdict(ctx, p, carmen, orig.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictChanges, Body: "así no"}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Split(ctx, p, ana, orig.Number, proposals.SplitInput{Version: 1, Groups: groups("README.md", "main.go", "lib/")})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range res.Into {
		var asked *proposals.ErrChangesRequested
		if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, x.Number, 1); !errors.As(err, &asked) || !slices.Equal(asked.Who, []string{"carmen"}) {
			t.Errorf("#%d entró sin más: %v", x.Number, err)
		}
	}
}
