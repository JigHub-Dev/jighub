package espera

import "testing"

func TestSinAvanceDeUnaPropuesta(t *testing.T) {
	for _, c := range []struct {
		nombre string
		a      Abierta
		motivo string
	}{
		{"puede avanzar", Abierta{Pendientes: []string{"verde"}}, ""},
		{"borrador", Abierta{Borrador: true}, MotivoBorrador},
		{"cadena", Abierta{CadenaFallida: true, Faltan: 1}, MotivoCadena},
		{"solo faltan las pruebas sin aprobar", Abierta{SinAprobar: true, Pendientes: []string{"verde"}}, MotivoPruebasSinAprobar},
		{"falta además una revisión", Abierta{SinAprobar: true, Faltan: 1, Pendientes: []string{"verde"}}, ""},
		{"queda otra comprobación", Abierta{SinAprobar: true, Pendientes: []string{"verde", "analisis"}}, ""},
	} {
		if motivo, _ := SinAvance(c.a); motivo != c.motivo {
			t.Errorf("%s: %q", c.nombre, motivo)
		}
	}
}

func TestDependenciasYPruebas(t *testing.T) {
	if r, m := Dependencias(nil); r.Hecho == "" || m != MotivoDependencias {
		t.Errorf("sin ninguna: %+v %s", r, m)
	}
	if r, m := Dependencias([]Dependencia{{Number: 4, State: "merged"}, {Number: 5, State: "draft"}}); r.Falta != "que entre #5" || m != MotivoPendiente {
		t.Errorf("pendiente: %+v %s", r, m)
	}
	for _, estado := range []string{"closed", "reverted"} {
		if r, m := Dependencias([]Dependencia{{Number: 4, State: "open"}, {Number: 5, State: estado}}); r.Imposible == "" || m != MotivoDependenciaRota {
			t.Errorf("%s: %+v %s", estado, r, m)
		}
	}
	if r, _ := Pruebas(true); r.Falta == "" {
		t.Errorf("sin aprobar: %+v", r)
	}
	if r, m := Pruebas(false); r.Hecho == "" || m != MotivoPruebasLibres {
		t.Errorf("aprobadas: %+v %s", r, m)
	}
}
