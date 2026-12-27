package terminal

// El pedido: lo que entró desde una misma conversación o, si alguien lo usa así, un issue con sus sub-issues.

import (
	"net/http"
	"strconv"
	"strings"
)

func ordenesPedido() []orden {
	return []orden{
		{ruta: "pedido lista", args: "<org/proyecto>", n: 1, hacer: (*peticion).pedidoLista,
			ayuda: "Lo que entró desde cada conversación, sin que nadie cree nada: título, cuántos cambios, cuántos deshechos y cuántos por ver."},
		{ruta: "pedido ver", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).pedidoVer,
			ayuda: "Un issue y sus sub-issues de una vez: en qué va cada tarea, los cambios con su verificación y los deshechos, quién trabaja, preguntas\nsin contestar, gasto declarado y desde cuándo no se mueve. Solo cuenta lo que puedes ver."},
		{ruta: "pedido visto", args: "<org/proyecto> <número|@N>", opts: "[--cambios 12,13]", n: 2, valores: []string{"cambios"}, hacer: (*peticion).pedidoVisto,
			ayuda: "Da por vistos los cambios del pedido (con --cambios, solo esos @N) y deja tu visto bueno donde las reglas lo admiten. Lo que entre\ndespués queda por ver. Con «@N» en vez del número, el pedido\nautomático que tiene ese cambio. Es de una persona."},
	}
}

func (p *peticion) pedidoRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.numeroArg(1)
	return base + "/requests/" + n, err
}

func (p *peticion) pedidoLista() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/auto-requests", nil, func(x struct {
		Requests []struct {
			Change  uint64 `json:"change"`
			Title   string `json:"title"`
			Total   int    `json:"changes_total"`
			Unseen  int    `json:"changes_unseen"`
			Changes []struct {
				RevertedBy uint64 `json:"reverted_by"`
			} `json:"changes"`
		} `json:"requests"`
		More      bool `json:"more"`
		Truncated bool `json:"truncated"`
	}) {
		for _, r := range x.Requests {
			reverted := 0
			for _, c := range r.Changes {
				if c.RevertedBy != 0 {
					reverted++
				}
			}
			p.di("@%d %s · cambios %d, deshechos %d, por ver %d", r.Change, linea(r.Title), r.Total, reverted, r.Unseen)
		}
		switch {
		case len(x.Requests) == 0:
			p.di("No ha entrado nada todavía.")
		case x.More || x.Truncated:
			p.di("Hay más antiguos que no salen aquí.")
		}
	})
}

type pedidoRef struct {
	Project string `json:"project"`
	Number  int    `json:"number"`
}

func (r pedidoRef) String() string { return r.Project + "#" + strconv.Itoa(r.Number) }

var pedidoEstados = map[string]string{
	"pending": "sin empezar", "in_progress": "en marcha", "stuck": "atascada", "waiting_person": "espera a una persona", "done": "hecha", "discarded": "descartada",
}

var pedidoPorques = map[string]string{
	"question": "hay una pregunta sin contestar", "exhausted": "agotó sus intentos", "changed": "su texto cambió", "not_closed": "un cambio no pudo cerrarla",
	"says_stuck": "quien la tiene dice que está atascado", "blocked_outside": "la bloquea algo de fuera del pedido", "paused": "el reparto está en pausa",
	"no_agent": "ningún agente puede tomarla", "awaiting_tests": "esperando las pruebas", "blocked": "espera a otra tarea",
}

var pedidoPruebas = map[string]string{
	"green": "probado en verde", "pending": "sin probar aún", "suspect": "sospechoso de un rojo", "reverted": "deshecho", "off": "el proyecto no prueba",
	"declared": "subido desde otro jig, sin probar aquí", "unknown": "no se pudo saber",
}

func (p *peticion) pedidoVer() error {
	ruta, err := p.pedidoRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Asked  string `json:"asked"`
		Status string `json:"status"`
		Last   string `json:"last_moved_at"`
		Counts struct {
			Total      int `json:"total"`
			Done       int `json:"done"`
			InProgress int `json:"in_progress"`
			Stuck      int `json:"stuck"`
			Waiting    int `json:"waiting_person"`
		} `json:"counts"`
		Tasks []struct {
			pedidoRef
			Title string `json:"title"`
			State string `json:"state"`
			Why   string `json:"why"`
			Agent string `json:"agent"`
			Line  string `json:"line"`
		} `json:"tasks"`
		Changes []struct {
			Project      string `json:"project"`
			Tx           uint64 `json:"tx"`
			Agent        string `json:"agent"`
			Motive       string `json:"motive"`
			Verification string `json:"verification"`
			RevertedBy   uint64 `json:"reverted_by"`
			Shared       bool   `json:"also_outside_request"`
			Seen         bool   `json:"seen"`
		} `json:"changes"`
		Unseen  int  `json:"changes_unseen"`
		Member  bool `json:"member"`
		Working []struct {
			pedidoRef
			Agent string `json:"agent"`
			Line  string `json:"line"`
			Stuck bool   `json:"stuck"`
		} `json:"working"`
		Questions []struct {
			pedidoRef
			ID    string `json:"id"`
			Agent string `json:"agent"`
			Text  string `json:"text"`
		} `json:"questions"`
		Spend *struct {
			Tokens  int64 `json:"tokens"`
			Without int   `json:"changes_without_tokens"`
		} `json:"spend"`
		Truncated  bool            `json:"truncated"`
		Incomplete []string        `json:"incomplete"`
		Left       []archivoDejado `json:"left"`
	}) {
		p.di("#%d %s", x.Number, linea(x.Title))
		p.di("%s · tareas hechas %d de %d, en marcha %d, atascadas %d, esperan a una persona %d", pedidoEstados[x.Status], x.Counts.Done, x.Counts.Total,
			x.Counts.InProgress, x.Counts.Stuck, x.Counts.Waiting)
		if x.Last != "" {
			p.di("Último movimiento: %s", linea(x.Last))
		}
		if x.Asked != x.Title {
			p.cuerpo(x.Asked)
		}
		for _, t := range x.Tasks {
			l := t.String() + " " + linea(t.Title) + " · " + pedidoEstados[t.State]
			if why := pedidoPorques[t.Why]; why != "" {
				l += " (" + why + ")"
			}
			if t.Agent != "" {
				l += " · " + linea(t.Agent)
			}
			if t.Line != "" {
				l += ": " + linea(t.Line)
			}
			p.di("%s", l)
		}
		if len(x.Changes) > 0 {
			p.di("Cambios: %d, %d por ver.", len(x.Changes), x.Unseen)
		}
		for _, c := range x.Changes {
			l := strings.TrimSpace(c.Project+" @"+strconv.FormatUint(c.Tx, 10)) + " " + linea(c.Motive) + " · " + linea(c.Agent) + " · " + pedidoPruebas[c.Verification]
			if c.RevertedBy != 0 {
				l += " por @" + strconv.FormatUint(c.RevertedBy, 10)
			}
			if c.Shared {
				l += " · también de algo fuera del pedido"
			}
			if !c.Seen {
				l += " · por ver"
			}
			p.di("%s", l)
		}
		for _, w := range x.Working {
			l := "Trabaja en " + w.String() + ": " + linea(w.Agent)
			if w.Stuck {
				l += " (atascado)"
			}
			if w.Line != "" {
				l += ": " + linea(w.Line)
			}
			p.di("%s", l)
		}
		for _, q := range x.Questions {
			p.di("Pregunta %s en %s de %s: %s", linea(q.ID), q.String(), linea(q.Agent), linea(q.Text))
		}
		if len(x.Left) > 0 {
			p.di("Lo que te dejaron (pedido leer):")
		}
		for _, f := range x.Left {
			p.diDejado(f)
		}
		switch {
		case !x.Member:
			p.di("Quién trabaja, las preguntas y el gasto solo los ven los miembros.")
		case x.Spend != nil:
			p.di("Gasto declarado: %d tokens; cambios sin declararlo: %d.", x.Spend.Tokens, x.Spend.Without)
		}
		if x.Truncated {
			p.di("Hay más de lo que se lee de una vez: la lista se queda corta.")
		}
		if len(x.Incomplete) > 0 {
			p.di("No se pudo leer de jig: %s.", linea(strings.Join(x.Incomplete, ", ")))
		}
	})
}

var pedidoSinVistoBueno = map[string]string{
	"own": "es en parte tuyo: el visto bueno lo da otra persona", "concern": "tiene un reparo abierto", "reverted": "está deshecho",
	"no_permission": "sin permiso para aprobar ahí", "limit": "tope de revisiones, repite más tarde", "error": "no se pudo",
}

// listaDeCambios lee --cambios: «12,@13».
func listaDeCambios(v string) ([]uint64, error) {
	var out []uint64
	for _, s := range strings.Split(v, ",") {
		n, err := numero(strings.TrimPrefix(strings.TrimSpace(s), "@"), "--cambios")
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func (p *peticion) pedidoVisto() error {
	ruta, err := p.pedidoRuta()
	if strings.HasPrefix(p.args[1], "@") {
		var base string
		var n uint64
		if base, err = p.proyecto(0); err == nil {
			n, err = numero(strings.TrimPrefix(p.args[1], "@"), "@N")
		}
		ruta = base + "/auto-requests/" + strconv.FormatUint(n, 10)
	}
	if err != nil {
		return err
	}
	type cambio struct {
		Tx uint64 `json:"tx"`
	}
	in := map[string][]cambio{}
	if v, ok := p.valores["cambios"]; ok {
		nums, err := listaDeCambios(v)
		if err != nil {
			return err
		}
		var list []cambio
		for _, n := range nums {
			list = append(list, cambio{n})
		}
		in["changes"] = list
	}
	return hecho(p, http.MethodPost, ruta+"/seen", nil, in, func(x struct {
		Seen        int `json:"seen"`
		Approved    int `json:"approved"`
		NotApproved []struct {
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			Reason  string `json:"reason"`
		} `json:"not_approved"`
		Unseen int `json:"changes_unseen"`
	}) {
		p.di("Vistos %d cambios; con tu visto bueno %d; quedan por ver %d.", x.Seen, x.Approved, x.Unseen)
		for _, c := range x.NotApproved {
			p.di("Sin visto bueno %s: %s", strings.TrimSpace(c.Project+" @"+strconv.FormatUint(c.Tx, 10)), pedidoSinVistoBueno[c.Reason])
		}
	})
}
