package terminal

// Recados (docs/diseno/RECADOS.md): una persona le cambia el rumbo a un agente que está trabajando. El agente no pregunta por
// ellos: el servidor dice en una cabecera de cualquier respuesta que hay alguno (vence.go), y la orden los trae y los enseña
// por la salida de errores; «esperar» deja de esperar. Mandarlos es de una persona.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

const (
	rutaMisRecados = "/api/v1/user/errands"
	// variableAgente es el nombre con que trabaja un agente: va en cada petición (Jighub-Agent) para saber qué es suyo.
	variableAgente = "JIG_AGENT"
)

func ordenesRecados() []orden {
	return []orden{
		{ruta: "recado leer", opts: "[--agente A]", valores: []string{"agente"}, hacer: (*peticion).recadoLeer,
			ayuda: "Los recados de una persona que aún no has acusado. No hace falta pedirlos: cualquier orden los enseña al llegar y «esperar»\nse corta. --agente es el nombre que usas en JIG_AGENT (con un token de agente sobra)."},
		{ruta: "recado mandar", args: "<org/proyecto>", opts: "(" + optTexto + ") (--agente A | --issue N) [--horas N]", n: 1,
			valores: append([]string{"agente", "issue", "horas"}, conTexto...), hacer: (*peticion).recadoMandar,
			ayuda: "Le dice algo a un agente que está trabajando, sin pararlo: al de ese nombre o a quien tenga tomado el issue. Vale 24 horas\n(--horas, de 1 a 168). Solo una persona: quien responde por él o quien gestiona el proyecto. Con token, pide account.sessions.\nNo le da permisos ni aprueba nada."},
		{ruta: "recado retirar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).recadoRetirar,
			ayuda: "Retira un recado: si aún no le había llegado, ya no le llega."},
		{ruta: "recado visto", args: "<id>", opts: "[--agente A]", n: 1, valores: []string{"agente"}, hacer: (*peticion).recadoVisto,
			ayuda: "Acusa recibo de un recado: quien lo mandó ve cuándo lo leíste."},
		{ruta: "recados", args: "<org/proyecto>", opts: "[--agente A] " + optPagina, n: 1, valores: append([]string{"agente"}, paginadas...), hacer: (*peticion).recados,
			ayuda: "Los que mandaste, los de tus agentes y, si gestionas el proyecto, todos, con si le llegaron y si acusó."},
	}
}

type recado struct {
	ID          string     `json:"id"`
	Project     string     `json:"project"`
	Agent       string     `json:"agent"`
	Account     string     `json:"account"`
	Issue       int        `json:"issue"`
	Text        string     `json:"text"`
	By          string     `json:"by"`
	State       string     `json:"state"`
	ExpiresAt   time.Time  `json:"expires_at"`
	DeliveredAt *time.Time `json:"delivered_at"`
	ReadAt      *time.Time `json:"read_at"`
	Notice      string     `json:"notice"`
}

type recadosResp struct {
	Data []recado `json:"data"`
}

func estadoDeRecado(x recado) string {
	switch {
	case x.State == "leido" && x.ReadAt != nil:
		return "leído " + fecha(*x.ReadAt)
	case x.State == "entregado" && x.DeliveredAt != nil:
		return "entregado " + fecha(*x.DeliveredAt) + ", sin acuse"
	case x.State == "caducado":
		return "caducó sin acuse"
	}
	return "aún no le llegó"
}

func (p *peticion) recadoMandar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"text": strings.TrimSpace(texto)}
	agente, issue := strings.TrimPrefix(p.valores["agente"], "@"), strings.TrimPrefix(p.valores["issue"], "#")
	if (agente == "") == (issue == "") {
		return uso("Di a quién: --agente A o --issue N (uno de los dos).")
	}
	if agente != "" {
		cuerpo["agent"] = agente
	} else {
		n, err := numero(issue, "--issue")
		if err != nil {
			return err
		}
		cuerpo["issue"] = n
	}
	if v, hay := p.valores["horas"]; hay {
		n, err := numero(v, "--horas")
		if err != nil {
			return err
		}
		cuerpo["hours"] = n
	}
	return hecho(p, http.MethodPost, base+"/errands", nil, cuerpo, func(x recado) {
		p.di("Recado para %s (cuenta %s), id %s. Vale hasta %s. Si le llegó y lo leyó: %s recados %s", linea(x.Agent), linea(x.Account),
			linea(x.ID), fecha(x.ExpiresAt), terminalid.Nombre, p.args[0])
	})
}

func (p *peticion) recados() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["agente"]; v != "" {
		q.Set("agent", strings.TrimPrefix(v, "@"))
	}
	return lista(p, base+"/errands", q, "No hay recados.", func(x recado) {
		para := linea(x.Agent)
		if x.Issue > 0 {
			para += p.tr(" (por el issue #") + strconv.Itoa(x.Issue) + ")"
		}
		p.di("%s", partes(linea(x.ID), p.tr("para ")+para, "de "+arroba(x.By), estadoDeRecado(x)))
		p.cuerpo(linea(x.Text))
	})
}

func (p *peticion) recadoRetirar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, base+"/errands/"+id, nil, nil, func(struct{}) { p.di("Retirado.") })
}

func (p *peticion) recadoLeer() error {
	q := url.Values{}
	if v := p.valores["agente"]; v != "" {
		q.Set("agent", strings.TrimPrefix(v, "@"))
	}
	return leer(p, rutaMisRecados, q, func(x recadosResp) {
		if len(x.Data) == 0 {
			p.di("No tienes recados sin acusar.")
		}
		for _, r := range x.Data {
			p.cuerpo(r.Notice)
		}
	})
}

func (p *peticion) recadoVisto() error {
	id, err := p.idArg(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v := p.valores["agente"]; v != "" {
		cuerpo["agent"] = strings.TrimPrefix(v, "@")
	}
	return hecho(p, http.MethodPost, rutaMisRecados+"/"+id+"/ack", nil, cuerpo, func(struct{}) {
		p.di("Acusado: quien lo mandó ya ve que lo leíste.")
	})
}

// recadosNuevos trae y enseña, por la salida de errores, los recados que el servidor avisó que esperan. Dice cuántos enseñó; -1
// si avisó y no se pudieron traer (ya se dijo cómo verlos).
func (p *peticion) recadosNuevos() int {
	if p.porVencer.tomarRecados() == 0 {
		return 0
	}
	var x recadosResp
	datos, err := p.api(http.MethodGet, rutaMisRecados, url.Values{"due": {"true"}}, nil)
	if err == nil {
		err = json.Unmarshal(datos, &x)
	}
	if err != nil {
		p.avisa(terminalid.Nombre + p.tr(": tienes recados de una persona sin leer: «") + terminalid.Nombre + " recado leer».")
		return -1
	}
	for _, r := range x.Data {
		_, _ = io.WriteString(p.err, bloque(r.Notice))
	}
	return len(x.Data)
}
