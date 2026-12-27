package esperapormi

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
)

// Lo que dos fuentes cuentan con distinto nombre sale una vez, y delante va lo que tiene a alguien parado.
func TestOnceAndOrder(t *testing.T) {
	p := uuid.New()
	at := func(h int) time.Time { return time.Date(2026, 1, 1, h, 0, 0, 0, time.UTC) }
	items := []porrevisar.Item{
		// El mismo issue por tres motivos de la cola.
		{Kind: porrevisar.KindNoAgent, Project: p, Number: 1, ID: "sin agente 1", Since: at(1)},
		{Kind: porrevisar.KindCapped, Project: p, Number: 1, ID: "tope de gasto 1", Since: at(1)},
		{Kind: porrevisar.KindTries, Project: p, Number: 1, ID: "cola 1", Since: at(5)},
		// Una propuesta cuya unión espera en una zona protegida.
		{Kind: porrevisar.KindFree, Project: p, Number: 2, Since: at(1)},
		{Kind: porrevisar.KindApproval, Project: p, Approval: "A1", Title: "Unir un cambio (propuesta #2 de @beto, unida por @ana)", Since: at(3)},
		// Un incidente cuyo sospechoso ya hay que decidirlo, y otro que no.
		{Kind: porrevisar.KindHeld, Project: p, ID: "@7", Since: at(2)},
		{Kind: porrevisar.KindIncident, Project: p, Number: 1, ID: "incidente", Since: at(2), Detail: &porrevisar.Detail{Suspects: []uint64{7}}},
		{Kind: porrevisar.KindIncident, Project: p, Number: 2, ID: "incidente", Since: at(4), Detail: &porrevisar.Detail{Suspects: []uint64{9}}},
		// Sin nadie parado, aunque sea lo más viejo; y una pregunta que no para al agente.
		{Kind: porrevisar.KindChange, Project: p, Tx: 3, Since: at(0)},
		{Kind: porrevisar.KindQuestion, Project: p, ID: "q", Since: at(1)},
	}
	got, err := Service{}.once(context.Background(), authz.Actor{}, map[uuid.UUID]store.Project{}, items)
	if err != nil {
		t.Fatal(err)
	}
	list := make([]entry, len(got))
	for i, it := range got {
		list[i] = entry{it: it, stopped: stopped(it)}
	}
	slices.SortStableFunc(list, order)
	var refs []string
	for _, e := range list {
		refs = append(refs, subject(e.it)+" "+key(e.it))
	}
	want := []string{"retenido @7", "aprobacion A1", "incidente 2", "cola cola 1", "cambio 3", "pregunta q"}
	if !slices.Equal(refs, want) {
		t.Fatalf("quedan %v, se esperaba %v", refs, want)
	}
}
