package web

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Tres respuestas, y ningún tope convierte «no se supo» en «no hay»: la zona en la ruta 500 sale (antes se miraban 50, 60 o 100) y
// la que jig no contesta queda como no sabida, con su aviso.
func TestAskZonesTresRespuestas(t *testing.T) {
	s := rangoServer(t, nil, func(op string, args map[string]any) (any, *jigd.Error) {
		if op == "zone_for" && args["path"] == "src/f70" {
			return nil, &jigd.Error{Code: "Internal", Message: "no"}
		}
		return nil, nil
	})
	paths := []string{""}
	for _, f := range rangoArchivos(600) {
		paths = append(paths, f["path"].(string))
	}
	paths = append(paths, "pagos/cobro.go")
	a := s.askZones(context.Background(), store.Project{JigdProject: "p"}, paths, zoneAskTime)
	if a.Note("pagos/cobro.go") == nil || a.Unknown("pagos/cobro.go") {
		t.Error("hay zona")
	}
	if a.Note("src/f0") != nil || a.Unknown("src/f0") {
		t.Error("no hay zona")
	}
	if !a.Unknown("src/f70") || a.Missing() != 1 || !strings.Contains(a.Unsure("esto"), "No se pudo saber si esto toca") {
		t.Errorf("no se pudo saber: %d %q", a.Missing(), a.Why)
	}
	if u := a.Union(); u == nil || u.Name() != "pagos" {
		t.Errorf("unión: %+v", u)
	}
}

func TestAskZonesSinPoderSaberlo(t *testing.T) {
	p := store.Project{JigdProject: "p"}
	var asked atomic.Int64
	count := func(op string, _ map[string]any) (any, *jigd.Error) {
		if op == "zone_for" {
			asked.Add(1)
		}
		return nil, nil
	}

	// sin puesto, una lista grande queda entera sin saber; la respuesta completa de antes sí se reutiliza
	s := rangoServer(t, nil, count)
	many := []string{}
	for _, f := range rangoArchivos(zoneScanFree + 1) {
		many = append(many, f["path"].(string))
	}
	if a := s.askZones(context.Background(), p, many, zoneAskTime); a.Missing() != 0 {
		t.Fatalf("con puesto: %q", a.Why)
	}
	for range cap(zoneScanMidSlots) {
		zoneScanMidSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(zoneScanMidSlots) {
			<-zoneScanMidSlots
		}
	})
	asked.Store(0)
	if a := s.askZones(context.Background(), p, many, zoneAskTime); a.Missing() != 0 || asked.Load() != 0 {
		t.Errorf("guardada: %d sin saber, %d preguntas", a.Missing(), asked.Load())
	}
	if a := s.askZones(context.Background(), p, append(many, "otra"), zoneAskTime); a.Missing() != len(many)+1 || asked.Load() != 0 {
		t.Errorf("sin puesto: %d sin saber, %d preguntas", a.Missing(), asked.Load())
	}

	// la política no se puede leer
	s = rangoServer(t, nil, func(string, map[string]any) (any, *jigd.Error) {
		return nil, &jigd.Error{Code: "Internal", Message: "no"}
	})
	if a := s.askZones(context.Background(), p, []string{"a"}, zoneAskTime); !a.Unknown("a") || a.Note("a") != nil {
		t.Errorf("política ilegible: %+v", a)
	}
}

// Las zonas son las del tronco que se mira: que principal no proteja nada no vale para otro, ni al revés, y lo guardado de uno
// no sirve para el otro. Las insignias solo se pintan en principal.
func TestZonasDelTroncoQueSeMira(t *testing.T) {
	p := store.Project{JigdProject: "p"}
	s := rangoServer(t, nil, func(op string, args map[string]any) (any, *jigd.Error) {
		if op == "approval_policy" && args["trunk"] == nil {
			return map[string]any{"enabled": false, "zones": []any{}}, nil
		}
		return nil, nil
	})
	v1 := jigd.WithTrunk(context.Background(), "v1")
	for _, ctx := range []context.Context{context.Background(), v1} {
		want := jigd.TrunkOf(ctx) != ""
		if a := s.askZones(ctx, p, []string{"pagos/a.go"}, zoneAskTime); (a.Note("pagos/a.go") != nil) != want || a.Missing() != 0 {
			t.Errorf("tronco %q: %+v", jigd.TrunkOf(ctx), a)
		}
	}
	if a := s.badgeZones(v1, p, []string{"pagos/a.go"}); a.Union() != nil {
		t.Errorf("insignia en otro tronco: %+v", a)
	}
}

// Donde se escribe, lo que no se sabe se dice: en el editor y al mover o eliminar, también una carpeta que no se recorrió.
func TestEscribirSinSaberLaZonaSeDice(t *testing.T) {
	p := store.Project{JigdProject: "p"}
	falla := rangoServer(t, nil, func(op string, _ map[string]any) (any, *jigd.Error) {
		if op == "zone_for" {
			return nil, &jigd.Error{Code: "Internal", Message: "no"}
		}
		return nil, nil
	})
	if note, unsure := falla.editZone(context.Background(), p, "a.go", ""); note != nil || unsure == "" {
		t.Errorf("editor: %+v %q", note, unsure)
	}
	vm := vcodigo.GestionVM{ZoneProject: p, ZonePaths: []string{"a"}}
	falla.gestionZones(context.Background(), &vm)
	if vm.Zone != nil || vm.ZoneUnsure == "" {
		t.Errorf("mover: %+v %q", vm.Zone, vm.ZoneUnsure)
	}
	s := rangoServer(t, nil, nil)
	vm = vcodigo.GestionVM{ZoneProject: p, ZonePaths: []string{"src"}, ZoneUnread: true}
	s.gestionZones(context.Background(), &vm)
	if !strings.Contains(vm.ZoneUnsure, "demasiados archivos") {
		t.Errorf("carpeta sin recorrer: %q", vm.ZoneUnsure)
	}
}

// Al mover un archivo se pregunta por donde queda de verdad: «pagos/» es «pagos/a.go», y un destino que no vale no se pregunta.
func TestMoverPreguntaPorElDestinoQueSeEscribe(t *testing.T) {
	s := rangoServer(t, nil, nil)
	for dest, want := range map[string][]string{"pagos/": {"src/a.go", "pagos/a.go"}, "../x": {"src/a.go"}} {
		vm := vcodigo.GestionVM{Move: true, Form: vcodigo.GestionForm{Orig: "src/a.go", Dest: dest}}
		s.gestionFill(context.Background(), vbase.ProjectRef{}, &vm, gestionSnap{Exists: true, Count: 1})
		if !slices.Equal(vm.ZonePaths, want) {
			t.Errorf("%q: %v", dest, vm.ZonePaths)
		}
	}
}
