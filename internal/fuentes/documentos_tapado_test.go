package fuentes

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/claves"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// sinBase es una base que con un tronco distinto del principal no se llega a consultar.
type sinBase struct{ DB }

// La línea de un documento se lee entera de jig: una clave que el recorte de la búsqueda partiría sale tapada a quien no es
// miembro. Y un documento que no se puede leer deja la respuesta como parcial.
func TestDocumentosTapanLaClaveYDicenSiFaltaUno(t *testing.T) {
	tapado.Registrar(claves.Marcar)
	secret := "ghp_" + "k9Qm2Vx7Tp4Rw8Zs1Nf6Bd3Hj5Lc0Ga2Ye7U"
	line := "mira main.go " + strings.Repeat("x ", 10) + secret + " y sigue " + strings.Repeat("z ", 40)
	ask := func(member bool, broken bool) Respuesta {
		t.Helper()
		repo := fakejigd.Repo{Project: "p", Versions: []fakejigd.Version{{Files: map[string]string{
			"main.go": "package main\n", "docs/guia.md": "# Guía\n\n" + line + "\n", "docs/otra.md": "habla de main.go\n",
		}}}}
		if broken {
			repo.Answer = func(op string, args map[string]any) (any, *jigd.Error, bool) {
				return nil, &jigd.Error{Code: "Internal", Message: "roto"}, op == "cat" && args["path"] == "docs/otra.md"
			}
		}
		s := &Service{JD: fakejigd.New(t, repo).Client, DB: sinBase{}}
		c := Consulta{Project: store.Project{ID: uuid.New(), JigdProject: "p"}, Org: "acme", Slug: "p",
			Objetivo: Objetivo{Path: "main.go", Trunk: "v1", Tx: 1}}
		ctx := tapado.ConFuera(context.Background(), func(context.Context, uuid.UUID) bool { return !member })
		res, err := Reunir(ctx, c, s.documents())
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	guide := func(res Respuesta) string {
		t.Helper()
		i := slices.IndexFunc(res.Fuentes, func(f Fuente) bool { return f.Ref == "docs/guia.md" })
		if i < 0 {
			t.Fatalf("no sale la guía: %+v", res)
		}
		return res.Fuentes[i].Texto
	}
	if got := guide(ask(true, false)); !strings.Contains(got, secret) {
		t.Fatalf("a un miembro le llega la línea entera: %q", got)
	}
	res := ask(false, false)
	if got := guide(res); !strings.Contains(got, "mira main.go") || strings.Contains(got, "ghp_") || strings.Contains(got, "k9Qm") {
		t.Errorf("a quien no es miembro: %q", got)
	}
	if len(res.Parcial) != 0 {
		t.Errorf("parcial sin fallos: %v", res.Parcial)
	}
	res = ask(false, true)
	if len(res.Fuentes) != 1 || !slices.Contains(res.Parcial, "documents") {
		t.Errorf("con un documento sin leer: %d fuentes, parcial %v", len(res.Fuentes), res.Parcial)
	}
}
