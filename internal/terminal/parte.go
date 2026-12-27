package terminal

// «jh enjambre parte»: qué hizo el enjambre mientras no mirabas, de todos tus proyectos o de uno, y «jh agente informe»: lo
// de un agente en un periodo (docs/diseno/PARTE-DEL-ENJAMBRE.md).

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

type cosaDelParte struct {
	Project string    `json:"project"`
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Label   string    `json:"label"`
	Agent   string    `json:"agent"`
	Title   string    `json:"title"`
	Since   time.Time `json:"since"`
	URL     string    `json:"url"`
}

type parteDeProyecto struct {
	Project string `json:"project"`
	Lands   int    `json:"lands"`
	Reverts int    `json:"reverts"`
	Landed  []struct {
		Change uint64 `json:"change"`
		Agent  string `json:"agent"`
		Motive string `json:"motive"`
	} `json:"landed"`
	Reverted []struct {
		Change         uint64   `json:"change"`
		RevertedChange uint64   `json:"reverted_change"`
		Agent          string   `json:"agent"`
		Why            string   `json:"why"`
		Tests          []string `json:"tests"`
	} `json:"reverted"`
	Red []struct {
		Incident int64     `json:"incident"`
		Owner    string    `json:"owner"`
		Note     string    `json:"note"`
		NoteBy   string    `json:"note_by"`
		Summary  string    `json:"summary"`
		OpenedAt time.Time `json:"opened_at"`
		ClosedAt time.Time `json:"closed_at"`
		Open     bool      `json:"open"`
	} `json:"red"`
	Clashes []struct {
		Agent   string `json:"agent"`
		Task    string `json:"task"`
		Outcome string `json:"outcome"`
	} `json:"clashes"`
	Expired []struct {
		Agent      string `json:"agent"`
		Question   string `json:"question"`
		IfNoAnswer string `json:"if_no_answer"`
	} `json:"expired_questions"`
	QueueDone []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Agent  string `json:"agent"`
	} `json:"queue_done"`
	QueueFailed []struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Agent   string `json:"agent"`
		Outcome string `json:"outcome"`
		Why     string `json:"why"`
	} `json:"queue_failed"`
	Spend []struct {
		Agent  string `json:"agent"`
		Tokens int64  `json:"tokens"`
	} `json:"spend"`
	Verification fraseDelParte   `json:"verification"`
	TasksRan     fraseDelParte   `json:"task_runs_finished"`
	Deployments  []fraseDelParte `json:"deployments"`
	Forecast     *previsionDicha `json:"forecast"`
	Incomplete   []string        `json:"incomplete"`
}

// fraseDelParte es la frase que la API ya trae armada.
type fraseDelParte struct {
	Summary string `json:"summary"`
}

// pintarCorridas escribe cuánto corrieron las pruebas y las tareas, y los despliegues.
func (p *peticion) pintarCorridas(r parteDeProyecto) {
	for _, x := range append([]fraseDelParte{r.Verification, r.TasksRan}, r.Deployments...) {
		if x.Summary != "" {
			p.di("  %s", linea(x.Summary))
		}
	}
}

type parteDelEnjambre struct {
	Since    time.Time         `json:"since"`
	Until    time.Time         `json:"until"`
	Needs    []cosaDelParte    `json:"needs_person"`
	Stuck    []cosaDelParte    `json:"stuck"`
	Projects []parteDeProyecto `json:"projects"`
	Quiet    []string          `json:"quiet"`
	Omitted  int               `json:"omitted"`
}

// rutaDelParte es la del parte de todos los proyectos o la del que se nombró.
func (p *peticion) rutaDelParte() (string, error) {
	if len(p.args) == 0 {
		return "/api/v1/user/swarm-report", nil
	}
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	return base + "/swarm/report", nil
}

// periodoDelParte son --desde y --horas como los pide la API.
func (p *peticion) periodoDelParte() url.Values {
	q := url.Values{}
	if v := p.valores["desde"]; v != "" {
		q.Set("since", v)
	}
	if v := p.valores["horas"]; v != "" {
		q.Set("hours", v)
	}
	return q
}

func (p *peticion) enjambreParte() error {
	ruta, err := p.rutaDelParte()
	if err != nil {
		return err
	}
	if p.marcas["md"] {
		datos, err := p.api(http.MethodGet, ruta+"/markdown", p.periodoDelParte(), nil)
		if err != nil {
			return err
		}
		_, err = io.WriteString(p.out, limpiar(string(datos)))
		return err
	}
	return leer(p, ruta, p.periodoDelParte(), p.pintarParte)
}

func (p *peticion) pintarParte(x parteDelEnjambre) {
	p.di("Del %s al %s", fecha(x.Since), fecha(x.Until))
	lista := func(titulo string, cosas []cosaDelParte) {
		if len(cosas) == 0 {
			return
		}
		p.di("\n%s (%d)", titulo, len(cosas))
		for _, c := range cosas {
			p.di("  %s", partes(linea(c.Label), linea(c.Project), linea(c.ID), arroba(c.Agent), desde(c.Since)))
			p.di("    %s", linea(c.Title))
			if c.URL != "" {
				p.di("    %s", linea(c.URL))
			}
			if s := siguientePaso(c.Kind, c.Project, c.ID, c.Agent); s != "" {
				p.di("    > %s", s)
			}
		}
	}
	lista(p.tr("Espera a una persona"), x.Needs)
	lista("Atascado ahora", x.Stuck)
	for _, r := range x.Projects {
		p.di("\n%s: entraron %d, reversiones %d", linea(r.Project), r.Lands, r.Reverts)
		if len(r.Incomplete) > 0 {
			p.di("  No se pudo leer %s: puede faltar algo.", linea(strings.Join(r.Incomplete, ", ")))
		}
		for _, q := range r.Expired {
			p.di("  Pregunta vencida sin respuesta: %s", partes(arroba(q.Agent), linea(q.Question)))
			if q.IfNoAnswer != "" {
				p.di("    Siguió con lo anunciado, sin aprobación: %s", linea(q.IfNoAnswer))
			}
		}
		for _, v := range r.Red {
			estado := p.tr("sigue en rojo")
			switch {
			case !v.Open && v.ClosedAt.IsZero():
				estado = "cerrado"
			case !v.Open:
				estado = "recuperado " + fecha(v.ClosedAt)
			}
			p.di("  Rojo %s: %s", desde(v.OpenedAt), partes(linea(v.Summary), estado, quienRojo(v.Owner, v.Open), notaRojo(v.Note, v.NoteBy)))
		}
		for _, v := range r.Reverted {
			p.di("  Revertido @%d con @%d: %s", v.RevertedChange, v.Change, partes(arroba(v.Agent), linea(v.Why), linea(strings.Join(v.Tests, ", "))))
		}
		for _, c := range r.Clashes {
			p.di("  No entró (%s): %s", p.enClaro(c.Outcome), partes(arroba(c.Agent), linea(c.Task)))
		}
		for _, t := range r.QueueFailed {
			p.di("  Tarea sin salir #%d (%s): %s", t.Number, p.enClaraF(t.Outcome), partes(arroba(t.Agent), linea(t.Title), linea(t.Why)))
		}
		for _, t := range r.QueueDone {
			p.di("  Tarea terminada #%d: %s", t.Number, partes(arroba(t.Agent), linea(t.Title)))
		}
		for _, c := range r.Landed {
			p.di("  @%d %s", c.Change, partes(arroba(c.Agent), p.motivoCorto(c.Motive)))
		}
		if mas := r.Lands - len(r.Landed); mas > 0 {
			p.di("  Y %d cambios más.", mas)
		}
		p.pintarCorridas(r)
		for _, g := range r.Spend {
			p.di("  Gasto de %s: %s tokens", linea(g.Agent), strconv.FormatInt(g.Tokens, 10))
		}
		p.pintarPrevision(r.Forecast, "  ")
	}
	if len(x.Needs)+len(x.Stuck)+len(x.Projects) == 0 {
		p.di("\nNada que contar.")
	}
	if len(x.Quiet) > 0 {
		p.di("\nSin novedades en %s.", linea(strings.Join(x.Quiet, ", ")))
	}
	if x.Omitted > 0 {
		p.di("Proyectos sin mirar: %d.", x.Omitted)
	}
	org := ""
	if len(p.args) > 0 {
		org = " " + linea(p.args[0])
	}
	p.di("\nPara que el próximo empiece aquí: «%s enjambre visto%s --hasta %s»", terminalid.Nombre, org, x.Until.UTC().Format(time.RFC3339))
}

func (p *peticion) enjambreVisto() error {
	ruta, err := p.rutaDelParte()
	if err != nil {
		return err
	}
	cuerpo := map[string]string{}
	if v := p.valores["hasta"]; v != "" {
		if _, err := time.Parse(time.RFC3339, v); err != nil {
			return uso("--hasta es una fecha RFC 3339: la del parte que leíste.")
		}
		cuerpo["until"] = v
	}
	return hecho(p, http.MethodPost, ruta+"/seen", nil, cuerpo, func(x struct {
		Until time.Time `json:"until"`
	}) {
		p.di("Visto hasta %s.", fecha(x.Until))
	})
}

type informeDeProyecto struct {
	parteDeProyecto
	Held []struct {
		Ref   string `json:"ref"`
		Title string `json:"title"`
		State string `json:"state"`
	} `json:"held"`
	Folders []struct {
		Folder string `json:"folder"`
		Task   string `json:"task"`
		Drafts int    `json:"drafts"`
	} `json:"folders"`
	Holding []struct {
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		ExpiresAt time.Time `json:"expires_at"`
	} `json:"holding"`
	Questions []struct {
		Question   string `json:"question"`
		Waiting    bool   `json:"waiting"`
		IfNoAnswer string `json:"if_no_answer"`
	} `json:"questions"`
	Proposals []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
	} `json:"proposals"`
	TaskRuns []struct {
		Task  string `json:"task"`
		State string `json:"state"`
	} `json:"task_runs"`
	Notes []struct {
		Path string `json:"path"`
		Text string `json:"text"`
	} `json:"notes"`
	Intents []struct {
		Path string `json:"path"`
	} `json:"path_intents"`
	Tokens int64 `json:"tokens"`
}

type informeDeAgente struct {
	QueueStops []struct {
		Text string `json:"text"`
	} `json:"queue_stops"`
	Agent    string              `json:"agent"`
	Since    time.Time           `json:"since"`
	Until    time.Time           `json:"until"`
	Brakes   []string            `json:"brakes"`
	Projects []informeDeProyecto `json:"projects"`
	Omitted  int                 `json:"omitted"`

	Timeline        []renglonDeLinea `json:"timeline"`
	TimelineNotes   []string         `json:"timeline_notes"`
	TimelineOmitted int              `json:"timeline_omitted"`

	Said        []dichoDeAgente `json:"said"`
	SaidOmitted bool            `json:"said_omitted"`
}

// dichoDeAgente es un issue, propuesta o discusión que abrió, o un comentario suyo.
type dichoDeAgente struct {
	Kind    string `json:"kind"`
	Project string `json:"project"`
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	State   string `json:"state"`
	URL     string `json:"url"`
}

type renglonDeLinea struct {
	At      time.Time `json:"at"`
	Project string    `json:"project"`
	Text    string    `json:"text"`
}

func (p *peticion) agenteInforme() error {
	nombre, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	ruta := "/api/v1/agents/" + nombre + "/report"
	if p.marcas["md"] {
		datos, err := p.api(http.MethodGet, ruta+"/markdown", p.periodoDelParte(), nil)
		if err != nil {
			return err
		}
		_, err = io.WriteString(p.out, limpiar(string(datos)))
		return err
	}
	return leer(p, ruta, p.periodoDelParte(), p.pintarInforme)
}

func (p *peticion) pintarInforme(x informeDeAgente) {
	p.di("%s", partes("@"+linea(x.Agent), fecha(x.Since)+" a "+fecha(x.Until)))
	for _, c := range x.QueueStops {
		p.di("Cortacircuitos: %s", linea(c.Text))
	}
	for _, f := range x.Brakes {
		p.di("Freno puesto: %s", linea(f))
	}
	for _, r := range x.Projects {
		p.di("\n%s: entraron %d, reversiones %d", linea(r.Project), r.Lands, len(r.Reverted))
		if len(r.Incomplete) > 0 {
			p.di("  No se pudo leer %s: puede faltar algo.", linea(strings.Join(r.Incomplete, ", ")))
		}
		for _, v := range r.Reverted {
			p.di("  Revertido @%d con @%d: %s", v.RevertedChange, v.Change, partes(linea(v.Why), linea(strings.Join(v.Tests, ", "))))
		}
		for _, v := range r.Red {
			estado := "recuperado"
			if v.Open {
				estado = p.tr("sigue en rojo")
			}
			p.di("  Rojo %s: %s", desde(v.OpenedAt), partes(linea(v.Summary), estado, quienRojo(v.Owner, v.Open), notaRojo(v.Note, v.NoteBy)))
		}
		for _, c := range r.Held {
			p.di("  A medias, %s: %s", p.enClaro(c.State), partes(linea(c.Ref), linea(c.Title)))
		}
		for _, c := range r.Folders {
			p.di("  A medias, carpeta %s: %d archivos sin entrar, %s", linea(c.Folder), c.Drafts, linea(c.Task))
		}
		for _, t := range r.Holding {
			p.di("  A medias, tarea #%d tomada hasta %s: %s", t.Number, fecha(t.ExpiresAt), linea(t.Title))
		}
		for _, q := range r.Questions {
			estado := "vencida"
			if q.Waiting {
				estado = "esperando"
			}
			p.di("  A medias, pregunta %s: %s", estado, linea(q.Question))
			if q.IfNoAnswer != "" && !q.Waiting {
				p.di("    Siguió con lo anunciado, sin aprobación: %s", linea(q.IfNoAnswer))
			}
		}
		for _, v := range r.Proposals {
			p.di("  A medias, propuesta #%d abierta: %s", v.Number, linea(v.Title))
		}
		for _, e := range r.TaskRuns {
			p.di("  A medias, ejecución %s: %s", p.enClaraF(e.State), linea(e.Task))
		}
		for _, n := range r.Notes {
			p.di("  Nota que se sigue entregando: %s", partes(linea(n.Path), linea(n.Text)))
		}
		for _, a := range r.Intents {
			p.di("  Aviso de intención vivo: %s", linea(a.Path))
		}
		for _, t := range r.QueueFailed {
			p.di("  Tarea sin salir #%d (%s): %s", t.Number, p.enClaraF(t.Outcome), partes(linea(t.Title), linea(t.Why)))
		}
		for _, c := range r.Clashes {
			p.di("  No entró (%s): %s", p.enClaro(c.Outcome), linea(c.Task))
		}
		for _, t := range r.QueueDone {
			p.di("  Tarea terminada #%d: %s", t.Number, linea(t.Title))
		}
		for _, c := range r.Landed {
			p.di("  @%d %s", c.Change, p.motivoCorto(c.Motive))
		}
		if mas := r.Lands - len(r.Landed); mas > 0 {
			p.di("  Y %d cambios más.", mas)
		}
		p.pintarCorridas(r.parteDeProyecto)
		if r.Tokens > 0 {
			p.di("  Gasto: %s tokens", strconv.FormatInt(r.Tokens, 10))
		}
	}
	if len(x.Said) > 0 {
		p.di("\nAbrió y comentó")
		for _, d := range x.Said {
			estado := ""
			if d.State != "" {
				estado = "(" + p.enClaro(d.State) + ")"
			}
			p.di("  %s", partes(linea(d.Kind), linea(d.Project), linea(d.Ref), linea(d.Title), estado, linea(d.URL)))
		}
		if x.SaidOmitted {
			p.di("  Hay más: agente actividad.")
		}
	}
	if len(x.Projects) == 0 && len(x.Said) == 0 {
		p.di("\nNada que contar.")
	}
	if x.Omitted > 0 {
		p.di("Proyectos sin mirar: %d.", x.Omitted)
	}
	if len(x.Timeline) > 0 {
		p.di("\nLínea de tiempo (UTC)")
		if x.TimelineOmitted > 0 {
			p.di("  (%d renglones más viejos no se listan)", x.TimelineOmitted)
		}
		for _, m := range x.Timeline {
			p.di("  %s", partes(m.At.UTC().Format("2006-01-02 15:04"), linea(m.Project), linea(m.Text)))
		}
	}
	for _, n := range x.TimelineNotes {
		p.di("Nota: %s", linea(n))
	}
}

// quienRojo y notaRojo dicen, de un rojo del parte, quién lo llevó y lo último que anotó.
func quienRojo(dueno string, abierto bool) string {
	switch {
	case dueno != "" && abierto:
		return "lo tiene " + arroba(dueno)
	case dueno != "":
		return "lo llevó " + arroba(dueno)
	case abierto:
		return "nadie lo ha tomado"
	}
	return ""
}

func notaRojo(nota, de string) string {
	if nota == "" {
		return ""
	}
	if de != "" {
		return "última nota, de " + arroba(de) + ": " + linea(nota)
	}
	return "última nota: " + linea(nota)
}

// «jh agente revertibles»: lo suyo que sigue en pie, con la orden de cada tanda. No escribe: revertir es «jh revertir».
func (p *peticion) agenteRevertibles() error {
	nombre, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	return leer(p, "/api/v1/agents/"+nombre+"/revertible", p.periodoDelParte(), p.pintarRevertibles)
}

type revertiblesDeAgente struct {
	Agent    string    `json:"agent"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`
	Projects []struct {
		Project string `json:"project"`
		Changes []struct {
			Change uint64 `json:"change"`
			Motive string `json:"motive"`
		} `json:"changes"`
		Batches   []string `json:"batches"`
		Older     int      `json:"older"`
		Unscanned bool     `json:"unscanned"`
	} `json:"projects"`
	Closed  int `json:"closed"`
	Omitted int `json:"omitted"`
}

func (p *peticion) pintarRevertibles(x revertiblesDeAgente) {
	p.di("%s", partes("@"+linea(x.Agent), fecha(x.Since)+" a "+fecha(x.Until)))
	for _, r := range x.Projects {
		p.di("\n%s: %d en pie", linea(r.Project), len(r.Changes)+r.Older)
		for _, c := range r.Changes {
			p.di("  @%d %s", c.Change, p.motivoCorto(c.Motive))
		}
		if r.Older > 0 {
			p.di("  Hay %d más viejos sin listar: revierte estas tandas y vuelve a pedir la lista.", r.Older)
		}
		if r.Unscanned {
			p.di("  Entró más de lo que se mira de una vez: puede quedar más en pie.")
		}
		for i, b := range r.Batches {
			p.di("  Tanda %d: jh revertir %s \"%s\"", i+1, linea(r.Project), linea(b))
		}
	}
	switch {
	case len(x.Projects) == 0:
		p.di("No queda en pie nada suyo de este periodo que puedas revertir.")
	default:
		p.di("\nEmpieza por la tanda 1. Cada orden solo enseña qué pasaría y cómo confirmarlo.")
	}
	if x.Closed > 0 {
		p.di("Proyectos con algo suyo en pie que no puedes revertir: %d.", x.Closed)
	}
	if x.Omitted > 0 {
		p.di("Proyectos sin mirar: %d.", x.Omitted)
	}
}
