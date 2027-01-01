package zoom

import (
	"testing"
	"time"
)

func historiaSeguida(n int) []cambio {
	at := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	c := make([]cambio, n)
	for i := range c {
		c[i] = cambio{tx: uint64(i + 1), at: at.Add(time.Duration(i) * time.Minute), agente: "bot", tarea: "t"}
		c[i].tocar([]string{"internal/web/a.go"})
	}
	return c
}

// Un capítulo cerrado con título no se vuelve a cortar, digan lo que digan las reglas; lo demás se parte como siempre.
func TestUnCapituloTituladoConservaSusLimites(t *testing.T) {
	c := historiaSeguida(1000)
	titulos := []guardado{{desde: 100, hasta: 700, cerrado: true, llegada: c[99].at, t: Titulo{ES: "Uno", EN: "One"}}}
	h := agrupar("p", c, nil, nil, nil, titulos)
	var got []Capitulo
	for _, x := range h.Capitulos {
		if x.Desde == 100 {
			got = append(got, x)
		}
	}
	if len(got) != 1 || got[0].Hasta != 700 || got[0].Titulo == nil || got[0].Pendiente || got[0].Cierre == CierreAbierto {
		t.Fatalf("el titulado: %+v", got)
	}
	total := 0
	for i, x := range h.Capitulos {
		total += x.Cambios
		if i > 0 && x.Hasta+1 != h.Capitulos[i-1].Desde {
			t.Errorf("hueco o solape entre %s y %s", x.ID, h.Capitulos[i-1].ID)
		}
	}
	if total != 1000 {
		t.Errorf("cambios repartidos: %d", total)
	}
	// Si la historia se reescribió (otra hora en ese @N), la fila no vale.
	titulos[0].llegada = c[99].at.Add(time.Hour)
	for _, x := range agrupar("p", c, nil, nil, nil, titulos).Capitulos {
		if x.Titulo != nil || x.Guardado != 0 {
			t.Errorf("una fila de otra historia: %+v", x.ID)
		}
	}
}

func TestCuandoSeEnsenaYQueQuedaPendiente(t *testing.T) {
	parte := historiaSeguida(100)
	titulo := Titulo{ES: "Uno", EN: "One"}
	persona := Titulo{ES: "Uno", EN: "One", PorPersona: true}
	for _, x := range []struct {
		nombre            string
		g                 guardado
		cierre            Cierre
		ensena, pendiente bool
	}{
		{"abierto, cubre la mitad", guardado{hasta: 50, t: titulo}, CierreAbierto, true, false},
		{"abierto, cubre menos", guardado{hasta: 49, t: titulo}, CierreAbierto, false, false},
		{"cerrado después de escrito", guardado{hasta: 10, t: titulo}, CierrePausa, true, true},
		{"cerrado y titulado cerrado", guardado{hasta: 100, cerrado: true, t: titulo}, CierrePausa, true, false},
		{"se partió", guardado{hasta: 300, t: titulo}, CierreTema, false, true},
		{"de una persona no queda pendiente", guardado{hasta: 10, t: persona}, CierrePausa, true, false},
		{"lo quitó una persona", guardado{hasta: 100, t: Titulo{PorPersona: true}}, CierrePausa, false, false},
	} {
		c := Capitulo{Desde: 1, Hasta: 100, Cierre: x.cierre}
		x.g.aplicar(&c, parte)
		if (c.Titulo != nil) != x.ensena || c.Pendiente != x.pendiente {
			t.Errorf("%s: enseña %v, pendiente %v", x.nombre, c.Titulo != nil, c.Pendiente)
		}
	}
}
