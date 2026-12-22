package audit

import (
	"context"
	"strconv"
	"testing"
	"time"

	"jighub/internal/store"
)

type anotadas struct {
	store.Querier
	rows []store.InsertAuditParams
}

func (a *anotadas) InsertAudit(_ context.Context, p store.InsertAuditParams) error {
	a.rows = append(a.rows, p)
	return nil
}

func TestRechazosRepetidosVanEnUnResumen(t *testing.T) {
	g := &grouper{groups: map[groupKey]*group{}}
	q, ctx, now := &anotadas{}, context.Background(), time.Now()
	e := Event{Action: TokenRejected, ResourceKind: "api", Result: Denied, IP: "198.51.100.7"}
	written := 0
	for range 1000 {
		if write, closed := g.admit(ctx, q, e, now); write {
			written++
		} else if closed != nil {
			t.Fatal("la ventana no se cerró todavía")
		}
	}
	if written != 1 {
		t.Fatalf("líneas de 1000 rechazos iguales: %d", written)
	}
	out := g.drain(now.Add(groupWindow), false)
	if len(out) != 1 || out[0].e.Detail["repetidos"] != 999 {
		t.Fatalf("resumen: %+v", out)
	}
	if write, _ := g.admit(ctx, q, e, now.Add(groupWindow)); !write {
		t.Fatal("el primero de la ventana siguiente se anota")
	}
}

func TestRechazosDistintosTienenTope(t *testing.T) {
	g := &grouper{groups: map[groupKey]*group{}}
	q, ctx, now := &anotadas{}, context.Background(), time.Now()
	written := 0
	for i := range 500 {
		if write, _ := g.admit(ctx, q, Event{Action: AccessDenied, ResourceKind: "org", ResourceID: strconv.Itoa(i), Result: Denied, IP: "198.51.100.7"}, now); write {
			written++
		}
	}
	if written != groupDistinct {
		t.Fatalf("líneas: %d", written)
	}
	for i := range 3 * maxGroups {
		g.admit(ctx, q, Event{Action: AccessDenied, ResourceKind: "org", Result: Denied, IP: "10." + strconv.Itoa(i>>16) + "." + strconv.Itoa(i>>8&255) + "." + strconv.Itoa(i&255)}, now)
	}
	if len(g.groups) > maxGroups+1 {
		t.Fatalf("grupos sin tope: %d", len(g.groups))
	}
}

func TestElRellenoNoEscondeElIntento(t *testing.T) {
	g := &grouper{groups: map[groupKey]*group{}}
	q, ctx, now := &anotadas{}, context.Background(), time.Now()
	e := Event{Action: AccessDenied, ResourceKind: "project", Result: Denied, IP: "198.51.100.7"}
	for i := range groupDistinct + 5 {
		e.ResourceID = strconv.Itoa(i)
		g.admit(ctx, q, e, now)
	}
	e.ResourceID = "el-que-importa"
	for range 3 {
		g.admit(ctx, q, e, now.Add(time.Minute))
	}
	out := g.drain(now.Add(groupWindow), false)
	if len(out) != 1 {
		t.Fatalf("resúmenes: %d", len(out))
	}
	list, _ := out[0].e.Detail["sin_linea"].([]any)
	if len(list) != 6 || list[5].(map[string]any)["recurso"] != "el-que-importa" || out[0].e.Detail["repetidos"] != 8 {
		t.Fatalf("resumen: %+v", out[0].e.Detail)
	}
}

func TestLoQueSaleBienNoSeAgrupa(t *testing.T) {
	q := &anotadas{}
	for range 3 {
		if err := Record(context.Background(), q, Event{Action: LoginPasskey, ResourceKind: "user", IP: "198.51.100.7"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(q.rows) != 3 {
		t.Fatalf("entradas anotadas: %d", len(q.rows))
	}
}
