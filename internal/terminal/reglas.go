package terminal

// Reglas automáticas de issues y tableros (docs/diseno/AUTOMATIZACIONES.md). Quién puede y con qué alcance actúa cada regla lo
// decide el servidor: una regla creada con un token no puede más que ese token.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func ordenesReglas() []orden {
	return []orden{
		{ruta: "reglas", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).reglas,
			ayuda: "Las reglas automáticas del proyecto: qué hacen, si están encendidas y por qué se apagaron. Pide ajustar el proyecto."},
		{ruta: "regla crear", args: "<org/proyecto>", opts: "--cuando abierto|etiquetado|arreglado|cerrado|parado --hacer asignar|mover|etiquetar|archivar|avisar|encolar|vencer|soltar [--prioridad alta|normal|baja] [--etiqueta E] [--poner-etiqueta E] [--a QUIEN] [--tablero N] [--campo C] [--columna O] [--dias N]",
			n: 1, valores: []string{"cuando", "hacer", "etiqueta", "poner-etiqueta", "a", "tablero", "campo", "columna", "dias", "prioridad"}, hacer: (*peticion).reglaCrear,
			ayuda: "Crea una regla. Actúa con tus permisos y, si entras con un token, no más que ese token; si los pierdes se apaga y avisa.\nCon «abierto», «etiquetado» y «arreglado» se puede asignar, mover o etiquetar; con «cerrado», además archivar; con «parado», avisar o «soltar» (quitar a los agentes asignados, para que la cola lo reparta).\n--etiqueta es la de «etiquetado»; --poner-etiqueta, la de «etiquetar»; «archivar» pide --tablero y «mover», --tablero, --campo y --columna. Una regla no dispara otra.\nCon «etiquetado» se puede además «encolar» (cola de agentes, con --prioridad): la crea una persona, y solo entra lo que\netiquetó alguien que puede ordenar la cola.\nCon «abierto» y «etiquetado», «vencer» pone fecha límite a --dias días (el plazo de atención) a lo que no la tenga.\nPruébala antes con «regla probar». No se edita: se borra y se crea otra."},
		{ruta: "regla pausar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).reglaPausar, ayuda: "Pausa una regla."},
		{ruta: "regla encender", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).reglaEncender, ayuda: "Enciende una regla: queda a tu nombre y con el alcance con el que la enciendes."},
		{ruta: "regla borrar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).reglaBorrar, ayuda: "Borra una regla. Lo que hizo se queda en el registro."},
		{ruta: "regla registro", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).reglaRegistro,
			ayuda: "Qué regla hizo qué y en qué issue, de lo más nuevo a lo más viejo (90 días)."},
	}
}

var (
	reglaCuando = map[string]string{"abierto": "opened", "etiquetado": "labeled", "arreglado": "fixed", "cerrado": "closed", "parado": "stale"}
	reglaHacer  = map[string]string{"asignar": "assign", "mover": "move", "etiquetar": "label", "archivar": "archive", "avisar": "notify", "encolar": "queue", "vencer": "due", "soltar": "unassign"}
)

type reglaJSON struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Reason      string `json:"disabled_reason"`
	Owner       string `json:"owner"`
	URL         string `json:"url"` // solo al crearla
	ReasonText  string `json:"disabled_reason_text"`
	Waiting     string `json:"waiting_reason"`
	ThrottledAt string `json:"throttled_at"`
}

func (p *peticion) reglaLinea(r reglaJSON) {
	estado := "encendida"
	if !r.Enabled {
		estado = "pausada"
		if r.Reason != "" {
			estado = "apagada sola (" + linea(r.Reason) + ")"
		}
	}
	p.di("%s", partes(linea(r.Description), estado, "de "+linea(r.Owner), "id "+linea(r.ID)))
	if !r.Enabled && r.ReasonText != "" {
		p.di("  por qué: %s Arréglalo y usa «regla encender».", linea(r.ReasonText))
	}
	if r.Waiting != "" {
		p.di("  encendida pero sin actuar: %s", linea(r.Waiting))
	}
	if r.ThrottledAt != "" {
		p.di("  frenada por el tope el %s (30 acciones por hora y regla, 100 por proyecto): lo que falta espera", linea(r.ThrottledAt))
	}
}

func (p *peticion) reglasRuta() (string, error) {
	base, err := p.proyecto(0)
	return base + "/automations", err
}

func (p *peticion) reglaRuta() (string, error) {
	base, err := p.reglasRuta()
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	return base + "/" + id, err
}

func (p *peticion) reglas() error {
	ruta, err := p.reglasRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay reglas.", p.reglaLinea)
}

func (p *peticion) reglaCrear() error {
	ruta, err := p.reglasRuta()
	if err != nil {
		return err
	}
	cuerpo, err := p.reglaCuerpo()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(r reglaJSON) {
		p.reglaLinea(r)
		if r.URL != "" {
			p.di("%s", linea(r.URL))
		}
		p.paraDeshacer("regla borrar", p.args[0], r.ID)
	})
}

// reglaCuerpo es lo que dicen las opciones de una regla, para crearla o para probarla.
func (p *peticion) reglaCuerpo() (map[string]any, error) {
	cuando, hacer := reglaCuando[p.valores["cuando"]], reglaHacer[p.valores["hacer"]]
	if cuando == "" || hacer == "" {
		return nil, uso("Faltan --cuando (abierto, etiquetado, arreglado, cerrado o parado) y --hacer (asignar, mover, etiquetar, archivar, avisar, encolar, vencer o soltar).")
	}
	if _, ok := p.valores["tablero"]; !ok && (hacer == "move" || hacer == "archive") {
		return nil, uso("«" + p.valores["hacer"] + "» actúa en un tablero: di cuál con --tablero N (su número, «jh tableros <organización>»).")
	}
	cuerpo := map[string]any{"trigger": cuando, "action": hacer}
	for opcion, campo := range map[string]string{"etiqueta": "label", "poner-etiqueta": "add_label", "a": "assignee", "campo": "field", "columna": "option", "prioridad": "priority"} {
		if v := strings.TrimSpace(p.valores[opcion]); v != "" {
			cuerpo[campo] = v
		}
	}
	for opcion, campo := range map[string]string{"tablero": "board", "dias": "days"} {
		if v, ok := p.valores[opcion]; ok {
			n, err := numero(strings.TrimPrefix(v, "#"), "--"+opcion)
			if err != nil {
				return nil, err
			}
			cuerpo[campo] = n
		}
	}
	return cuerpo, nil
}

func (p *peticion) reglaPausar() error { return p.reglaPoner(false) }

func (p *peticion) reglaEncender() error { return p.reglaPoner(true) }

func (p *peticion) reglaPoner(on bool) error {
	ruta, err := p.reglaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, map[string]any{"enabled": on}, p.reglaLinea)
}

func (p *peticion) reglaBorrar() error {
	ruta, err := p.reglaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrada la regla.%s", p.siFueAgente()) })
}

func (p *peticion) reglaRegistro() error {
	ruta, err := p.reglasRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/runs", q, "Las reglas no han hecho nada.", func(x struct {
		Rule   string    `json:"rule_id"`
		Issue  int       `json:"issue"`
		Result string    `json:"result"`
		Code   string    `json:"code"`
		At     time.Time `json:"at"`
		Why    string    `json:"code_text"`
	}) {
		regla := "regla borrada"
		if x.Rule != "" {
			regla = "regla " + linea(x.Rule)
		}
		p.di("%s", partes(fecha(x.At), "#"+strconv.Itoa(x.Issue), enClaro(x.Result), linea(x.Code), linea(x.Why), regla))
	})
}
