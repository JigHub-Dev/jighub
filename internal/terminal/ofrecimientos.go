package terminal

// Ofrecerse a ayudar en un proyecto que busca ayuda. Todo lo decide /api/v1; nada de esto da permisos ni roles.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/enclaro"
)

func ordenesOfrecimientos() []orden {
	return []orden{
		{ruta: "proyecto ofrecer-ayuda", args: "<org/proyecto> <texto>", opts: "[--area T] [--issue N]", n: 2, valores: []string{"area", "issue"}, hacer: (*peticion).proyectoOfrecerAyuda,
			ayuda: "Ofrécete a ayudar en un proyecto que busca ayuda. No da permisos. Uno abierto por persona (con sus agentes) y proyecto."},
		{ruta: "proyecto ofrecimientos", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoOfrecimientos,
			ayuda: "Tu ofrecimiento de ayuda y, si mantienes el proyecto, la lista entera."},
		{ruta: "proyecto ofrecimiento-retirar", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoOfrecimientoRetirar,
			ayuda: "Retira el ofrecimiento de ayuda que está abierto."},
		{ruta: "proyecto ofrecimiento-contestar", args: "<org/proyecto> <id> <texto>", n: 3, hacer: (*peticion).proyectoOfrecimientoContestar,
			ayuda: "Contesta un ofrecimiento sin decidir nada. Lo hace quien mantiene el proyecto."},
		{ruta: "proyecto ofrecimiento-aceptar", args: "<org/proyecto> <id>", opts: "[--texto T]", n: 2, valores: []string{"texto"}, hacer: (*peticion).proyectoOfrecimientoAceptar,
			ayuda: "Acepta un ofrecimiento. Lo hace una persona que mantiene el proyecto. No da acceso: se invita aparte."},
		{ruta: "proyecto ofrecimiento-rechazar", args: "<org/proyecto> <id>", opts: "[--texto T]", n: 2, valores: []string{"texto"}, hacer: (*peticion).proyectoOfrecimientoRechazar,
			ayuda: "Rechaza un ofrecimiento. Lo hace una persona que mantiene el proyecto."},
		{ruta: "proyecto buscar-ayuda", args: "<org/proyecto> <si|no>", n: 2, hacer: (*peticion).proyectoBuscarAyuda,
			ayuda: "Marca o quita que el proyecto busca ayuda. Apagado, nadie puede ofrecerse."},
	}
}

type ofrecimientoJSON struct {
	ID          string    `json:"id"`
	By          string    `json:"by"`
	Responsible string    `json:"responsible"`
	Area        string    `json:"area"`
	Issue       int       `json:"issue"`
	Text        string    `json:"text"`
	Status      string    `json:"status"`
	Reply       string    `json:"reply"`
	RepliedBy   string    `json:"replied_by"`
	CreatedAt   time.Time `json:"created_at"`
	Hidden      bool      `json:"hidden"`
}

func (p *peticion) ofrecimiento(o ofrecimientoJSON) {
	by := "@" + linea(o.By)
	if o.Responsible != "" {
		by += " (responde @" + linea(o.Responsible) + ")"
	}
	p.di("%s  %s  %s  %s", linea(o.ID), by, linea(enclaro.F(o.Status)), o.CreatedAt.UTC().Format("2006-01-02"))
	if o.Area != "" {
		p.di("  área: %s", linea(o.Area))
	}
	if o.Issue > 0 {
		p.di("  tarea #%d", o.Issue)
	}
	p.di("  %s", linea(o.Text))
	if o.Hidden {
		p.di("  oculto por quien modera (jh moderar retiradas dice el motivo)")
	}
	if o.Reply != "" {
		p.di("  respuesta de @%s: %s", linea(o.RepliedBy), linea(o.Reply))
	}
}

func (p *peticion) proyectoOfrecerAyuda() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{"text": p.args[1]}
	if v, ok := p.valores["area"]; ok {
		in["area"] = v
	}
	if v, ok := p.valores["issue"]; ok {
		n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(v), "#"))
		if err != nil || n < 1 {
			return uso("--issue es el número de la tarea.")
		}
		in["issue"] = n
	}
	return hecho(p, http.MethodPost, base+"/help-offers", nil, in, func(o ofrecimientoJSON) {
		p.di("Enviado a quien mantiene. No tienes ningún permiso nuevo.")
		p.ofrecimiento(o)
	})
}

func (p *peticion) proyectoOfrecimientos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/help-offers", nil, func(v struct {
		Wanted bool               `json:"wanted"`
		Mine   *ofrecimientoJSON  `json:"mine"`
		Offers []ofrecimientoJSON `json:"offers"`
	}) {
		if v.Wanted {
			p.di("Este proyecto busca ayuda.")
		} else {
			p.di("Este proyecto no ha marcado que busca ayuda.")
		}
		if v.Mine != nil {
			p.di("Tu ofrecimiento:")
			p.ofrecimiento(*v.Mine)
		}
		if len(v.Offers) > 0 {
			p.di("Ofrecimientos: %d", len(v.Offers))
			for _, o := range v.Offers {
				p.ofrecimiento(o)
			}
		}
	})
}

func (p *peticion) proyectoOfrecimientoRetirar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, base+"/help-offers", nil, nil, func(struct{}) {
		p.di("Ofrecimiento retirado.")
	})
}

// ofrecimientoRuta es la ruta de un ofrecimiento; el id no puede llevar a otra parte de la API.
func (p *peticion) ofrecimientoRuta(end string) (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(p.args[1])
	if id == "" || strings.ContainsAny(id, "/?#%.") {
		return "", uso("El id es el que da «proyecto ofrecimientos».")
	}
	return base + "/help-offers/" + url.PathEscape(id) + end, nil
}

func (p *peticion) proyectoOfrecimientoContestar() error {
	path, err := p.ofrecimientoRuta("/reply")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, path, nil, map[string]any{"text": p.args[2]}, func(o ofrecimientoJSON) {
		p.ofrecimiento(o)
	})
}

func (p *peticion) proyectoOfrecimientoAceptar() error {
	return p.decidirOfrecimiento("aceptar", p.tr("Aceptado. No le da acceso: si lo necesita, invítalo desde los ajustes de acceso del proyecto."))
}

func (p *peticion) proyectoOfrecimientoRechazar() error {
	return p.decidirOfrecimiento("rechazar", "Rechazado.")
}

func (p *peticion) decidirOfrecimiento(decision, done string) error {
	path, err := p.ofrecimientoRuta("/decision")
	if err != nil {
		return err
	}
	in := map[string]any{"decision": decision}
	if v, ok := p.valores["texto"]; ok {
		in["text"] = v
	}
	return hecho(p, http.MethodPost, path, nil, in, func(o ofrecimientoJSON) {
		p.di("%s", done)
		p.ofrecimiento(o)
	})
}

func (p *peticion) proyectoBuscarAyuda() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	v := p.args[1]
	if v != "si" && v != "no" {
		return uso("Indica si o no.")
	}
	return hecho(p, http.MethodPut, base+"/help-wanted", nil, map[string]any{"wanted": v == "si"}, func(x struct {
		Wanted bool `json:"wanted"`
	}) {
		if x.Wanted {
			p.di("El proyecto busca ayuda.")
		} else {
			p.di("El proyecto ya no busca ayuda.")
		}
	})
}
