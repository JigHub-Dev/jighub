package estadisticas

import (
	"strings"
	"testing"
	"time"
)

func TestRevisar(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	h := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }
	total, grupos := Revisar([]LandRevisado{
		{En: t0, Autor: DeAgente, Antes: true},
		{En: t0, Autor: DeAgente, Persona: h(2), Agente: true},
		{En: t0, Autor: DeAgente, Agente: true},
		{En: t0, Autor: DePersona, Persona: h(4)},
		{En: t0},
	}, []PropuestaRevisada{
		{Autor: DeAgente, Abierta: t0, Unida: h(3), Persona: h(1), Aprobada: h(2)},
		{Autor: DeAgente, Abierta: t0, Unida: h(3), Agente: true},
		{Autor: DePersona, Abierta: t0},
	})
	l := total.Lands
	if l.Entraron != 5 || l.AntesDeEntrar != 1 || l.Despues != 2 || l.SoloAgentes != 1 || l.Nadie != 1 {
		t.Errorf("cambios: %+v", l)
	}
	if l.HastaRevision.N != 2 || l.HastaRevision.Mediana != 3*time.Hour {
		t.Errorf("hasta la revisión: %+v", l.HastaRevision)
	}
	p := total.Propuestas
	if p.Abiertas != 3 || p.ConPersona != 1 || p.SoloAgentes != 1 || p.SinNadie != 1 || p.Unidas != 2 || p.UnidasSinPersona != 1 {
		t.Errorf("propuestas: %+v", p)
	}
	if p.HastaRevision.Mediana != time.Hour || p.HastaAprobar.Mediana != 2*time.Hour {
		t.Errorf("esperas: %+v %+v", p.HastaRevision, p.HastaAprobar)
	}
	if len(grupos) != 3 || grupos[0].Lands.Entraron != 1 || grupos[1].Lands.Entraron != 3 || grupos[2].Lands.Nadie != 1 {
		t.Errorf("grupos: %+v", grupos)
	}

	var b strings.Builder
	if err := EscribirRevisionCSV(&b, Revision{Total: total, Grupos: grupos, SinCheck: 7}); err != nil {
		t.Fatal(err)
	}
	filas := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(filas) != 5 || !strings.HasPrefix(filas[1], "total,5,1,2,1,1,10800,3,") || !strings.HasSuffix(filas[1], ",7,0,0,0") {
		t.Errorf("csv:\n%s", b.String())
	}
}

func TestPercentilYSemanas(t *testing.T) {
	var ds []time.Duration
	for i := 10; i >= 1; i-- {
		ds = append(ds, time.Duration(i)*time.Hour)
	}
	if e := espera(ds); e.N != 10 || e.Mediana != 5*time.Hour+30*time.Minute || e.P90 != 9*time.Hour {
		t.Errorf("espera: %+v", e)
	}
	if e := espera([]time.Duration{time.Minute}); e.P90 != time.Minute {
		t.Errorf("un caso: %+v", e)
	}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	dia := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	s := PorSemanas(t0, dia(10), []PropuestaRevisada{
		{Abierta: dia(1), Persona: dia(2), Unida: dia(4)},
		{Abierta: dia(8)},
		{Abierta: dia(-1), Unida: dia(2)},
	})
	if len(s) != 2 || s[0].Abiertas != 1 || s[0].HastaRevision.Mediana != 24*time.Hour || s[0].HastaUnir.Mediana != 72*time.Hour ||
		s[1].Abiertas != 1 || s[1].HastaUnir.N != 0 || !s[1].Desde.Equal(dia(7)) {
		t.Errorf("semanas: %+v", s)
	}
}

func TestAQuienEspera(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	h := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }
	base := PropuestaParada{Numero: 1, Autor: "bot", Clase: DeAgente, Version: 2, Abierta: t0, VersionDesde: h(5)}
	con := func(f func(*PropuestaParada)) PropuestaParada {
		p := base
		f(&p)
		return p
	}
	for nombre, c := range map[string]struct {
		p      PropuestaParada
		vistos int
		papel  string
		cuenta string
		desde  time.Time
	}{
		"nadie opinó": {base, 0, EsperaAlguien, "", t0},
		"cambios pedidos": {con(func(p *PropuestaParada) {
			p.Opiniones = []Opinion{{Cuenta: "ana", Clase: DePersona, Version: 2, Cambios: true, En: h(6)}}
		}), 0, EsperaAutor, "bot", h(6)},
		"versión nueva tras pedir cambios": {con(func(p *PropuestaParada) {
			p.Opiniones = []Opinion{{Cuenta: "ana", Clase: DePersona, Version: 1, Cambios: true, En: h(1)}}
			p.Pedidas = []Pedida{{Cuenta: "ana", Clase: DePersona, En: h(1)}}
		}), 0, EsperaRevisor, "ana", h(5)},
		"pedida": {con(func(p *PropuestaParada) { p.Pedidas = []Pedida{{Cuenta: "beto", Clase: DePersona, En: h(2)}} }), 1, EsperaRevisor, "beto", h(2)},
		"aprobada": {con(func(p *PropuestaParada) {
			p.Opiniones = []Opinion{{Cuenta: "ana", Clase: DePersona, Version: 2, En: h(7)}}
		}), 1, EsperaUnir, "", h(7)},
		"falta otro visto": {con(func(p *PropuestaParada) {
			p.Opiniones = []Opinion{{Cuenta: "ana", Clase: DePersona, Version: 2, En: h(7)}}
		}), 2, EsperaAlguien, "", h(5)},
		"solo un agente": {con(func(p *PropuestaParada) {
			p.Opiniones = []Opinion{{Cuenta: "otro", Clase: DeAgente, Version: 2, En: h(7)}}
		}), 0, EsperaAlguien, "", h(5)},
		"retenida": {con(func(p *PropuestaParada) { p.Retenida, p.RetenidaDesde = true, h(8) }), 0, EsperaZona, "", h(8)},
	} {
		got := AQuien(c.p, c.vistos)
		if len(got) != 1 || got[0].Papel != c.papel || got[0].Cuenta != c.cuenta || !got[0].Desde.Equal(c.desde) {
			t.Errorf("%s: %+v", nombre, got)
		}
	}
	r := Resumir([]PropuestaParada{
		con(func(p *PropuestaParada) {
			p.Numero, p.Pedidas = 2, []Pedida{{Cuenta: "beto", Clase: DePersona, En: h(3)}, {Cuenta: "bot2", Clase: DeAgente, En: h(4)}}
		}),
		base,
	}, 0)
	if r.Abiertas != 2 || r.APersonas != 1 || r.AAgentes != 1 || r.ANadie != 1 || len(r.Propuestas) != 2 || r.Propuestas[0].Numero != 1 {
		t.Errorf("resumen: %+v", r)
	}
}
