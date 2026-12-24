package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/politica"
	"jighub/internal/store"
)

// accessSink es un jig que además recibe `public_project`.
type accessSink struct {
	fakeSink
	access     []string // proyecto:public:public_project
	failAccess error    // falla solo SetAccess: cerrar con SetPublic sigue saliendo bien
}

func (a *accessSink) SetAccess(_ context.Context, _, project string, public, publicProject bool) error {
	a.access = append(a.access, fmt.Sprintf("%s:%v:%v", project, public, publicProject))
	if a.failAccess != nil {
		return a.failAccess
	}
	return a.fail
}

// Jig se entera de que un proyecto es público aunque «clonar sin cuenta» esté apagado: al cambiar la visibilidad y, para lo
// que llegó a ser público por otro camino o ya lo era, en la vuelta del vigilante, que reintenta y no repite.
func TestProyectoPublicoSeDiceAJig(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &accessSink{}
	e.svc.Sink = sink
	last := func(want string) {
		t.Helper()
		if len(sink.access) == 0 || sink.access[len(sink.access)-1] != want {
			t.Fatalf("a jig: %v, quería al final %q", sink.access, want)
		}
	}
	// La base de pruebas parte con «clonar sin cuenta» encendido; de fábrica está apagado.
	if err := e.q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: politica.SettingPublicReads, Value: "false"}); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic)
	if err != nil {
		t.Fatal(err)
	}
	last("web:false:true")
	if _, err = e.svc.SetVisibility(ctx, e.caller(e.maint), p, authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	last("web:false:false")

	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: authz.VisPublic}); err != nil {
		t.Fatal(err)
	}
	before := len(sink.access)
	sink.fail = errors.New("jig caído")
	e.svc.SyncPublicProjects(ctx)
	sink.fail = nil
	e.svc.SyncPublicProjects(ctx)
	last("web:false:true")
	if len(sink.access) != before+2 {
		t.Fatalf("un fallo se reintenta una vez: %v", sink.access[before:])
	}
	e.svc.SyncPublicProjects(ctx)
	if len(sink.access) != before+2 {
		t.Fatalf("lo ya dicho no se repite: %v", sink.access[before:])
	}
}

// Un alta pública (crear o importar) lo dice sin esperar al vigilante, y un jig caído no la rompe.
func TestAltaPublicaSeDiceAlMomento(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &accessSink{}
	e.svc.Sink = sink
	if err := e.q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: politica.SettingPublicReads, Value: "false"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: e.proj.ID, Visibility: authz.VisPublic}); err != nil {
		t.Fatal(err)
	}
	for _, fail := range []error{errors.New("jig caído"), nil} {
		sink.fail, sink.access = fail, nil
		e.svc.TellPublic(ctx, "web")
		if len(sink.access) != 1 || sink.access[0] != "web:false:true" {
			t.Fatalf("con fallo %v, a jig: %v", fail, sink.access)
		}
	}
}

// Con «clonar sin cuenta», un fallo tras el que jig sí deja cerrar también se repite en segundos, sin esperar al vigilante.
func TestAltaPublicaFallidaSeReintentaEnseguida(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &accessSink{}
	e.svc.Sink = sink
	if _, err := e.svc.RetryPendingCloses(ctx); err != nil { // lo que dejó apuntado el alta privada de newEnv
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: e.proj.ID, Visibility: authz.VisPublic}); err != nil {
		t.Fatal(err)
	}
	sink.access, sink.failAccess = nil, errors.New("jig caído")
	e.svc.TellPublic(ctx, "web")
	sink.failAccess = nil
	if left, err := e.svc.RetryPendingCloses(ctx); err != nil || left != 0 {
		t.Fatal(left, err)
	}
	if want := []string{"web:true:true", "web:true:true"}; !slices.Equal(sink.access, want) {
		t.Fatalf("a jig: %v, quería %v", sink.access, want)
	}
}
