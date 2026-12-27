package terminal

// «jh analisis ajustes»: lo que el análisis le pide a las propuestas (GET y PUT …/analysis/settings) y si sigues sus avisos
// (GET …/analysis/follow).

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
)

func ordenesAnalisisAjustes() []orden {
	return []orden{{ruta: "analisis ajustes", args: argsProyecto,
		opts: "[--gravedad critical|high|medium|low|ninguna] [--cobertura N] [--notificar si|no] [--todo-lo-abierto si|no] [--visto M]", n: 1,
		valores: []string{"gravedad", "cobertura", "notificar", "todo-lo-abierto", "visto"}, hacer: (*peticion).analisisAjustes,
		ayuda: "Sin opciones, enseña lo que el análisis pide a las propuestas y si sigues sus avisos (se siguen con «analisis avisar»).\nCon opciones cambia solo lo que digas: --gravedad (desde cuál un resultado nuevo impide entrar; ninguna lo quita), --cobertura (mínimo\nde las líneas tocadas; 0 lo quita), --notificar (avisar a quien mantiene de un resultado de seguridad grave) y --todo-lo-abierto\n(contar todo, no solo lo nuevo). Cambiar pide administrar el proyecto; un agente solo puede apretar.\nCon --visto (la marca que enseña al leerlos) no pisa lo que otro cambió desde entonces."}}
}

type ajustesAnalisis struct {
	GateSeverity string `json:"gate_severity"`
	GateCoverage int    `json:"gate_coverage"`
	Notify       bool   `json:"notify"`
	GateAll      bool   `json:"gate_all"`
}

// cambiosDeAnalisis lee las opciones; sin ninguna devuelve nil.
func (p *peticion) cambiosDeAnalisis() ([]func(*ajustesAnalisis), error) {
	var cambios []func(*ajustesAnalisis)
	if v, ok := p.valores["gravedad"]; ok {
		if !slices.Contains([]string{"critical", "high", "medium", "low", "ninguna"}, v) {
			return nil, uso("--gravedad es critical, high, medium, low o ninguna.")
		}
		if v == "ninguna" {
			v = ""
		}
		cambios = append(cambios, func(a *ajustesAnalisis) { a.GateSeverity = v })
	}
	if v, ok := p.valores["cobertura"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 100 {
			return nil, uso("--cobertura va de 0 a 100.")
		}
		cambios = append(cambios, func(a *ajustesAnalisis) { a.GateCoverage = n })
	}
	for _, o := range []struct {
		nombre string
		poner  func(*ajustesAnalisis, bool)
	}{
		{"notificar", func(a *ajustesAnalisis, si bool) { a.Notify = si }},
		{"todo-lo-abierto", func(a *ajustesAnalisis, si bool) { a.GateAll = si }},
	} {
		v, ok := p.valores[o.nombre]
		if !ok {
			continue
		}
		if v != "si" && v != "sí" && v != "no" {
			return nil, uso("--" + o.nombre + " es «si» o «no».")
		}
		cambios = append(cambios, func(a *ajustesAnalisis) { o.poner(a, v != "no") })
	}
	return cambios, nil
}

func (p *peticion) pintaAjustesAnalisis(a ajustesAnalisis) {
	gravedad, cobertura, cuenta, notifica := p.tr("sin umbral"), p.tr("sin mínimo"), p.tr("solo lo nuevo"), "no"
	if a.GateSeverity != "" {
		gravedad = linea(a.GateSeverity) + p.tr(" o más")
	}
	if a.GateCoverage > 0 {
		cobertura = strconv.Itoa(a.GateCoverage) + " %"
	}
	if a.GateAll {
		cuenta = p.tr("todo lo abierto")
	}
	if a.Notify {
		notifica = "sí"
	}
	p.di("Impide entrar: %s. Cobertura mínima: %s. Cuenta %s. Avisa a quien mantiene: %s.", gravedad, cobertura, cuenta, notifica)
}

func (p *peticion) analisisAjustes() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cambios, err := p.cambiosDeAnalisis()
	if err != nil {
		return err
	}
	ruta := base + "/analysis/settings"
	var datos json.RawMessage
	leida, err := p.leerParaCambiar(ruta, &datos)
	if err != nil {
		return err
	}
	var actual ajustesAnalisis
	entero := map[string]any{}
	if json.Unmarshal(datos, &actual) != nil || json.Unmarshal(datos, &entero) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	if len(cambios) > 0 {
		for _, cambiar := range cambios {
			cambiar(&actual)
		}
		return escribirSiSigue(p, http.MethodPut, ruta, actual, leida, "analisis ajustes", p.pintaAjustesAnalisis)
	}
	if _, hay := p.valores["visto"]; hay {
		return uso("--visto va con lo que cambias: --gravedad, --cobertura, --notificar o --todo-lo-abierto.")
	}
	seguidos, err := p.api(http.MethodGet, base+"/analysis/follow", nil, nil)
	if err != nil {
		return err
	}
	var x struct {
		Follow bool `json:"follow"`
	}
	if json.Unmarshal(seguidos, &x) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	entero["follow"] = x.Follow
	junto, err := json.Marshal(entero)
	if err != nil {
		return err
	}
	if err := pintarRespuesta(p, junto, func(a ajustesAnalisis) {
		p.pintaAjustesAnalisis(a)
		if x.Follow {
			p.di("Sigues sus avisos.")
		} else {
			p.di("No sigues sus avisos.")
		}
	}); err != nil {
		return err
	}
	p.decirMarca(leida)
	return nil
}
