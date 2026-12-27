package proposals_test

import (
	"errors"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func (e *autoEnv) mergeAs(u store.User, reason string) error {
	_, err := e.svc.Merge(proposals.WithOverride(e.ctx, reason), e.p, "/equipo/app", u, e.pr.Number, 1)
	return err
}

func TestUnirConCambiosPedidosPideMotivo(t *testing.T) {
	e := newAutoEnv(t)
	e.svc.SetHub(notify.New(e.queries(), nil, nil))
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")

	var asked *proposals.ErrChangesRequested
	for _, reason := range []string{"", "  \n "} {
		err := e.mergeAs(e.diego, reason)
		if !errors.As(err, &asked) || !proposals.IsUserError(err) || !strings.Contains(err.Error(), "@carmen") {
			t.Fatalf("sin motivo no se une: %v", err)
		}
	}
	if err := e.mergeAs(e.diego, strings.Repeat("a", proposals.MaxOverrideReason+1)); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "caracteres") {
		t.Fatalf("el motivo está acotado: %v", err)
	}
	if st := e.now().State; st != proposals.StateOpen {
		t.Fatalf("no se unió nada: %s", st)
	}
	if err := e.mergeAs(e.diego, "el arreglo urge"); err != nil {
		t.Fatalf("con motivo, se une: %v", err)
	}
	sub := proposals.Subject(conv.Project{ID: e.p.ID, OrgID: e.p.OrgID, Slug: e.p.Slug, OrgSlug: "equipo"}, e.pr.Number)
	cv, err := e.cs.Load(e.ctx, sub, conv.Viewer{Member: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range cv.Entries {
		if x.Event != nil && x.Event.Kind == "proposal_merge_override" {
			found = x.Event.Data["reason"] == "el arreglo urge" && x.Event.Data["who"] == "@carmen"
		}
	}
	if !found {
		t.Fatal("el motivo queda en la conversación")
	}
	if got := e.titles(e.carmen); !strings.Contains(got, "@diego unió #1 aunque había cambios pedidos") {
		t.Fatalf("se avisa a quien los pidió: %q", got)
	}
}

func TestUnirConCambiosPedidosUnAgenteNoPuede(t *testing.T) {
	e := newAutoEnv(t)
	bot := e.agent("claude-diego", e.diego)
	setRole(t, e.queries(), e.p, bot, "maintainer")
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	for _, reason := range []string{"", "me lo pidieron"} {
		err := e.mergeAs(bot, reason)
		if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "un agente no puede") {
			t.Fatalf("un agente, con %q: %v", reason, err)
		}
	}
	if st := e.now().State; st != proposals.StateOpen {
		t.Fatalf("no se unió nada: %s", st)
	}
}

// Donde se exige visto bueno, lo pedido frena y el motivo no lo salta.
func TestUnirConCambiosPedidosYVistoBuenoExigidoNoSeSalta(t *testing.T) {
	e := newAutoEnv(t)
	e.require(false)
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	if err := e.mergeAs(e.diego, "el arreglo urge"); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "la unión espera") {
		t.Fatalf("no se salta: %v", err)
	}
}

// Con la versión corregida ya subida, lo que falta no es subir otra sino que quien pidió cambios vuelva a mirar.
func TestLoPedidoYConVersionNuevaEsperaAQuienLoPidio(t *testing.T) {
	e := newAutoEnv(t)
	item := func() proposals.MergeNeed {
		t.Helper()
		m, err := e.svc.ToMerge(e.ctx, e.p, e.now(), proposals.Asker{User: e.diego, Member: true, CanLand: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range m.Items {
			if it.Key == "changes" {
				return it
			}
		}
		t.Fatalf("sin «cambios»: %+v", m.Items)
		return proposals.MergeNeed{}
	}
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	if got := item(); !strings.HasPrefix(got.Action, "Lee lo que pide en la conversación, corrige y sube una versión.") {
		t.Fatalf("antes: %q", got.Action)
	}
	e.push(e.ana, "package main // mejor\n")
	if got := item(); !strings.HasPrefix(got.Action, "Falta que @carmen mire la versión nueva") || !strings.Contains(got.Detail, "sobre la versión 1 y ya está la 2") {
		t.Fatalf("después: %q / %q", got.Detail, got.Action)
	}
}

// Donde nadie prueba no se pide aprobar las pruebas de quien viene de fuera: no habría qué correr.
func TestDondeNadiePruebaNoSePideAprobarPruebas(t *testing.T) {
	e := newAutoEnv(t)
	fuera, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := e.svc.Create(e.ctx, e.p, fuera, proposals.Input{Title: "De fuera", Files: []proposals.FileInput{{Path: "notas.txt", Content: []byte("x\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	pide := func(checks []proposals.Check) bool {
		t.Helper()
		m, err := e.svc.ToMerge(e.ctx, e.p, pr, proposals.Asker{User: e.diego, Member: true, CanLand: true}, checks)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range m.Items {
			if it.Key == "run_approval" {
				return true
			}
		}
		return false
	}
	if !pide(nil) {
		t.Fatal("con quien pruebe, se pide aprobarlas")
	}
	if pide([]proposals.Check{{Name: "verde", State: "info", Detail: jigd.NadiePrueba}}) {
		t.Fatal("sin quien pruebe no hay nada que aprobar")
	}
}
