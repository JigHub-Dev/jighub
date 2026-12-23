package espera

import "testing"

func TestLlevado(t *testing.T) {
	de := func(merged uint64, reqs ...PeticionDeTronco) Llevada {
		return Llevada{MergedTx: merged, Requests: reqs}
	}
	v1 := func(state string) PeticionDeTronco { return PeticionDeTronco{Trunk: "v1", State: state, As: 7} }
	v2 := PeticionDeTronco{Trunk: "v2", State: "waiting", Reason: "congelado"}
	for _, c := range []struct {
		nombre  string
		x       Llevada
		tronco  string
		cerrada bool
		motivo  string
		hecho   bool
		falta   bool
	}{
		{"llegó", de(3, v1("done")), "", false, MotivoLlevada, true, false},
		{"solo se mira el pedido", de(3, v1("done"), v2), "v1", false, MotivoLlevada, true, false},
		{"falta una", de(3, v1("done"), v2), "", false, MotivoPendiente, false, true},
		{"retenida", de(3, v1("held")), "", false, MotivoPendiente, false, true},
		{"sin entrar aún", de(0, v2), "", false, MotivoPendiente, false, true},
		{"una falló aunque quede otra", de(3, v1("failed"), v2), "", false, MotivoNoEntro, false, false},
		{"cerrada sin unir", de(0, v2), "", true, MotivoCerrada, false, false},
		{"nadie la pidió", de(3), "", false, MotivoNadieLaPidio, false, false},
		{"nadie la pidió a ese", de(3, v1("done")), "v9", false, MotivoNadieLaPidio, false, false},
	} {
		r, motivo := Llevado(c.x, c.tronco, c.cerrada)
		if motivo != c.motivo || (r.Hecho != "") != c.hecho || (r.Falta != "") != c.falta || (r.Imposible != "") != (!c.hecho && !c.falta) {
			t.Errorf("%s: %s %+v", c.nombre, motivo, r)
		}
	}
}

// Una propuesta sin unir que ya no puede entrar sola acaba la espera de la llevada con el motivo de «esperar propuesta».
func TestAtasco(t *testing.T) {
	abierta := leido[PropuestaAbierta](t, `{"number":2,"state":"open","version":2,"checks":[{"name":"ci","state":"pending"}]}`)
	borrador, roja := abierta, leido[PropuestaAbierta](t, `{"state":"open","version":2,"checks":[{"name":"ci","state":"fail"}]}`)
	borrador.State = "draft"
	pide := []Opinion{{Version: 2, Verdict: "request_changes", Counts: true}}
	vieja := []Opinion{{Version: 1, Verdict: "request_changes", Counts: true}}
	for _, c := range []struct {
		nombre    string
		p         PropuestaAbierta
		puntos    []Punto
		opiniones []Opinion
		motivo    string
	}{
		{"puede seguir", abierta, []Punto{{Key: "checks", State: "pending"}}, vieja, ""},
		{"congelada se abre sola", abierta, []Punto{{Key: "frozen", State: "blocked"}}, nil, ""},
		{"piden cambios", abierta, nil, pide, MotivoPidenCambios},
		{"en rojo", roja, nil, nil, MotivoFalla},
		{"choca", abierta, []Punto{{Key: "applies", State: "blocked"}}, nil, MotivoChoca},
		{"borrador", borrador, nil, nil, MotivoBorrador},
		{"ya unida", PropuestaAbierta{State: "merged"}, nil, pide, ""},
	} {
		if r := Atasco(c.p, c.puntos, c.opiniones); r.Motivo != c.motivo || (r.Imposible == "") != (c.motivo == "") {
			t.Errorf("%s: %+v", c.nombre, r)
		}
	}
}
