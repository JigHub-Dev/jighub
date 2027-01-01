package zoom

// El nivel 2: los pedidos del capítulo y, para lo que no es de ninguno, los encargos (los cambios de una conversación), que se
// juntan cuando varias hicieron la misma tarea. Lo que no junta con nada queda suelto.

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

type claveGrupo struct {
	issue           int
	persona, agente string
}

func agruparCapitulo(cap *Capitulo, c []cambio, pedidos map[uint64]pedido, deshechos map[uint64]bool) {
	var orden []claveGrupo
	grupos := map[claveGrupo][]cambio{}
	titulos := map[int]string{}
	for _, x := range c {
		k := claveGrupo{persona: x.persona, agente: x.agente}
		if p, ok := pedidos[x.tx]; ok {
			k = claveGrupo{issue: p.issue}
			titulos[p.issue] = p.titulo
		} else {
			cap.SinPedido++
		}
		if grupos[k] == nil {
			orden = append(orden, k)
		}
		grupos[k] = append(grupos[k], x)
	}

	// Los encargos con la misma tarea principal son el mismo trabajo.
	porTarea := map[string]claveGrupo{}
	for _, k := range orden {
		if k.issue > 0 {
			continue
		}
		t := tareaPrincipal(grupos[k])
		if t == "" {
			continue
		}
		if primero, ok := porTarea[t]; ok {
			grupos[primero] = append(grupos[primero], grupos[k]...)
			delete(grupos, k)
		} else {
			porTarea[t] = k
		}
	}

	// Un cambio solo cuya tarea ya está dentro de un encargo va con él.
	deTarea := map[string]claveGrupo{}
	for _, k := range orden {
		if k.issue == 0 && len(grupos[k]) > 1 {
			for _, x := range grupos[k] {
				if x.tarea != "" {
					deTarea[x.tarea] = k
				}
			}
		}
	}
	for _, k := range orden {
		if l := grupos[k]; k.issue == 0 && len(l) == 1 {
			if otro, ok := deTarea[l[0].tarea]; ok {
				grupos[otro] = append(grupos[otro], l[0])
				delete(grupos, k)
			}
		}
	}

	for _, k := range orden {
		l := grupos[k]
		if len(l) == 0 {
			continue
		}
		if k.issue == 0 && len(l) == 1 {
			cap.Sueltos = append(cap.Sueltos, l[0].tx)
			continue
		}
		slices.SortFunc(l, func(a, b cambio) int { return cmp.Compare(b.tx, a.tx) })
		ultimo, primero := l[0], l[len(l)-1]
		g := Grupo{
			ID:    "g" + strconv.FormatUint(primero.tx, 10),
			Clase: ClaseEncargo, Persona: k.persona, Agente: k.agente,
			Desde: primero.tx, Hasta: ultimo.tx, Inicio: primero.at, Fin: ultimo.at,
			Titulo: tareaPrincipal(l),
		}
		if g.Titulo == "" {
			g.Titulo = primero.titulo
		}
		tareas, agentes, partes := map[string]bool{}, map[string]bool{}, cuentaPartes{}
		for _, x := range l {
			g.Cambios = append(g.Cambios, x.tx)
			if x.tarea != "" {
				tareas[x.tarea] = true
			}
			agentes[x.persona+"/"+x.agente] = true
			partes.sumar(x)
			if x.persona != g.Persona {
				g.Persona = ""
			}
			if deshechos[x.tx] {
				g.Deshechos++
			}
		}
		g.Tareas, g.Agentes = len(tareas), len(agentes)
		g.Partes = principales(partes, func(_ string, n int) float64 { return float64(n) }, 3)
		switch {
		case k.issue > 0:
			g.ID, g.Clase, g.Issue, g.Titulo = "p"+strconv.Itoa(k.issue), ClasePedido, k.issue, titulos[k.issue]
			g.Persona, g.Agente = l[0].persona, ""
			if slices.ContainsFunc(l, func(x cambio) bool { return x.persona != g.Persona }) {
				g.Persona = ""
			}
			cap.NPedidos++
		case g.Agentes > 1:
			g.Clase, g.Agente = ClaseTarea, ""
		}
		cap.Grupos = append(cap.Grupos, g)
	}
	slices.SortStableFunc(cap.Grupos, func(a, b Grupo) int { return cmp.Compare(b.Hasta, a.Hasta) })
	slices.SortFunc(cap.Sueltos, func(a, b uint64) int { return cmp.Compare(b, a) })
}

// tareaPrincipal es la tarea con más cambios; la de quien dirige cuenta doble, y a igualdad gana la que llegó antes.
func tareaPrincipal(l []cambio) string {
	n := map[string]int{}
	primera := map[string]uint64{}
	for _, x := range l {
		if x.tarea == "" {
			continue
		}
		n[x.tarea]++
		if x.lider {
			n[x.tarea]++
		}
		if t, ok := primera[x.tarea]; !ok || x.tx < t {
			primera[x.tarea] = x.tx
		}
	}
	mejor := ""
	for t, v := range n {
		if mejor == "" || v > n[mejor] || v == n[mejor] && cmp.Or(cmp.Compare(primera[t], primera[mejor]), strings.Compare(t, mejor)) < 0 {
			mejor = t
		}
	}
	return mejor
}
