package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// El historial del derivado no se reescribe y lo lee quien no ve el original: de uno que no es público no dice ni nombre ni rango.
func TestTraerSoloNombraEnElHistorialUnOriginalPublico(t *testing.T) {
	motive, notes := proposals.PullHistory(store.Project{Visibility: authz.VisPublic}, "equipo/jig", 2, 3)
	if motive != "Trae @2..@3 de equipo/jig" || notes != "Lo nuevo de [equipo/jig](/equipo/jig) entre @2 y @3." {
		t.Errorf("público: %q %q", motive, notes)
	}
	doubt := int64(1)
	for _, o := range []store.Project{{Visibility: authz.VisPrivate}, {Visibility: authz.VisInternal}, {Visibility: authz.VisPublic, JigdDoubtMs: &doubt}} {
		if motive, notes := proposals.PullHistory(o, "equipo/jig", 2, 3); motive != "Trae lo nuevo del original" || notes != "" {
			t.Errorf("%s: %q %q", o.Visibility, motive, notes)
		}
	}
}

// La pantalla enseña las órdenes que cambian y la casilla sale sin marcar, solo para un original de otra organización.
func TestTraerEnsenaJigTomlYLaCasillaSaleSinMarcar(t *testing.T) {
	vm := vbase.PullVM{Pull: proposals.Pull{From: 1, To: 2, Foreign: true, Excluded: []string{"jig.toml"},
		Files: []proposals.PullFile{{Path: "a", Op: "modify"}}, Config: []proposals.ConfigChange{{Path: "jig.toml"}}},
		Config: []vbase.PullConfigVM{{Path: "jig.toml", Lines: []vbase.DiffLine{{Kind: '+', Text: `command = "sh x.sh"`}}}}}
	render := func() string {
		var b strings.Builder
		if err := vbase.PullPlanView(vm).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	page := render()
	for _, want := range []string{`name="con_jig"`, "sh x.sh", "No se trae", "protege con [approval]"} {
		if !strings.Contains(page, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(page, "checked") {
		t.Error("la casilla sale sin marcar")
	}
	vm.Config[0].Cut = true
	if page := render(); strings.Contains(page, `name="con_jig"`) || !strings.Contains(page, "No se puede enseñar entero") {
		t.Error("sin ver el diff entero no se ofrece la casilla")
	}
	vm.Config, vm.Pull.Config = nil, nil // jig.toml choca: no hay nada que marcar
	if page := render(); strings.Contains(page, `name="con_jig"`) || !strings.Contains(page, "no se puede mezclar solo") || strings.Contains(page, "lo marques") {
		t.Error("con choque en jig.toml no se habla de casilla")
	}
	vm.Config = []vbase.PullConfigVM{{Path: "jig.toml"}}
	vm.Pull.Foreign, vm.Pull.Excluded = false, nil
	if page := render(); strings.Contains(page, `name="con_jig"`) || strings.Contains(page, "protege con [approval]") {
		t.Error("de la misma organización no hay casilla ni aviso")
	}
}
