package mcpsrv

// Apartar una tarea para empezar («me encargo»), desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/community"
)

type claimTaskInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número del issue"`
	Release bool   `json:"release,omitempty" jsonschema:"true: la sueltas. Una persona que mantiene el proyecto quita así la de otra cuenta"`
	textInput
}

type listClaimsInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; sin él, las tuyas y las de tus agentes"`
	textInput
}

type taskClaimsSettingsInput struct {
	Project      string `json:"project" jsonschema:"org/proyecto"`
	Enabled      *bool  `json:"enabled,omitempty" jsonschema:"si se pueden apartar tareas; apagado de origen"`
	Days         *int   `json:"days,omitempty" jsonschema:"días sin avance antes de caducar, de 1 a 60"`
	MaxPerPerson *int   `json:"max_per_person,omitempty" jsonschema:"a la vez por persona con sus agentes, de 1 a 20"`
}

type claimView struct {
	Org         string    `json:"org"`
	Project     string    `json:"project"`
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	By          string    `json:"by"`
	Responsible string    `json:"responsible"`
	ExpiresAt   time.Time `json:"expires_at"`
	InProposal  bool      `json:"in_proposal"`
	URL         string    `json:"url"`
}

func registerClaimTools(srv *mcp.Server, s *session) {
	add(srv, "claim_task", "Apartar una tarea (me encargo)", "Aparta un issue «para empezar» de un proyecto público que lo permite; release lo suelta. No asigna ni da permisos. Caduca si no comentas o propones. Un agente solo los «aptos para agentes».", false, s.claimTask)
	add(srv, "list_claims", "Tareas apartadas", "Las tareas apartadas de un proyecto o, sin project, las tuyas y las de tus agentes: quién la lleva y hasta cuándo.", true, s.listClaims)
	add(srv, "set_task_claims", "Permitir que se aparten tareas", "Enciende o apaga en un proyecto el apartar tareas para empezar, con sus días y su tope. Lo puede una persona que mantiene el proyecto, no un agente.", false, s.setTaskClaims)
}

func claimLine(t *text, c claimView) {
	by := "alguien"
	if c.By != "" {
		by = "@" + c.By
	}
	if c.Responsible != "" {
		by += " (responde @" + c.Responsible + ")"
	}
	until := "hasta " + c.ExpiresAt.UTC().Format("2006-01-02 15:04") + " UTC si no avanza"
	if c.InProposal {
		until = "con propuesta abierta"
	}
	t.line("- %s/%s#%d %s", c.Org, c.Project, c.Number, t.inline(c.Title, 200))
	t.line("  la lleva %s, %s", by, until)
}

func (s *session) claimTask(ctx context.Context, in claimTaskInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Number <= 0 {
		return "", errors.New("«number» es el número del issue")
	}
	path := base + "/issues/" + strconv.Itoa(in.Number) + "/claim"
	if in.Release {
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		return s.dice("Soltada: ya la puede tomar otra persona."), nil
	}
	var c claimView
	if err := s.call(ctx, http.MethodPut, path, nil, &c); err != nil {
		var no *apiError
		if errors.As(err, &no) && no.Code == community.CodeClaimsOff {
			return "", fmt.Errorf("%s No hace falta apartar para trabajar en un issue: take_issue toma de la cola y, si te pidieron este, trabaja en él y di en un comment que lo llevas", no.Message)
		}
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s", s.dice("Apartada. Cuenta en un comentario cómo vas para que no caduque; si no puedes, suéltala (claim_task con release=true)."))
	t.open()
	claimLine(t, c)
	t.close()
	return t.finish(), nil
}

func (s *session) listClaims(ctx context.Context, in listClaimsInput) (string, error) {
	var list []claimView
	var head string
	if in.Project == "" {
		if err := s.get(ctx, "/api/v1/user/claims", &list); err != nil {
			return "", err
		}
		head = "Tus tareas apartadas"
	} else {
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		var v struct {
			Settings struct {
				Enabled bool `json:"enabled"`
				Days    int  `json:"days"`
				Max     int  `json:"max_per_person"`
			} `json:"settings"`
			Claims []claimView `json:"claims"`
		}
		if err := s.get(ctx, base+"/claims", &v); err != nil {
			return "", err
		}
		if !v.Settings.Enabled {
			return "Este proyecto no deja apartar tareas.", nil
		}
		list = v.Claims
		head = "Apartadas (caducan a los " + strconv.Itoa(v.Settings.Days) + " días sin avance; " + strconv.Itoa(v.Settings.Max) + " a la vez por persona)"
	}
	t := newText(ctx, in.textInput)
	t.line("%s: %d", head, len(list))
	if len(list) > 0 {
		t.open()
		for _, c := range list {
			claimLine(t, c)
		}
		t.close()
	}
	return t.finish(), nil
}

func (s *session) setTaskClaims(ctx context.Context, in taskClaimsSettingsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	change := map[string]any{}
	if in.Enabled != nil {
		change["enabled"] = *in.Enabled
	}
	if in.Days != nil {
		change["days"] = *in.Days
	}
	if in.MaxPerPerson != nil {
		change["max_per_person"] = *in.MaxPerPerson
	}
	if len(change) == 0 {
		return "", errors.New("manda «enabled», «days» o «max_per_person»; para mirar, list_claims")
	}
	var v struct {
		Enabled bool `json:"enabled"`
		Days    int  `json:"days"`
		Max     int  `json:"max_per_person"`
	}
	if err := s.call(ctx, http.MethodPatch, base+"/claims/settings", change, &v); err != nil {
		return "", err
	}
	state := "apagado"
	if v.Enabled {
		state = "encendido"
	}
	return s.dice("Apartar tareas: ") + state + s.dice(", caducan a los ") + strconv.Itoa(v.Days) + s.dice(" días sin avance, ") + strconv.Itoa(v.Max) + s.dice(" a la vez por persona."), nil
}
