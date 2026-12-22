package issues_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func open(t *testing.T, e env, n int) {
	t.Helper()
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for i := 1; i <= n; i++ {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Issue " + string(rune('A'-1+i))}); err != nil {
			t.Fatal(err)
		}
	}
}

func eventKinds(t *testing.T, e env, n int) []string {
	t.Helper()
	cv, err := e.conv.Load(context.Background(), issues.Subject(e.cp, n), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, en := range cv.Entries {
		if en.Event != nil {
			out = append(out, en.Event.Kind)
		}
	}
	return out
}

func TestSubIssuesTreeProgressAndRules(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 4)
	// #1 padre de #2 y #3; #2 padre de #4
	for _, c := range [][2]int{{2, 1}, {3, 1}, {4, 2}} {
		if err := e.svc.SetParent(ctx, e.cp, c[0], ana, c[1]); err != nil {
			t.Fatalf("SetParent(%v): %v", c, err)
		}
	}
	// repetir no hace nada ni duplica el evento
	if err := e.svc.SetParent(ctx, e.cp, 2, ana, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetParent(ctx, e.cp, 1, ana, 1); !errors.Is(err, issues.ErrSelfRelation) {
		t.Fatalf("a sí mismo: %v", err)
	}
	if err := e.svc.SetParent(ctx, e.cp, 1, ana, 4); !errors.Is(err, issues.ErrParentCycle) {
		t.Fatalf("ciclo: %v", err)
	}
	if err := e.svc.SetParent(ctx, e.cp, 1, ana, 99); !errors.Is(err, issues.ErrRelation) {
		t.Fatalf("inexistente: %v", err)
	}
	rel, err := e.svc.Relations(ctx, e.cp, 1)
	if err != nil || rel.Parent != nil || len(rel.Children) != 2 || rel.OpenChildren() != 2 {
		t.Fatalf("relaciones del #1 = %+v %v", rel, err)
	}
	one, _ := e.svc.Load(ctx, e.cp, 1)
	if one.SubTotal != 2 || one.SubClosed != 0 {
		t.Fatalf("progreso = %d/%d", one.SubClosed, one.SubTotal)
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	one, _ = e.svc.Load(ctx, e.cp, 1)
	if one.SubTotal != 2 || one.SubClosed != 1 {
		t.Fatalf("progreso tras cerrar un hijo = %d/%d", one.SubClosed, one.SubTotal)
	}
	if got := eventKinds(t, e, 1); len(got) != 2 || got[0] != "sub_added" {
		t.Fatalf("eventos del padre = %v", got)
	}
	four, _ := e.svc.Load(ctx, e.cp, 4)
	if four.Parent != 2 {
		t.Fatalf("padre del #4 = %d", four.Parent)
	}

	// mover el #4 al #1 deja un evento en el padre viejo
	if err := e.svc.SetParent(ctx, e.cp, 4, ana, 1); err != nil {
		t.Fatal(err)
	}
	if got := eventKinds(t, e, 2); got[len(got)-1] != "sub_removed" {
		t.Fatalf("eventos del padre viejo = %v", got)
	}
	if err := e.svc.ClearParent(ctx, e.cp, 4, ana); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ClearParent(ctx, e.cp, 4, ana); err != nil {
		t.Fatal(err)
	}
	if rel, _ = e.svc.Relations(ctx, e.cp, 4); rel.Parent != nil {
		t.Fatalf("sigue con padre: %+v", rel.Parent)
	}

	// filtros de búsqueda
	for q, want := range map[string]int{"padre:#1": 2, "padre:1 is:open": 1, "hijos:*": 1, "sin:padre": 2, "sin:hijos": 3, "parent:#999": 0} {
		res, err := e.svc.List(ctx, e.cp, issues.ParseQuery(q))
		if err != nil || res.Total != want {
			t.Fatalf("%q: total %d (%v), quería %d", q, res.Total, err, want)
		}
	}
	res, _ := e.svc.List(ctx, e.cp, issues.ParseQuery("padre:#1"))
	for _, i := range res.Items {
		if i.Parent != 1 {
			t.Fatalf("fila sin padre: %+v", i)
		}
	}
	list, _ := e.svc.List(ctx, e.cp, issues.ParseQuery("is:open hijos:*"))
	if len(list.Items) != 1 || list.Items[0].SubTotal != 2 || list.Items[0].SubClosed != 1 {
		t.Fatalf("progreso en la lista: %+v", list.Items)
	}
	if got := issues.ParseQuery("padre:#12 sin:padre hijos:* bloqueado:si").String(); got != "padre:#12 sin:padre hijos:* bloqueado:si" {
		t.Fatalf("String() = %q", got)
	}
}

func TestSubIssueDepthLimit(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, issues.MaxDepth+1)
	// cadena #1 > #2 > … > #8: ocho niveles caben
	for n := 2; n <= issues.MaxDepth; n++ {
		if err := e.svc.SetParent(ctx, e.cp, n, ana, n-1); err != nil {
			t.Fatalf("nivel %d: %v", n, err)
		}
	}
	if err := e.svc.SetParent(ctx, e.cp, issues.MaxDepth+1, ana, issues.MaxDepth); !errors.Is(err, issues.ErrDepth) {
		t.Fatalf("noveno nivel: %v", err)
	}
	// colgar un árbol entero bajo otro issue también cuenta los niveles de abajo: la cadena de 8 no cabe bajo el #9
	if err := e.svc.SetParent(ctx, e.cp, 1, ana, issues.MaxDepth+1); !errors.Is(err, issues.ErrDepth) {
		t.Fatalf("árbol bajo otro: %v", err)
	}
}

func TestCreateChild(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 1)
	c, err := e.svc.CreateChild(ctx, e.cp, 1, ana, issues.CreateInput{Title: "Hijo"})
	if err != nil || c.Number != 2 {
		t.Fatalf("hijo = %+v %v", c, err)
	}
	if _, err := e.svc.CreateChild(ctx, e.cp, 77, ana, issues.CreateInput{Title: "Huérfano"}); !errors.Is(err, issues.ErrNotFound) {
		t.Fatalf("padre inexistente: %v", err)
	}
	if rel, _ := e.svc.Relations(ctx, e.cp, 1); len(rel.Children) != 1 || rel.Children[0].Number != 2 {
		t.Fatalf("hijos = %+v", rel.Children)
	}
}

func TestDependenciesBlockedFilterAndUnblockNotice(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 4)
	// #1 y #2 bloquean a #3; #3 bloquea a #4. #3 está asignado a ana y #4 al agente robot.
	for _, d := range [][2]int{{3, 1}, {3, 2}} {
		if err := e.svc.AddBlocker(ctx, e.cp, d[0], ana, d[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.AddBlocking(ctx, e.cp, 3, ana, 4); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddBlocker(ctx, e.cp, 3, ana, 1); err != nil { // repetido: sin efecto
		t.Fatal(err)
	}
	if err := e.svc.AddBlocker(ctx, e.cp, 1, ana, 4); !errors.Is(err, issues.ErrBlockCycle) {
		t.Fatalf("ciclo largo: %v", err)
	}
	if err := e.svc.AddBlocking(ctx, e.cp, 3, ana, 1); !errors.Is(err, issues.ErrBlockCycle) {
		t.Fatalf("ciclo corto: %v", err)
	}
	if err := e.svc.AddBlocker(ctx, e.cp, 2, ana, 2); !errors.Is(err, issues.ErrSelfRelation) {
		t.Fatalf("a sí mismo: %v", err)
	}
	if err := e.svc.AddBlocker(ctx, e.cp, 2, ana, 50); !errors.Is(err, issues.ErrRelation) {
		t.Fatalf("inexistente: %v", err)
	}
	if err := e.svc.Assign(ctx, e.cp, 3, conv.User(e.bot.ID, "robot"), "ana"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Assign(ctx, e.cp, 4, ana, "robot"); err != nil {
		t.Fatal(err)
	}
	rel, _ := e.svc.Relations(ctx, e.cp, 3)
	if len(rel.BlockedBy) != 2 || rel.OpenBlockers() != 2 || len(rel.Blocking) != 1 || rel.Blocking[0].Number != 4 {
		t.Fatalf("relaciones del #3 = %+v", rel)
	}
	three, _ := e.svc.Load(ctx, e.cp, 3)
	if !three.Blocked() || three.OpenBlockers != 2 {
		t.Fatalf("#3 = %+v", three)
	}
	for q, want := range map[string]int{"bloqueado:si": 2, "bloqueado:no": 2, "bloqueado:si is:open asignado:ana": 1} {
		res, err := e.svc.List(ctx, e.cp, issues.ParseQuery(q))
		if err != nil || res.Total != want {
			t.Fatalf("%q: %d (%v), quería %d", q, res.Total, err, want)
		}
	}
	if got := eventKinds(t, e, 3); len(got) < 4 || got[0] != "dep_added" {
		t.Fatalf("eventos del #3 = %v", got)
	}

	// Cerrar el primer bloqueador no libera al #3; el segundo sí, y avisa a ana (la persona asignada).
	if err := e.svc.Close(ctx, e.cp, 1, conv.User(e.bot.ID, "robot"), issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if n := unblockedNotices(t, e); n != 0 {
		t.Fatalf("avisos tras cerrar uno de dos = %d", n)
	}
	if res, _ := e.svc.List(ctx, e.cp, issues.ParseQuery("bloqueado:si")); res.Total != 2 {
		t.Fatalf("el #3 sigue bloqueado por el #2 y el #4 por el #3: %d", res.Total)
	}
	if err := e.svc.Close(ctx, e.cp, 2, conv.User(e.bot.ID, "robot"), issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if n := unblockedNotices(t, e); n != 1 {
		t.Fatalf("avisos de ana = %d", n)
	}
	three, _ = e.svc.Load(ctx, e.cp, 3)
	if three.Blocked() {
		t.Fatalf("#3 sigue bloqueado: %+v", three)
	}
	if got := eventKinds(t, e, 3); got[len(got)-1] != "unblocked" {
		t.Fatalf("eventos del #3 = %v", got)
	}
	// Cerrar el #3 libera al #4: su agente robot recibe el aviso por nombre.
	if err := e.svc.Close(ctx, e.cp, 3, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	notes, _ := e.q.ListAgentNotices(ctx, store.ListAgentNoticesParams{ProjectID: e.proj.ID, RecipientAgent: strp("robot"), Limit: 10})
	found := false
	for _, n := range notes {
		found = found || (n.Kind == "unblocked" && n.SubjectKey == "4")
	}
	if !found {
		t.Fatalf("el agente no recibió el aviso: %+v", notes)
	}
	// Quitar la dependencia deja los dos eventos.
	if err := e.svc.RemoveBlocker(ctx, e.cp, 3, ana, 2); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveBlocking(ctx, e.cp, 3, ana, 4); err != nil {
		t.Fatal(err)
	}
	if rel, _ = e.svc.Relations(ctx, e.cp, 3); len(rel.BlockedBy) != 1 || len(rel.Blocking) != 0 {
		t.Fatalf("tras quitar = %+v", rel)
	}
}

func unblockedNotices(t *testing.T, e env) int {
	t.Helper()
	notes, _ := e.q.ListNoticesForUser(context.Background(), store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 50})
	n := 0
	for _, x := range notes {
		if x.Kind == "unblocked" {
			n++
		}
	}
	return n
}

func strp(s string) *string { return &s }

// El lote de Padre y Bloqueado por usa las reglas de siempre y dice, por issue, si se aplicó, ya estaba así o se rechazó y por qué.
func TestBulkRelations(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 5)

	res := e.svc.Bulk(ctx, e.cp, []int{2, 3}, ana, issues.BulkAction{Do: "parent", Value: "#1"})
	if len(res.Done) != 2 || len(res.Skipped) != 0 || len(res.Failed) != 0 {
		t.Fatalf("padre #1: %+v", res)
	}
	// Repetir no cambia nada; el que ya cuelga de otro padre cambia de padre.
	res = e.svc.Bulk(ctx, e.cp, []int{2, 3}, ana, issues.BulkAction{Do: "parent", Value: "1"})
	if len(res.Done) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("repetir: %+v", res)
	}
	// #1 de #2 sería un ciclo, #2 de #2 es él mismo, #4 sí entra y #99 no existe.
	res = e.svc.Bulk(ctx, e.cp, []int{1, 2, 4, 99}, ana, issues.BulkAction{Do: "parent", Value: "2"})
	if len(res.Done) != 1 || res.Done[0] != 4 || len(res.Failed) != 3 {
		t.Fatalf("mezcla: %+v", res)
	}
	if !errors.Is(res.Errs[1], issues.ErrParentCycle) || !errors.Is(res.Errs[2], issues.ErrSelfRelation) || !errors.Is(res.Errs[99], issues.ErrNotFound) {
		t.Fatalf("motivos: %+v", res.Errs)
	}
	// Un destino que no existe rechaza a todos con el mismo motivo; un valor que no es número también.
	res = e.svc.Bulk(ctx, e.cp, []int{3, 5}, ana, issues.BulkAction{Do: "parent", Value: "99"})
	if len(res.Done) != 0 || !errors.Is(res.Errs[3], issues.ErrRelation) || !errors.Is(res.Errs[5], issues.ErrRelation) {
		t.Fatalf("destino inexistente: %+v", res)
	}
	if res = e.svc.Bulk(ctx, e.cp, []int{3}, ana, issues.BulkAction{Do: "blocked_by", Value: "x"}); !errors.Is(res.Errs[3], issues.ErrBulkNumber) {
		t.Fatalf("valor sin número: %+v", res)
	}

	// Profundidad: #1 > #2 > #4 ya son 3 niveles; colgar #1 de una cadena de 6 más pasa de 8.
	chain := []int{5}
	for i := 0; i < 5; i++ { // #6..#10, cada uno hijo del anterior
		_, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Nivel"})
		if err != nil {
			t.Fatal(err)
		}
		n := 6 + i
		if err := e.svc.SetParent(ctx, e.cp, n, ana, chain[len(chain)-1]); err != nil {
			t.Fatalf("cadena %d: %v", n, err)
		}
		chain = append(chain, n)
	}
	if res = e.svc.Bulk(ctx, e.cp, []int{1}, ana, issues.BulkAction{Do: "parent", Value: "10"}); !errors.Is(res.Errs[1], issues.ErrDepth) {
		t.Fatalf("profundidad: %+v", res)
	}

	// Dependencias: #2 y #3 bloqueados por #5; repetir es «ya estaban así»; el ciclo se rechaza.
	if res = e.svc.Bulk(ctx, e.cp, []int{2, 3}, ana, issues.BulkAction{Do: "blocked_by", Value: "5"}); len(res.Done) != 2 {
		t.Fatalf("bloqueado por: %+v", res)
	}
	if res = e.svc.Bulk(ctx, e.cp, []int{2, 3}, ana, issues.BulkAction{Do: "blocked_by", Value: "#5"}); len(res.Skipped) != 2 {
		t.Fatalf("repetir bloqueo: %+v", res)
	}
	if res = e.svc.Bulk(ctx, e.cp, []int{5}, ana, issues.BulkAction{Do: "blocked_by", Value: "2"}); !errors.Is(res.Errs[5], issues.ErrBlockCycle) {
		t.Fatalf("ciclo de dependencias: %+v", res)
	}
	rel, err := e.svc.Relations(ctx, e.cp, 2)
	if err != nil || len(rel.BlockedBy) != 1 || rel.BlockedBy[0].Number != 5 {
		t.Fatalf("relaciones de #2: %+v %v", rel, err)
	}
}

func TestOriginalListsItsDuplicates(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 3)
	for _, n := range []int{3, 2} {
		if err := e.svc.Close(ctx, e.cp, n, ana, issues.Duplicate, 1); err != nil {
			t.Fatal(err)
		}
	}
	rel, err := e.svc.Relations(ctx, e.cp, 1)
	if err != nil || len(rel.Duplicates) != 2 || rel.Duplicates[0].Number != 2 || rel.Duplicates[1].Number != 3 || rel.MoreDuplicates {
		t.Fatalf("duplicados = %+v %v", rel.Duplicates, err)
	}
	if got := eventKinds(t, e, 1); len(got) != 2 || got[0] != "dup_added" {
		t.Fatalf("historia del original = %v", got)
	}
	// Reabrir lo quita, por cualquiera de los dos caminos.
	if err := e.svc.Reopen(ctx, e.cp, 2, ana); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ReopenAs(ctx, e.cp, 3, ana, true, false); err != nil {
		t.Fatal(err)
	}
	rel, err = e.svc.Relations(ctx, e.cp, 1)
	if err != nil || len(rel.Duplicates) != 0 {
		t.Fatalf("tras reabrir = %+v %v", rel.Duplicates, err)
	}
	if got := eventKinds(t, e, 1); len(got) != 4 || got[3] != "dup_removed" {
		t.Fatalf("historia del original = %v", got)
	}
	// Cerrar por otro motivo no lo cuenta.
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.NotPlanned, 0); err != nil {
		t.Fatal(err)
	}
	if rel, _ = e.svc.Relations(ctx, e.cp, 1); len(rel.Duplicates) != 0 {
		t.Fatalf("no es un duplicado: %+v", rel.Duplicates)
	}
}
