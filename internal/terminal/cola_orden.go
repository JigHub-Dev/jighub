package terminal

// jh cola ordenar: varios issues de la cola de una vez (POST …/queue/order).

import (
	"net/http"
	"strconv"
	"strings"
)

func ordenesColaOrden() []orden {
	return []orden{{ruta: "cola ordenar", args: "<org/proyecto> [números]", opts: "[--plan N] [--prioridad alta|normal|baja]", n: 1, mas: 1,
		valores: []string{"plan", "prioridad"}, hacer: (*peticion).colaOrdenar,
		ayuda: "Pone delante varios issues de la cola en el orden que des (12,7,30), o con --plan N todo lo que cuelga del issue N y esté en la cola.\n--prioridad se la pone antes a todos. Vale dentro de cada prioridad. Solo personas que gestionan issues."}}
}

func (p *peticion) colaOrdenar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	var numeros []int
	if len(p.args) > 1 {
		for _, v := range strings.FieldsFunc(p.args[1], func(r rune) bool { return r == ',' || r == ' ' }) {
			n, err := strconv.Atoi(strings.TrimPrefix(v, "#"))
			if err != nil || n < 1 {
				return uso("Los números van separados por comas: 12,7,30.")
			}
			numeros = append(numeros, n)
		}
	}
	plan := 0
	if v := p.valores["plan"]; v != "" {
		if plan, err = strconv.Atoi(strings.TrimPrefix(v, "#")); err != nil || plan < 1 {
			return uso("--plan es el número de un issue.")
		}
	}
	if (plan == 0) == (len(numeros) == 0) {
		return uso("Di los números (12,7,30) o --plan N, una de las dos cosas.")
	}
	if plan > 0 {
		cuerpo["plan"] = plan
	} else {
		cuerpo["numbers"] = numeros
	}
	if v := p.valores["prioridad"]; v != "" {
		cuerpo["priority"] = v
	}
	return hecho(p, http.MethodPost, base+"/queue/order", nil, cuerpo, func(x struct {
		Done      []int `json:"done"`
		NotQueued []int `json:"not_queued"`
		Mixed     bool  `json:"mixed"`
	}) {
		lista := func(ns []int) string {
			v := make([]string, len(ns))
			for k, n := range ns {
				v[k] = "#" + strconv.Itoa(n)
			}
			return strings.Join(v, " ")
		}
		if len(x.Done) == 0 {
			p.di("No había nada que ordenar en la cola.")
		} else {
			p.di("Delante, en este orden: %s", lista(x.Done))
		}
		if x.Mixed {
			p.di("Son de varias prioridades: salen por prioridad y el orden vale dentro de cada una.")
		}
		if len(x.NotQueued) > 0 {
			p.di("No están en la cola: %s", lista(x.NotQueued))
		}
	})
}
