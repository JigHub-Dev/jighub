package terminal

// Lo de un agente: su horario, en qué troncos puede entrar, cuánto usan sus tokens y, visto por él mismo, sus topes.
// Ponerlos es de quien responde por él, en la web.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func ordenesAgenteCuenta() []orden {
	return []orden{
		{ruta: "agente horario", args: "<agente>", n: 1, hacer: (*peticion).agenteHorario,
			ayuda: "Cuándo puede entrar cambios un agente y si ahora puede. Lo ve el propio agente y quien lo administra."},
		{ruta: "agente troncos", args: "<agente>", n: 1, hacer: (*peticion).agenteTroncos, ayuda: "En qué troncos puede entrar un agente."},
		{ruta: "agente uso", args: "<agente>", opts: "[--dias N]", n: 1, valores: []string{"dias"}, hacer: (*peticion).agenteUso,
			ayuda: "Peticiones, errores y rechazos de cada token de un agente que administras."},
		{ruta: "mis-topes", hacer: (*peticion).misTopes,
			ayuda: "Para un agente: sus topes de entradas por hora y de archivos, cuántas lleva y si está frenado, con el porqué. Con «jig land» directo, van en el permiso del agente y también los hace cumplir jig; un tope nuevo vale al renovarse, en 5 minutos como mucho."},
	}
}

var diasEnEspanol = map[string]string{"monday": "lunes", "tuesday": "martes", "wednesday": "miércoles", "thursday": "jueves",
	"friday": "viernes", "saturday": "sábado", "sunday": "domingo"}

func (p *peticion) agenteHorario() error {
	ruta, err := rutaAgente(p.args[0])
	if err != nil {
		return err
	}
	ruta += "/hours"
	return leer(p, ruta, nil, func(x struct {
		Agent      string     `json:"agent"`
		Timezone   string     `json:"timezone"`
		Days       []string   `json:"days"`
		From       string     `json:"from"`
		To         string     `json:"to"`
		CanWorkNow bool       `json:"can_work_now"`
		Until      *time.Time `json:"until"`
	}) {
		if x.Timezone == "" {
			p.di("%s no tiene horario: puede a cualquier hora.", linea(x.Agent))
		} else {
			dias := make([]string, len(x.Days))
			for i, d := range x.Days {
				if dias[i] = p.tr(diasEnEspanol[d]); dias[i] == "" {
					dias[i] = d
				}
			}
			p.di("%s: %s, de %s a %s (%s).", linea(x.Agent), linea(strings.Join(dias, ", ")), linea(x.From), linea(x.To), linea(x.Timezone))
		}
		ahora := "Ahora puede entrar cambios."
		if !x.CanWorkNow {
			ahora = p.tr("Ahora no puede entrar cambios.")
			if x.Until != nil {
				ahora = p.tr("Ahora no puede entrar cambios; vuelve a poder ") + fecha(*x.Until) + "."
			}
		}
		p.di("%s", ahora)
	})
}

func (p *peticion) agenteTroncos() error {
	ruta, err := rutaAgente(p.args[0])
	if err != nil {
		return err
	}
	ruta += "/trunks"
	return leer(p, ruta, nil, func(x struct {
		Agent  string   `json:"agent"`
		All    bool     `json:"all"`
		Trunks []string `json:"trunks"`
	}) {
		if x.All {
			p.di("%s puede entrar en cualquier tronco.", linea(x.Agent))
			return
		}
		if len(x.Trunks) == 0 {
			p.di("%s no puede entrar en ningún tronco.", linea(x.Agent))
			return
		}
		p.di("%s solo puede entrar en: %s", linea(x.Agent), linea(strings.Join(x.Trunks, ", ")))
	})
}

func (p *peticion) agenteUso() error {
	ruta, err := rutaAgente(p.args[0])
	if err != nil {
		return err
	}
	ruta += "/usage"
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil {
			return err
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	return hecho(p, http.MethodGet, ruta, q, nil, p.pintarUso)
}

func (p *peticion) misTopes() error {
	return leer(p, "/api/v1/user/limits", nil, func(x struct {
		PerHour  int        `json:"per_hour"`
		MaxFiles int        `json:"max_files"`
		LastHour int        `json:"last_hour"`
		Stopped  bool       `json:"stopped"`
		Reason   string     `json:"reason"`
		Until    *time.Time `json:"until"`
	}) {
		tope := func(n int) string {
			if n <= 0 {
				return p.tr("sin tope")
			}
			return n10(uint64(n))
		}
		p.di("Entradas por hora: %s (llevas %d en la última).", tope(x.PerHour), x.LastHour)
		p.di("Archivos por entrada: %s.", tope(x.MaxFiles))
		if !x.Stopped {
			return
		}
		vuelta := p.tr("hasta que te reanuden")
		if x.Until != nil {
			vuelta = "vuelve " + fecha(*x.Until)
		}
		p.di("Frenado: %s (%s).", linea(x.Reason), vuelta)
	})
}
