package terminal

// El resumen del día de la persona y las preguntas de los agentes de un proyecto. Solo lectura: a una pregunta se responde en
// la web, a propósito, para que ningún token conteste a su propio agente (docs/diseno/PREGUNTAS-DE-AGENTES.md).

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

type resumenHoy struct {
	Changes int `json:"changes"`
	Agents  []struct {
		Agent    string   `json:"agent"`
		Changes  int      `json:"changes"`
		Reverted int      `json:"reverted"`
		Projects []string `json:"projects"`
	} `json:"agents"`
	Reverts []struct {
		Project    string `json:"project"`
		Tx         int64  `json:"tx"`
		RevertedTx int64  `json:"reverted_tx"`
		Agent      string `json:"agent"`
		URL        string `json:"url"`
	} `json:"reverts"`
	Taken []struct {
		Agent   string `json:"agent"`
		Project string `json:"project"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
		URL     string `json:"url"`
	} `json:"taken"`
	Questions []preguntaDeAgente `json:"questions"`
	// Proceeded son las que siguieron sin respuesta, con lo que anunciaron.
	Proceeded     []preguntaDeAgente `json:"proceeded_questions"`
	MoreProceeded bool               `json:"more_proceeded"`
	Proposals     []struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Author  string `json:"author"`
		URL     string `json:"url"`
	} `json:"proposals"`
	Pending []struct {
		Count int `json:"count"`
	} `json:"pending"`
	ToReview []struct {
		Project  string `json:"project"`
		Kind     string `json:"kind"`
		Number   int    `json:"number"`
		Change   uint64 `json:"change"`
		Approval string `json:"approval"`
		Title    string `json:"title"`
	} `json:"to_review"`
	Announcements []struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
	} `json:"announcements"`
	MoreAnnouncements bool   `json:"more_announcements"`
	ToReviewTotal     int    `json:"to_review_total"`
	EmailFrequency    string `json:"email_frequency"`
	Truncated         bool   `json:"truncated"`
	MoreQuestions     bool   `json:"more_questions"`
	MoreProposals     bool   `json:"more_proposals"`
}

type preguntaDeAgente struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	Agent     string    `json:"agent"`
	Question  string    `json:"question"`
	Options   []string  `json:"options"`
	Blocked   bool      `json:"blocked"`
	State     string    `json:"state"`
	Answer    string    `json:"answer"`
	CreatedAt time.Time `json:"created_at"`
	AskedAt   time.Time `json:"asked_at"` // así la llama el resumen del día
	URL       string    `json:"url"`
	// IfNoAnswer es lo que anunció que haría si nadie contestaba; no es una respuesta.
	IfNoAnswer string `json:"if_no_answer"`
}

// buscarPreguntas es «buscar-preguntas»: lo preguntado y contestado en todos los proyectos de los que eres miembro.
func (p *peticion) buscarPreguntas() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if len(p.args) > 0 {
		q.Set("q", p.args[0])
	}
	for opcion, campo := range map[string]string{"estado": "state", "agente": "agent", "organizacion": "org", "proyecto": "project"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	type hallada struct {
		preguntaDeAgente
		Org string `json:"org"`
	}
	return lista(p, "/api/v1/search/questions", q, "Ninguna pregunta coincide en los proyectos de los que eres miembro.", func(x hallada) {
		pregunta := x.preguntaDeAgente
		pregunta.Project = x.Org + "/" + x.Project
		p.preguntaLinea(pregunta)
		if x.Answer != "" {
			p.di("  Respuesta:")
			p.cuerpo(x.Answer)
		}
	})
}

func (p *peticion) preguntaLinea(x preguntaDeAgente) {
	parada := ""
	if x.Blocked {
		parada = "(el agente está parado)"
	}
	cuando := x.CreatedAt
	if cuando.IsZero() {
		cuando = x.AskedAt
	}
	p.di("%s", partes(linea(x.Project), arroba(x.Agent), fecha(cuando), enClaro(x.State), parada, linea(x.ID)))
	p.cuerpo(x.Question)
}

func (p *peticion) hoy() error {
	q, horas, quien := url.Values{}, "24", "tus agentes"
	if v := strings.TrimSpace(p.valores["horas"]); v != "" {
		q.Set("hours", v)
		horas = linea(v)
	}
	if v := strings.TrimPrefix(strings.TrimSpace(p.valores["agente"]), "@"); v != "" {
		q.Set("agent", v)
		quien = linea(v)
	}
	return leer(p, "/api/v1/user/today", q, func(x resumenHoy) {
		p.di("Cambios de %s en %s horas: %d", quien, horas, x.Changes)
		for _, a := range x.Agents {
			revertidos := ""
			if a.Reverted > 0 {
				revertidos = strconv.Itoa(a.Reverted) + " revertidos"
			}
			p.di("  %s", partes(arroba(a.Agent), strconv.Itoa(a.Changes)+" cambios", revertidos, linea(strings.Join(a.Projects, ", "))))
		}
		if len(x.Reverts) > 0 {
			p.di("\nRevertido:")
			for _, r := range x.Reverts {
				p.di("  %s @%d deshizo @%d (%s) %s", linea(r.Project), r.Tx, r.RevertedTx, arroba(r.Agent), linea(r.URL))
			}
		}
		if len(x.ToReview) > 0 {
			p.di("\nTe toca revisar (%d; la cola entera: «%s por-revisar»):", x.ToReviewTotal, terminalid.Nombre)
			for _, r := range x.ToReview {
				que := "#" + strconv.Itoa(r.Number)
				switch {
				case r.Approval != "":
					que = linea(r.Approval)
				case r.Change != 0:
					que = "@" + strconv.FormatUint(r.Change, 10)
				}
				p.di("  %s", partes(linea(r.Project)+" "+que, motivoPorRevisar[r.Kind], linea(r.Title)))
			}
		}
		if len(x.Questions) > 0 {
			p.di("\nTe preguntan (se responde en la web):")
			for _, q := range x.Questions {
				p.preguntaLinea(q)
				if q.URL != "" {
					p.di("    la contestas en %s", linea(q.URL))
				}
			}
			if x.MoreQuestions {
				p.di("  Hay más.")
			}
		}
		if len(x.Proceeded) > 0 {
			p.di("\nSiguieron sin respuesta (no es una aprobación: míralo o corrígelo):")
			for _, q := range x.Proceeded {
				p.preguntaLinea(q)
				p.di("    siguió con: %s", linea(q.IfNoAnswer))
				if q.URL != "" {
					p.di("    la ves en %s", linea(q.URL))
				}
			}
			if x.MoreProceeded {
				p.di("  Hay más.")
			}
		}
		if len(x.Proposals) > 0 {
			p.di("\nPropuestas que te esperan:")
			for _, pr := range x.Proposals {
				p.di("  %s", partes(linea(pr.Project)+" #"+strconv.Itoa(pr.Number), linea(pr.Title), "de "+linea(pr.Author), linea(pr.URL)))
			}
			if x.MoreProposals {
				p.di("  Hay más.")
			}
		}
		if len(x.Taken) > 0 {
			p.di("\nTienen tomado ahora:")
			for _, t := range x.Taken {
				p.di("  %s", partes(arroba(t.Agent), linea(t.Project)+" #"+strconv.Itoa(t.Number), linea(t.Title), linea(t.URL)))
			}
		}
		if len(x.Announcements) > 0 {
			p.di("\nAnuncios de organizaciones que sigues:")
			for _, a := range x.Announcements {
				p.di("  %s", partes(linea(a.Project)+" #"+strconv.Itoa(a.Number), linea(a.Title)))
			}
			if x.MoreAnnouncements {
				p.di("  Hay más.")
			}
		}
		total := 0
		for _, a := range x.Pending {
			total += a.Count
		}
		if total > 0 {
			p.di("\nAvisos sin ver: %d (míralos con «%s avisos»).", total, terminalid.Nombre)
		}
		p.lineaCorreoHoy(x.EmailFrequency)
		if x.Truncated {
			p.di("\nHubo demasiado para contarlo todo: las cifras son de una parte.")
		}
	})
}

func (p *peticion) preguntas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["agente"]; v != "" {
		q.Set("agent", v)
	}
	return lista(p, base+"/questions", q, "Ningún agente ha preguntado nada.", func(x preguntaDeAgente) {
		p.preguntaLinea(x)
		if len(x.Options) > 0 {
			p.di("  Opciones: %s", linea(strings.Join(x.Options, " | ")))
		}
		switch {
		case x.Answer != "":
			p.di("  Respuesta:")
			p.cuerpo(x.Answer)
		case x.State == "waiting":
			p.di("  Responde en %s", linea(x.URL))
		}
	})
}
