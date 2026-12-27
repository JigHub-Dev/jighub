package terminal

// Los incidentes del verificador: listar, ver uno, tomarlo, escribir sus notas y mandarlo a la cola. Lo mismo que la web y que
// `incidents` y `update_incident` de /mcp (menos la cola, que es de personas y no está en /mcp); lo decide todo /api/v1.

import (
	"cmp"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/enclaro"
)

var (
	ordenIncidentes = orden{ruta: "incidentes", args: "<org/proyecto>", opts: "[--tronco T] " + optPagina, n: 1, valores: append([]string{"tronco"}, paginadas...), hacer: (*peticion).incidentes,
		ayuda: "Los incidentes del verificador, el abierto y los anteriores, con quién los tomó. Con --tronco v1, los de ese tronco de versión, que\nnumera los suyos."}
	ordenIncidenteVer = orden{ruta: "incidente ver", args: "<org/proyecto> <id>", opts: "[--tronco T] [--notas-pagina N]", n: 2, valores: []string{"tronco", "notas-pagina"}, hacer: (*peticion).incidenteVer,
		ayuda: "Un incidente: qué falló, sospechosos, reversión y, si eres miembro, sus notas. Con --tronco v1, uno de ese tronco de versión."}
	ordenIncidenteTomar = orden{ruta: "incidente tomar", args: "<org/proyecto> <id>", opts: "[--tronco T] [--agente A]", n: 2, valores: []string{"tronco", "agente"}, hacer: (*peticion).incidenteTomar,
		ayuda: "Te deja como dueño del incidente abierto. Repetirlo lo renueva; a quien lleva 45 minutos sin señales lo relevas. --agente es el\nnombre que usas en JIG_AGENT (sin él, se toma de la variable). Con --tronco v1, uno de ese tronco de versión. Pide permiso de entrar\ncambios."}
	ordenIncidenteSoltar = orden{ruta: "incidente soltar", args: "<org/proyecto> <id>", opts: "[--tronco T]", n: 2, valores: []string{"tronco"}, hacer: (*peticion).incidenteSoltar,
		ayuda: "Deja el incidente libre para otro: el tuyo o, una persona que gestione el proyecto, el de cualquiera. Antes, di en una nota lo que\nprobaste."}
	ordenIncidenteNota = orden{ruta: "incidente nota", args: "<org/proyecto> <id>", opts: "[--tronco T] " + optTexto, n: 2, valores: append([]string{"tronco"}, conTexto...), hacer: (*peticion).incidenteNota,
		ayuda: "Escribe una nota de postmortem. No se edita: una corrección va en otra nota. Con el incidente cerrado, la primera queda también en\nlas notas para agentes del proyecto. Pide permiso de entrar cambios."}
	ordenIncidenteBorrarNota = orden{ruta: "incidente borrar-nota", args: "<org/proyecto> <id> <nota>", opts: "[--tronco T]", n: 3, valores: []string{"tronco"}, hacer: (*peticion).incidenteBorrarNota,
		ayuda: "Borra una nota tuya de un incidente; el número de nota sale en «incidente ver». No tiene vuelta: lo hace la persona que la escribió,\nun agente corrige con otra nota. Con --tronco v1, la de un incidente de ese tronco de versión."}
	ordenIncidenteEncolar = orden{ruta: "incidente encolar", args: "<org/proyecto> <id>", opts: "[--tronco T]", n: 2, valores: []string{"tronco"}, hacer: (*peticion).incidenteEncolar,
		ayuda: "Manda el incidente abierto a la cola de agentes, con prioridad alta: se abre un issue que se cierra solo cuando vuelve el verde. Se\nmanda una vez. Lo hace una persona que pueda ordenar la cola: a un agente se le rechaza. Con --tronco v1, el de ese tronco de versión."}
	ordenIncidenteMetricas = orden{ruta: "incidente metricas", args: "<org/proyecto>", opts: "[--tronco T] [--dias N] [--por dia|semana|mes]", n: 1, valores: []string{"tronco", "dias", "por"}, hacer: (*peticion).incidenteMetricas,
		ayuda: "Cuántos incidentes hubo, el tiempo en rojo y lo que tardó en volver el verde, por periodo (90 días por semana, si no dices otra cosa)."}
	ordenIncidenteInforme = orden{ruta: "incidente informe", args: "<org/proyecto> <id>", opts: "[--tronco T]", n: 2, valores: []string{"tronco"}, sinJSON: true, hacer: (*peticion).incidenteInforme,
		ayuda: "El informe de un incidente en Markdown. Para guardarlo, manda la salida a un archivo."}
)

type incidenteJSON struct {
	ID            int64      `json:"id"`
	Open          bool       `json:"open"`
	Reason        string     `json:"reason"`
	OpenedAt      time.Time  `json:"opened_at"`
	ClosedAt      *time.Time `json:"closed_at"`
	ClosedByTx    uint64     `json:"closed_by_tx"`
	DismissedBy   string     `json:"dismissed_by"`
	DismissReason string     `json:"dismiss_reason"`
	LastGreen     uint64     `json:"last_green"`
	Suspects      []uint64   `json:"suspects"`
	Tests         []string   `json:"tests"`
	Agent         string     `json:"responsible_agent"`
	CulpritTx     uint64     `json:"culprit_tx"`
	CulpritMotive string     `json:"culprit_motive"`
	RevertTx      uint64     `json:"revert_tx"`
	Owner         *struct {
		Handle string `json:"handle"`
		Agent  string `json:"agent"`
		Stale  bool   `json:"stale"`
	} `json:"owner"`
	Issue int    `json:"issue"`
	Notes *int   `json:"notes"`
	URL   string `json:"url"`
	Trunk string `json:"trunk"`
}

// cabeceraIncidente es la línea de un incidente: lo que se ve en la lista.
func (p *peticion) cabeceraIncidente(i incidenteJSON) {
	estado, abierto := "cerrado", ""
	switch {
	case i.Open:
		estado = "ABIERTO"
	case i.DismissedBy != "":
		estado = "descartado"
	}
	if !i.OpenedAt.IsZero() {
		abierto = "abierto " + fecha(i.OpenedAt)
	}
	dueno := ""
	if i.Owner != nil {
		dueno = p.tr("lo tiene ") + arroba(i.Owner.Handle)
		if i.Owner.Agent != "" {
			dueno += " (" + linea(i.Owner.Agent) + ")"
		}
		if i.Owner.Stale {
			dueno += p.tr(", sin señales: se puede relevar")
		}
	} else if i.Open {
		dueno = p.tr("sin dueño")
	}
	tronco := ""
	if i.Trunk != "" {
		tronco = p.tr("del tronco ") + linea(i.Trunk)
	}
	notas := ""
	if i.Notes != nil && *i.Notes > 0 {
		notas = "notas: " + n10(uint64(*i.Notes))
	}
	tarea := ""
	if i.Issue != 0 {
		tarea = p.tr("en la cola como issue #") + n10(uint64(i.Issue))
	}
	p.di("%s", partes("#"+n10(uint64(i.ID)), estado, linea(enclaro.RazonDeIncidente(i.Reason)), abierto, tronco, dueno, tarea, notas))
}

func (p *peticion) incidentes() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	p.troncoLeido(q)
	return lista(p, base+"/incidents", q, "No hay incidentes.", p.cabeceraIncidente)
}

// incidentePedido es la ruta del incidente que nombran los dos argumentos.
func (p *peticion) incidentePedido() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.numeroArg(1)
	if err != nil {
		return "", err
	}
	return base + "/incidents/" + id, nil
}

func (p *peticion) incidenteVer() error {
	ruta, err := p.incidentePedido()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["notas-pagina"]; v != "" {
		if _, err := numero(v, "--notas-pagina"); err != nil {
			return err
		}
		q.Set("notes_page", v)
	}
	p.troncoLeido(q)
	return leer(p, ruta, q, func(x struct {
		incidenteJSON
		Summary     string `json:"summary"`
		Gone        bool   `json:"gone"`
		NotesHidden bool   `json:"notes_hidden"`
		NoteList    []struct {
			ID     int64     `json:"id"`
			Author string    `json:"author"`
			At     time.Time `json:"at"`
			Body   string    `json:"body"`
		} `json:"note_list"`
		NotePage  int `json:"notes_page"`
		NotePages int `json:"notes_pages"`
	}) {
		if x.Gone {
			p.di("#%s: jig ya no guarda este incidente; quedan sus notas.", n10(uint64(x.ID)))
		} else {
			p.cabeceraIncidente(x.incidenteJSON)
		}
		if x.ClosedAt != nil {
			p.di("Cerrado %s.", fecha(*x.ClosedAt))
		}
		if x.ClosedByTx != 0 {
			p.di("Lo cerró @%d.", x.ClosedByTx)
		}
		if x.DismissedBy != "" {
			p.di("Lo descartó %s: %s", arroba(x.DismissedBy), linea(x.DismissReason))
		}
		if x.LastGreen != 0 {
			p.di("Último verde: @%d", x.LastGreen)
		}
		if len(x.Suspects) > 0 {
			p.di("Sospechosos: %s", cambios10(x.Suspects))
		}
		if x.CulpritTx != 0 {
			p.di("Culpable: %s", partes("@"+n10(x.CulpritTx), arroba(x.Agent), linea(x.CulpritMotive)))
		}
		if x.RevertTx != 0 {
			p.di("Revertido con @%d.", x.RevertTx)
		}
		if len(x.Tests) > 0 {
			p.di("Fallan: %s", linea(strings.Join(x.Tests, ", ")))
		}
		p.cuerpo(x.Summary)
		if x.NotesHidden {
			p.di("Las notas son de los miembros del proyecto.")
		}
		for _, n := range x.NoteList {
			p.di("\nNota de %s, %s (nota %d):", arroba(n.Author), fecha(n.At), n.ID)
			p.cuerpo(n.Body)
		}
		if x.NotePage < x.NotePages {
			p.di("Hay más notas: --notas-pagina %d", x.NotePage+1)
		}
		if x.CulpritTx != 0 && x.Trunk == "" {
			p.di("«jh cambio donde %s @%s» dice en qué entornos y versiones está el culpable.", p.args[0], n10(x.CulpritTx))
		}
		if x.Open {
			p.di("No se cierra a mano desde aquí: se cierra solo cuando vuelve el verde.")
		}
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
	})
}

func (p *peticion) incidenteTomar() error {
	ruta, err := p.incidentePedido()
	if err != nil {
		return err
	}
	q := url.Values{}
	if a := cmp.Or(p.valores["agente"], p.e.Var(variableAgente)); a != "" {
		q.Set("agent", a)
	}
	p.troncoLeido(q)
	return hecho(p, http.MethodPost, ruta+"/claim", q, nil, func(x struct {
		ID    int64 `json:"id"`
		Owner struct {
			Handle string `json:"handle"`
		} `json:"owner"`
		RelievedFrom string `json:"relieved_from"`
	}) {
		p.di("El incidente #%s lo tiene %s.", n10(uint64(x.ID)), arroba(x.Owner.Handle))
		if x.RelievedFrom != "" {
			p.di("Relevas a %s, que llevaba un rato sin señales: lee sus notas antes de repetir lo que ya probó.", arroba(x.RelievedFrom))
		}
	})
}

func (p *peticion) incidenteSoltar() error {
	ruta, err := p.incidentePedido()
	if err != nil {
		return err
	}
	q := url.Values{}
	p.troncoLeido(q)
	return hecho(p, http.MethodDelete, ruta+"/claim", q, nil, func(struct{}) {
		p.di("Incidente #%s suelto: puede tomarlo otro.", linea(p.args[1]))
	})
}

func (p *peticion) incidenteNota() error {
	ruta, err := p.incidentePedido()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	q := url.Values{}
	if a := p.e.Var(variableAgente); a != "" {
		q.Set("agent", a)
	}
	p.troncoLeido(q)
	return hecho(p, http.MethodPost, ruta+"/notes", q, map[string]any{"body": texto}, func(x struct {
		InProjectNotes bool `json:"in_project_notes"`
	}) {
		p.di("Nota guardada. No se edita: una corrección va en otra nota.")
		if x.InProjectNotes {
			p.di("Como el incidente está cerrado, queda también en las notas para agentes del proyecto.")
		}
	})
}

func (p *peticion) incidenteBorrarNota() error {
	ruta, err := p.incidentePedido()
	if err != nil {
		return err
	}
	nota, err := p.numeroArg(2)
	if err != nil {
		return err
	}
	q := url.Values{}
	p.troncoLeido(q)
	return hecho(p, http.MethodDelete, ruta+"/notes/"+nota, q, nil, func(struct{}) {
		p.di("Nota %s del incidente #%s borrada.", nota, linea(p.args[1]))
	})
}

func (p *peticion) incidenteEncolar() error {
	ruta, err := p.incidentePedido()
	if err != nil {
		return err
	}
	q := url.Values{}
	p.troncoLeido(q)
	return hecho(p, http.MethodPost, ruta+"/queue", q, nil, func(x struct {
		Issue   int    `json:"issue"`
		Created bool   `json:"created"`
		URL     string `json:"url"`
	}) {
		if x.Created {
			p.di("En la cola como issue #%d, con prioridad alta. Se cierra solo cuando el tronco vuelva a verde.", x.Issue)
		} else {
			p.di("Ya se había mandado: es el issue #%d.", x.Issue)
		}
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
	})
}

type periodoIncidentes struct {
	From                time.Time `json:"from"`
	Opened              int       `json:"opened"`
	Recovered           int       `json:"recovered"`
	Dismissed           int       `json:"dismissed"`
	RedSeconds          int64     `json:"red_seconds"`
	MeanRecoverySeconds int64     `json:"mean_recovery_seconds"`
}

func (x periodoIncidentes) texto() string {
	tiempo := func(s int64) string { return (time.Duration(s) * time.Second).Round(time.Second).String() }
	media := ""
	if x.Recovered > 0 {
		media = "recuperación media " + tiempo(x.MeanRecoverySeconds)
	}
	descartados := ""
	if x.Dismissed > 0 {
		descartados = "descartados " + n10(uint64(x.Dismissed))
	}
	return partes("abiertos "+n10(uint64(x.Opened)), "recuperados "+n10(uint64(x.Recovered)), "en rojo "+tiempo(x.RedSeconds), media, descartados)
}

func (p *peticion) incidenteMetricas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["dias"]; v != "" {
		if _, err := numero(v, "--dias"); err != nil {
			return err
		}
		q.Set("days", v)
	}
	if v := p.valores["por"]; v != "" {
		by, ok := map[string]string{"dia": "day", "semana": "week", "mes": "month"}[v]
		if !ok {
			return uso("--por es dia, semana o mes")
		}
		q.Set("by", by)
	}
	p.troncoLeido(q)
	return leer(p, base+"/incidents/metrics", q, func(x struct {
		Enabled bool                `json:"enabled"`
		Days    int                 `json:"days"`
		Total   periodoIncidentes   `json:"total"`
		Periods []periodoIncidentes `json:"periods"`
		OpenNow int                 `json:"open_now"`
		Hidden  int                 `json:"hidden"`
	}) {
		if !x.Enabled {
			p.di("El verificador está apagado en este proyecto.")
			return
		}
		p.di("Últimos %d días: %s", x.Days, x.Total.texto())
		if x.OpenNow > 0 {
			p.di("Abiertos ahora: %d", x.OpenNow)
		}
		for _, one := range x.Periods {
			p.di("%s  %s", one.From.UTC().Format("2006-01-02"), one.texto())
		}
		if x.Hidden > 0 {
			p.di("jig ya no guarda %d incidentes antiguos: esos periodos pueden estar incompletos.", x.Hidden)
		}
	})
}

func (p *peticion) incidenteInforme() error {
	ruta, err := p.incidentePedido()
	if err != nil {
		return err
	}
	q := url.Values{}
	p.troncoLeido(q)
	datos, err := p.api(http.MethodGet, ruta+"/report", q, nil)
	if err != nil {
		return err
	}
	_, err = io.WriteString(p.out, limpiar(string(datos)))
	return err
}
