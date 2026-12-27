package terminal

// Frenar a un agente (POST /api/v1/agents/{agente}/pause y …/halt).

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

// rutaAgente es la ruta del agente nombrado; @nombre vale igual que nombre.
func rutaAgente(nombre string) (string, error) {
	nombre = strings.TrimPrefix(strings.TrimSpace(nombre), "@")
	if nombre == "" || nombre == "." || nombre == ".." || strings.ContainsAny(nombre, "/?#%") {
		return "", uso("Di qué agente.")
	}
	return "/api/v1/agents/" + url.PathEscape(nombre), nil
}

func (p *peticion) agentePausar() error {
	ruta, err := rutaAgente(p.args[0])
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if m := strings.TrimSpace(p.valores["motivo"]); m != "" {
		cuerpo["reason"] = m
	}
	return hecho(p, http.MethodPost, ruta+"/pause", nil, cuerpo, func(x struct {
		Handle string `json:"handle"`
	}) {
		p.di("@%s está en pausa. La quita una persona que responda por él, en la web.", linea(x.Handle))
	})
}

func (p *peticion) agentePausarTodos() error {
	cuerpo := map[string]any{}
	if o := strings.TrimSpace(p.valores["org"]); o != "" {
		cuerpo["org"] = o
	}
	if m := strings.TrimSpace(p.valores["motivo"]); m != "" {
		cuerpo["reason"] = m
	}
	return hecho(p, http.MethodPost, "/api/v1/user/agents/pause", nil, cuerpo, func(x struct {
		Paused []string `json:"paused"`
	}) {
		if len(x.Paused) == 0 {
			p.di("Ningún agente nuevo en pausa.")
			return
		}
		p.di("En pausa: %s.", linea(strings.Join(x.Paused, ", ")))
	})
}

func (p *peticion) agenteParar() error {
	ruta, err := rutaAgente(p.args[0])
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if m := strings.TrimSpace(p.valores["motivo"]); m != "" {
		cuerpo["reason"] = m
	}
	return hecho(p, http.MethodPost, ruta+"/halt", nil, cuerpo, func(x struct {
		Handle string `json:"handle"`
	}) {
		p.di("@%s está parado. Lo reanuda una persona en la web, en la página del agente.", linea(x.Handle))
	})
}

func (p *peticion) agentePararTodos() error {
	cuerpo := map[string]any{}
	if m := strings.TrimSpace(p.valores["motivo"]); m != "" {
		cuerpo["reason"] = m
	}
	return hecho(p, http.MethodPost, "/api/v1/user/agents/halt", nil, cuerpo, func(x struct {
		Halted []string `json:"halted"`
	}) {
		if len(x.Halted) == 0 {
			p.di("Ningún agente nuevo que parar.")
			return
		}
		p.di("Parados: %s. Los reanuda una persona en la web.", linea(strings.Join(x.Halted, ", ")))
	})
}

func (p *peticion) agenteCortar() error {
	ruta, err := rutaAgente(p.args[0])
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/revoke-credentials", nil, nil, func(x struct {
		Handle         string `json:"handle"`
		Sessions       int    `json:"sessions"`
		Tokens         int    `json:"tokens"`
		Authorizations int    `json:"authorizations"`
		Runners        int    `json:"runners"`
		CIPolicies     int    `json:"ci_policies"`
	}) {
		p.di("@%s: revocados %d tokens, %d sesiones, %d autorizaciones, %d runners y %d políticas de CI.", linea(x.Handle), x.Tokens,
			x.Sessions, x.Authorizations, x.Runners, x.CIPolicies)
	})
}

// avisoDeVencimiento es con cuánta antelación «agentes» dice que un token vence.
const avisoDeVencimiento = 14 * 24 * time.Hour

type alcanceAgente struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

type resumenAgente struct {
	Handle      string     `json:"handle"`
	Responsible string     `json:"responsible"`
	Disabled    bool       `json:"disabled"`
	PausedAt    *time.Time `json:"paused_at"`
	HaltedAt    *time.Time `json:"halted_at"`
	HaltReason  string     `json:"halt_reason"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	Credentials int        `json:"credentials"`
	ExpiresNext *time.Time `json:"credentials_expire_at"`
	Working     []struct {
		Project  string    `json:"project"`
		Folder   string    `json:"folder"`
		Task     string    `json:"task"`
		Since    time.Time `json:"since"`
		Stalled  bool      `json:"stalled"`
		NoSignal bool      `json:"no_signal"`
	} `json:"working"`
	Asking []struct {
		Project  string `json:"project"`
		ID       string `json:"id"`
		Blocked  bool   `json:"blocked"`
		Question string `json:"question"`
		URL      string `json:"url"`
	} `json:"waiting_questions"`
	Limits     []string `json:"limits_reached"`
	LastChange *struct {
		Project string    `json:"project"`
		Tx      int64     `json:"tx"`
		At      time.Time `json:"at"`
	} `json:"last_change"`
	Changes24h    int             `json:"changes_24h"`
	Reverted24h   int             `json:"reverted_24h"`
	TokensToday   int64           `json:"tokens_today"`
	Organizations []alcanceAgente `json:"organizations"`
	Projects      []alcanceAgente `json:"projects"`
	Pending       struct {
		Issues    int `json:"issues"`
		Queue     int `json:"queue"`
		Proposals int `json:"proposals"`
		Reviews   int `json:"reviews"`
		Questions int `json:"questions"`
	} `json:"pending"`
	Transfer *struct {
		To        string    `json:"to"`
		ExpiresAt time.Time `json:"expires_at"`
	} `json:"pending_transfer"`
}

func (p *peticion) agentes() error {
	q := url.Values{}
	if org := strings.TrimSpace(p.valores["org"]); org != "" {
		q.Set("org", org)
	}
	return leer(p, "/api/v1/user/agents", q, func(d struct {
		Agents     []resumenAgente `json:"agents"`
		Incomplete []string        `json:"incomplete"`
	}) {
		if len(d.Agents) == 0 {
			p.di("No hay agentes.")
		}
		for _, x := range d.Agents {
			estado, uso := "", p.tr("sin usar")
			switch {
			case x.Disabled:
				estado = "desactivado"
			case x.HaltedAt != nil:
				estado = "parado"
				if x.HaltReason != "" {
					estado += " (" + linea(x.HaltReason) + ")"
				}
			case x.PausedAt != nil:
				estado = p.tr("en pausa")
			}
			if x.LastUsedAt != nil {
				uso = "usado " + fecha(*x.LastUsedAt)
			}
			p.di("%s", partes("@"+linea(x.Handle), "responde "+linea(x.Responsible), estado, uso, fmt.Sprintf("credenciales: %d", x.Credentials)))
			for _, l := range x.Limits {
				p.di("  frenado: %s", linea(l))
			}
			if c := x.LastChange; c != nil {
				p.di("  último cambio: %s", partes(fmt.Sprintf(p.tr("@%d en %s"), c.Tx, linea(c.Project)), fecha(c.At)))
			}
			if x.Changes24h > 0 || x.Reverted24h > 0 || x.TokensToday > 0 {
				p.di("  24 h: %d entrados, %d revertidos; tokens hoy: %d", x.Changes24h, x.Reverted24h, x.TokensToday)
			}
			for _, w := range x.Working {
				marca := ""
				switch {
				case w.NoSignal:
					marca = p.tr("sin latido")
				case w.Stalled:
					marca = "atascado"
				}
				p.di("  haciendo: %s", partes(linea(w.Project), linea(w.Folder), linea(w.Task), desde(w.Since), marca))
			}
			for _, a := range x.Asking {
				parada := ""
				if a.Blocked {
					parada = p.tr("(está parado)")
				}
				p.di("  pregunta: %s", partes(linea(a.Project), linea(a.ID), parada, linea(a.Question)))
				p.di("    la contesta una persona en %s", linea(a.URL))
			}
			if x.ExpiresNext != nil && time.Until(*x.ExpiresNext) < avisoDeVencimiento {
				p.di("  un token vence %s (míralo con «%s sesiones»)", fecha(*x.ExpiresNext), terminalid.Nombre)
			}
			if x.Transfer != nil {
				p.di("  traspaso pendiente a @%s (vence %s)", linea(x.Transfer.To), fecha(x.Transfer.ExpiresAt))
			}
			var llega []string
			for _, a := range append(x.Organizations, x.Projects...) {
				llega = append(llega, linea(a.Name)+" ("+p.enClaroRol(a.Role)+")")
			}
			if len(llega) > 0 {
				p.di("  llega a: %s", strings.Join(llega, ", "))
			}
			var falta []string
			for _, c := range []struct {
				n   int
				que string
			}{{x.Pending.Issues, "issues asignados"}, {x.Pending.Queue, p.tr("tomados de la cola")}, {x.Pending.Proposals, "propuestas abiertas"},
				{x.Pending.Reviews, "revisiones pedidas"}, {x.Pending.Questions, p.tr("preguntas sin contestar")}} {
				if c.n > 0 {
					falta = append(falta, fmt.Sprintf("%s: %d", c.que, c.n))
				}
			}
			if len(falta) > 0 {
				p.di("  pendiente: %s", strings.Join(falta, ", "))
			}
		}
		if len(d.Incomplete) > 0 {
			p.di("No se pudo leer %s: puede faltar algo.", linea(strings.Join(d.Incomplete, ", ")))
		}
	})
}
