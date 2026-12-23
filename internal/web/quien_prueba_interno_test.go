package web

import (
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func pintado(t *testing.T, c templ.Component) string {
	t.Helper()
	var b strings.Builder
	if err := c.Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func cajaDeUnir(quien jigd.Pruebas, puedeConectar bool) vbase.PropVM {
	vm := vbase.PropVM{P: proposals.Proposal{Number: 1, Rev: 1, State: proposals.StateOpen}, CanMerge: true, CanApprove: true, CanUpdate: true, Seen: 1,
		Checks: []proposals.Check{{Name: "verde", State: "pending", Title: "Verificación previa", Detail: "Todavía no tiene tronco."}}}
	vm.CV = vbase.ChangeVM{Page: vbase.Page{User: &store.User{Handle: "carmen"}, Proj: &vbase.ProjectRef{}, Status: &vbase.Status{Prueba: quien}, CanSettings: puedeConectar},
		Base: "/equipo/jig/propuestas/1"}
	return vm
}

func TestUnirSoloAvisaDeQueElServidorCorreSiHayQuien(t *testing.T) {
	const corre, enlace = "se ejecuta en la máquina que prueba", ">Conectar una máquina</a>"
	b := pintado(t, vrevision.PropMergeBox(cajaDeUnir(jigd.PruebasSolas, true)))
	if !strings.Contains(b, corre) || strings.Contains(b, enlace) {
		t.Fatalf("con quien pruebe: %s", b)
	}
	b = pintado(t, vrevision.PropMergeBox(cajaDeUnir(jigd.PruebasNadie, true)))
	if strings.Contains(b, corre) || !strings.Contains(b, enlace) || !strings.Contains(b, `href="/ajustes/maquinas#runners"`) {
		t.Fatalf("sin quien pruebe, quien puede conectar ve el enlace: %s", b)
	}
	if b = pintado(t, vrevision.PropMergeBox(cajaDeUnir(jigd.PruebasNadie, false))); strings.Contains(b, enlace) || strings.Contains(b, "/ajustes/maquinas") {
		t.Fatalf("quien no puede conectar no ve el enlace: %s", b)
	}
	if b = pintado(t, vrevision.PropMergeBox(cajaDeUnir(jigd.PruebasAlConectar, true))); strings.Contains(b, corre) || strings.Contains(b, enlace) {
		t.Fatalf("con la máquina apagada no se promete ni se pide conectar otra: %s", b)
	}
	if b = pintado(t, vrevision.PropMergeBox(cajaDeUnir(jigd.PruebasNoSeSabe, true))); strings.Contains(b, corre) || strings.Contains(b, enlace) {
		t.Fatalf("sin saberlo no se promete: %s", b)
	}
}

func TestUnirApagadoLlevaALoQueFalta(t *testing.T) {
	const ver, subir = `href="/equipo/jig/propuestas/1/archivos">Ver los cambios</a>`, `href="/equipo/jig/propuestas/1/actualizar">Subir una versión</a>`
	vm := cajaDeUnir(jigd.PruebasSolas, false)
	if b := pintado(t, vrevision.PropMergeBox(vm)); strings.Contains(b, ">Ver los cambios</a>") || strings.Contains(b, subir) {
		t.Fatalf("con Unir encendido no sobra nada al lado: %s", b)
	}
	vm.Seen = 0
	if b := pintado(t, vrevision.PropMergeBox(vm)); !strings.Contains(b, "disabled") || !strings.Contains(b, ver) {
		t.Fatalf("sin ver el diff: %s", b)
	}
	vm.MergeWhy = "Ya no entra limpia sobre la punta: hay que subir una versión nueva."
	if b := pintado(t, vrevision.PropMergeBox(vm)); !strings.Contains(b, subir) || strings.Contains(b, ">Ver los cambios</a>") {
		t.Fatalf("no entra limpia: %s", b)
	}
	vm.ActAs = &vbase.ActAsNotice{}
	if b := pintado(t, vrevision.PropMergeBox(vm)); !strings.Contains(b, `href="#prop-actas">Ver qué falta</a>`) || !strings.Contains(b, `id="prop-actas"`) {
		t.Fatalf("falta el permiso de la instalación: %s", b)
	}
}
