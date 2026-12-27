package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Dos que añaden en la misma punta del mismo archivo chocan, como en `jig sync`: no hay orden que jighub pueda elegir por ellos.
// Con jig de verdad y se intenta unir, con quien propone de fuera (sin rol, sin tronco propio) y con quien tiene rol.
func TestRealDosQueAnadenEnElMismoExtremoChocan(t *testing.T) {
	const base = "uno\ndos\ntres\ncuatro\ncinco\nseis\nsiete\nocho\n"
	for _, c := range []struct {
		name, mine, theirs string
		limpia             bool
	}{
		{"al final", base + "\nde la propuesta\n", base + "\nde principal\n", false},
		{"al principio", "de la propuesta\n\n" + base, "de principal\n\n" + base, false},
		{"última línea y añadido detrás", strings.Replace(base, "ocho", "OCHO", 1), base + "de principal\n", false},
		{"cada uno en una punta", base + "de la propuesta\n", "de principal\n" + base, true},
	} {
		for _, deFuera := range []bool{true, false} {
			name := c.name + ", con rol"
			if deFuera {
				name = c.name + ", de fuera"
			}
			t.Run(name, func(t *testing.T) {
				e := newRealEnv(t, map[string]string{"notas.txt": base}, nil)
				author := e.ana
				if deFuera {
					var err error
					if author, err = e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"}); err != nil {
						t.Fatal(err)
					}
				}
				pr, err := e.svc.Create(e.ctx, e.p, author, proposals.Input{Title: "Añade lo mío", Files: []proposals.FileInput{{Path: "notas.txt", Content: []byte(c.mine)}}})
				if err != nil {
					t.Fatal(err)
				}
				e.jd.Land(e.p.JigdProject, "", "principal añade lo suyo", map[string]string{"notas.txt": c.theirs})
				tip := e.tip()
				cs, err := e.svc.Checks(e.ctx, e.p, pr)
				if err != nil {
					t.Fatal(err)
				}
				var aplica proposals.Check
				for _, x := range cs {
					if x.Name == "aplica" {
						aplica = x
					}
				}
				if c.limpia {
					if aplica.State != "ok" {
						t.Errorf("no chocan: %+v", aplica)
					}
					return
				}
				if aplica.State != "fail" || len(aplica.Clashes) != 1 || aplica.Clashes[0].Path != "notas.txt" {
					t.Errorf("tiene que decir que choca: %+v", aplica)
				}
				_, err = e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, 1)
				if err == nil {
					t.Errorf("no se puede unir: %v", err)
				}
				if got := e.cat("", "notas.txt"); got != c.theirs || e.tip() != tip {
					t.Errorf("principal no debe moverse: @%d %q", e.tip(), got)
				}
			})
		}
	}
}
