package tokens

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestSoloLecturaNoDaLand(t *testing.T) {
	on := false
	state := func(context.Context) (string, bool) { return "volvemos a las 9", on }
	freno := FrenoSoloLectura(state)
	veto := func() *Veto {
		v, err := freno(context.Background(), authz.Anonymous(), store.Project{}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	e := &Exchanger{ReadOnly: state}
	if veto() != nil || e.refusedByMaintenance(context.Background(), "project:a:land") != nil {
		t.Fatal("apagado no frena nada")
	}
	on = true
	if v := veto(); v == nil || v.Motivo != "volvemos a las 9" {
		t.Fatalf("freno: %+v", v)
	}
	for scope, refused := range map[string]bool{"": false, "project:a:read": false, "all:read": false,
		"project:a:read project:a:land": true, "project:a:land:propuesta/1": true, "all:land": true} {
		got := e.refusedByMaintenance(context.Background(), scope)
		if (got != nil) != refused {
			t.Errorf("%q: %+v", scope, got)
		}
		if got != nil && (got.Status != 503 || got.Code != "temporarily_unavailable" || !strings.HasPrefix(got.Desc, "volvemos a las 9 (No se emitió el token")) {
			t.Errorf("%q: %+v", scope, got)
		}
	}
}
