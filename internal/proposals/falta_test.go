package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/community"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// needs pide la lista como u y la devuelve por clave.
func (e *autoEnv) needs(u store.User, canLand bool) (proposals.ToMerge, map[string]proposals.MergeNeed) {
	e.t.Helper()
	pr := e.now()
	checks, err := e.svc.Checks(e.ctx, e.p, pr)
	if err != nil {
		e.t.Fatal(err)
	}
	m, err := e.svc.ToMerge(e.ctx, e.p, pr, proposals.Asker{User: u, Member: true, CanLand: canLand}, checks)
	if err != nil {
		e.t.Fatal(err)
	}
	byKey := map[string]proposals.MergeNeed{}
	for _, n := range m.Items {
		byKey[n.Key] = n
	}
	return m, byKey
}

// La lista dice lo mismo que «Unir»: si está lista, une; si no, se niega.
func TestFaltaDiceLoMismoQueUnir(t *testing.T) {
	e := newAutoEnv(t)
	m, items := e.needs(e.diego, true)
	if !m.Ready || items["merger"].State != proposals.NeedDone || items["applies"].State != proposals.NeedDone {
		t.Fatalf("recién subida: %+v", m)
	}

	e.require(false)
	m, items = e.needs(e.diego, true)
	if m.Ready || items["approval"].State != proposals.NeedMissing || items["approval"].Who == "" || items["approval"].Action == "" {
		t.Fatalf("sin visto bueno: %+v", m)
	}
	if err := e.merge(1); !proposals.IsUserError(err) {
		t.Fatalf("unir tenía que negarse: %v", err)
	}

	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	if m, items = e.needs(e.diego, true); m.Ready || items["changes"].State != proposals.NeedBlocked {
		t.Fatalf("con cambios pedidos: %+v", m)
	}

	e.mustReview(e.carmen, 1, proposals.VerdictApprove, "")
	if m, _ = e.needs(e.diego, true); !m.Ready {
		t.Fatalf("con visto bueno: %+v", m.Pending())
	}
	if _, items = e.needs(e.ana, false); items["merger"].State != proposals.NeedMissing {
		t.Fatalf("quien no puede unir: %+v", items["merger"])
	}
	if err := e.merge(1); err != nil {
		t.Fatalf("lista y no une: %v", err)
	}
	if m, items = e.needs(e.diego, true); m.Ready || items["state"].State != proposals.NeedDone {
		t.Fatalf("ya unida: %+v", m)
	}
}

// Con cambios pedidos y sin visto bueno exigido, quien puede unir se entera de cómo hacerlo en jh y en la API.
func TestFaltaConCambiosPedidosDiceElMotivo(t *testing.T) {
	e := newAutoEnv(t)
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	_, items := e.needs(e.diego, true)
	if a := items["changes"].Action; !strings.Contains(a, "--motivo") || !strings.Contains(a, "override_reason") {
		t.Fatalf("sin decir cómo unir con motivo: %+v", items["changes"])
	}
}

func TestFaltaDeUnBorrador(t *testing.T) {
	e := newAutoEnv(t)
	if err := e.svc.MarkDraft(e.ctx, e.p, e.ana, e.pr.Number); err != nil {
		t.Fatal(err)
	}
	m, items := e.needs(e.diego, true)
	if m.Ready || m.State != proposals.StateDraft || items["draft"].State != proposals.NeedMissing {
		t.Fatalf("borrador: %+v", m)
	}
	if err := e.merge(1); !proposals.IsUserError(err) {
		t.Fatalf("un borrador no se une: %v", err)
	}
}

// A quien está bloqueado se lo dice antes de que intente unir.
func TestFaltaDiceElBloqueoDeQuienUne(t *testing.T) {
	e := newAutoEnv(t)
	com := community.New(e.pool, e.q)
	e.svc.SetCommunity(com)
	eva, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if _, items := e.needs(eva, true); items["blocked"].State != "" {
		t.Fatalf("sin bloqueo: %+v", items["blocked"])
	}
	if err := com.BlockInProject(e.ctx, e.carmen, e.p.ID, eva, "ruido"); err != nil {
		t.Fatal(err)
	}
	m, items := e.needs(eva, true)
	if m.Ready || items["blocked"].State != proposals.NeedBlocked || items["blocked"].Who == "" || items["blocked"].Action == "" {
		t.Fatalf("bloqueada: %+v", m)
	}
}
