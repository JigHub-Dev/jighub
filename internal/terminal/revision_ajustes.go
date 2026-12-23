package terminal

// `jh propuesta ajustes`: los ajustes de revisión de las propuestas (GET y PUT …/proposals/settings). Quién puede, y qué no puede
// relajar un agente, lo decide el servidor.

import (
	"net/http"
	"strconv"
	"strings"
)

func ordenesAjustesRevision() []orden {
	return []orden{
		{ruta: "propuesta ajustes", args: "<org/proyecto>", opts: "[--exigir si|no] [--caducar si|no] [--vistos N] [--responsables si|no] [--etiquetas T | --etiquetas-de ARCHIVO] [--recordar DÍAS] [--resueltas si|no] [--quietas DÍAS] [--cierre DÍAS]", n: 1,
			valores: []string{"exigir", "caducar", "vistos", "responsables", "etiquetas", "etiquetas-de", "recordar", "resueltas", "quietas", "cierre"}, hacer: (*peticion).ajustesRevision,
			ayuda: "Los ajustes de revisión: pedir visto bueno para unir, cuántos (1 a 6) y si caen al entrar una versión nueva. Con --responsables, se pide\nsola la revisión a los de CODEOWNERS. --etiquetas pone solas las etiquetas según las rutas, una regla «patrón = etiqueta»\npor línea (vacío las quita). --recordar avisa a quien tiene pendiente revisar tras esos días sin\nactividad (0 lo apaga). Con --resueltas, no se une con conversaciones sin resolver. --quietas avisa de una propuesta tras\nesos días sin movimiento (7 a 365; 0 no las cierra) y --cierre dice cuántos días más hasta cerrarla. Los responsables, las\netiquetas, el recordatorio y el cierre los cambia una persona. Sin opciones, los enseña."},
	}
}

type ajustesRevisionAPI struct {
	Required bool   `json:"review_required"`
	Dismiss  bool   `json:"review_dismiss_on_push"`
	Min      int    `json:"review_min"`
	Owners   bool   `json:"review_ask_owners"`
	Labels   string `json:"label_rules"`
	Reminder int    `json:"review_reminder_days"`
	Resolved bool   `json:"require_resolved"`
	Stale    bool   `json:"stale_enabled"`
	Days     int    `json:"stale_days"`
	Close    int    `json:"stale_close_days"`
}

func (p *peticion) pintarAjustesRevision(a ajustesRevisionAPI) {
	switch {
	case !a.Required:
		p.di("Unir no pide visto bueno.")
	case a.Min > 1:
		p.di("Unir pide %d vistos buenos.", a.Min)
	default:
		p.di("Unir pide un visto bueno.")
	}
	if a.Dismiss {
		p.di("El visto bueno cae al entrar una versión nueva.")
	}
	if a.Owners {
		p.di("Se pide sola la revisión a los responsables de CODEOWNERS.")
	}
	if a.Labels != "" {
		p.di("Etiquetas por ruta:")
		for _, l := range strings.Split(a.Labels, "\n") {
			p.di("  %s", linea(l))
		}
	}
	if a.Reminder > 0 {
		p.di("A quien tiene pendiente revisar se le recuerda tras %d días sin actividad.", a.Reminder)
	}
	if a.Resolved {
		p.di("Unir pide las conversaciones resueltas.")
	}
	if a.Stale {
		p.di("Una propuesta sin movimiento se avisa a los %d días y se cierra %d días después.", a.Days, a.Close)
	} else {
		p.di("Las propuestas sin movimiento no se cierran solas.")
	}
}

func (p *peticion) ajustesRevision() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/proposals/settings"
	in := map[string]any{}
	for opcion, campo := range map[string]string{"exigir": "review_required", "caducar": "review_dismiss_on_push", "responsables": "review_ask_owners", "resueltas": "require_resolved"} {
		switch p.valores[opcion] {
		case "":
		case "si", "sí":
			in[campo] = true
		case "no":
			in[campo] = false
		default:
			return fallo(salidaUso, "--"+opcion+" es «si» o «no».")
		}
	}
	if v := p.valores["vistos"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 6 {
			return fallo(salidaUso, "--vistos va de 1 a 6.")
		}
		in["review_min"] = n
	}
	_, directas := p.valores["etiquetas"]
	_, deArchivo := p.valores["etiquetas-de"]
	if directas || deArchivo {
		reglas, err := p.texto("etiquetas", false)
		if err != nil {
			return err
		}
		in["label_rules"] = reglas
	}
	if v, ok := p.valores["recordar"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 90 {
			return fallo(salidaUso, "--recordar va de 1 a 90 días; 0 lo apaga.")
		}
		in["review_reminder_days"] = n
	}
	if v, ok := p.valores["quietas"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n != 0 && (n < 7 || n > 365) {
			return fallo(salidaUso, "--quietas va de 7 a 365 días; 0 no las cierra.")
		}
		in["stale_enabled"] = n > 0
		if n > 0 {
			in["stale_days"] = n
		}
	}
	if v, ok := p.valores["cierre"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 365 {
			return fallo(salidaUso, "--cierre va de 1 a 365 días.")
		}
		in["stale_close_days"] = n
	}
	if len(in) == 0 {
		return leer(p, ruta, nil, p.pintarAjustesRevision)
	}
	return hecho(p, http.MethodPut, ruta, nil, in, p.pintarAjustesRevision)
}
