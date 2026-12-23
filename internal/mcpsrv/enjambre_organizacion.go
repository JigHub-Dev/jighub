package mcpsrv

// swarm_status con org: cómo va cada proyecto de una organización (GET …/orgs/{org}/swarm), como `jh organizacion enjambre`.

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// orgSwarmShown es cuántos proyectos van; el resto se cuenta. La API pone primero lo que pide atención.
const orgSwarmShown = 60

func (s *session) orgSwarmStatus(ctx context.Context, in swarmStatusInput) (string, error) {
	if in.Project != "" {
		return "", errors.New("di «project» o «org», uno solo")
	}
	path, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var out struct {
		Projects []struct {
			Project     string   `json:"project"`
			Trunk       string   `json:"trunk"`
			Incident    int64    `json:"incident"`
			Owner       string   `json:"incident_owner"`
			OwnerQuiet  bool     `json:"incident_owner_quiet"`
			Agents      int      `json:"agents_working"`
			Idle        int      `json:"agents_stalled"`
			SaysStuck   int      `json:"agents_say_stuck"`
			StuckAgents []string `json:"stuck_agents"`
			Halted      bool     `json:"halted"`
			Queue       struct {
				Taken     int  `json:"taken"`
				Waiting   int  `json:"waiting"`
				Exhausted int  `json:"exhausted"`
				Changed   int  `json:"changed"`
				Paused    bool `json:"paused"`
			} `json:"queue"`
			Needs struct {
				Total int `json:"total"`
			} `json:"needs_person"`
		} `json:"projects"`
		Attention int `json:"attention"`
		Others    int `json:"others"`
	}
	if err := s.get(ctx, path+"/swarm", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Proyectos tuyos: %d; piden atención: %d.", len(out.Projects), out.Attention)
	if len(out.Projects) > 0 {
		t.open()
		for _, p := range out.Projects[:min(len(out.Projects), orgSwarmShown)] {
			trunk := map[string]string{"red": "ROJO", "green": "verde", "unverified": "sin verificar", "unknown": "sin datos recientes"}[p.Trunk]
			if p.Trunk == "red" {
				switch {
				case p.Owner == "":
					trunk += ", nadie lo lleva"
				case p.OwnerQuiet:
					trunk += ", lo lleva " + t.inline(p.Owner, 80) + " (sin señales)"
				default:
					trunk += ", lo lleva " + t.inline(p.Owner, 80)
				}
				if p.Incident != 0 {
					trunk += " (incidente " + strconv.FormatInt(p.Incident, 10) + ")"
				}
			}
			line := "- " + t.inline(p.Project, 200) + ": " + trunk
			add := func(name string, n int) {
				if n > 0 {
					line += " · " + name + " " + strconv.Itoa(n)
				}
			}
			if p.Halted {
				line += " · enjambre PARADO"
			}
			add("agentes trabajando", p.Agents)
			add("parados o sin latido", p.Idle)
			add("dicen estar atascados", p.SaysStuck)
			if len(p.StuckAgents) > 0 {
				line += " (" + t.inline(strings.Join(p.StuckAgents[:min(len(p.StuckAgents), 6)], ", "), 300) + ")"
			}
			add("cola tomadas", p.Queue.Taken)
			add("esperando", p.Queue.Waiting)
			add("sin intentos", p.Queue.Exhausted)
			add("por volver a poner", p.Queue.Changed)
			if p.Queue.Paused {
				line += " · reparto pausado"
			}
			add("esperan a una persona", p.Needs.Total)
			t.line("%s", line)
		}
		t.close()
	}
	if n := len(out.Projects) - orgSwarmShown; n > 0 {
		t.line("Y %d proyectos más, sin nada más urgente.", n)
	}
	if out.Others > 0 {
		t.line("De %d proyectos que ves y no son tuyos no sale nada: el enjambre es de sus miembros.", out.Others)
	}
	t.line("Uno por dentro: swarm_status con project.")
	return t.finish(), nil
}
