package mcpsrv

// queue_limits: el plazo y los topes de la cola de un proyecto (GET …/queue/limits), como `jh cola limites`.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type queueLimitsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

func registerQueueLimits(srv *mcp.Server, s *session) {
	add(srv, "queue_limits", "Topes de la cola", "Plazo de una toma, topes de la cola y el cortacircuitos con los agentes frenados. Se cambian en la web; levantar un freno es de una persona.", true, s.queueLimits)
}

func (s *session) queueLimits(ctx context.Context, in queueLimitsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var l struct {
		LeaseHours int    `json:"lease_hours"`
		PerAgent   int    `json:"per_agent"`
		PerOwner   int    `json:"per_owner"`
		PerProject int    `json:"per_project"`
		MaxQueued  int    `json:"max_queued"`
		MaxTries   int    `json:"max_tries"`
		OnClash    string `json:"on_clash"`
		Paused     *struct {
			By string `json:"by"`
		} `json:"paused"`
	}
	if err := s.get(ctx, base+"/queue/limits", &l); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if l.Paused != nil {
		t.line("El reparto está pausado: nadie toma más hasta que una persona lo reanude.")
	}
	t.line("Una toma dura %d horas. Tomados a la vez: %d por agente, %d por responsable y %d en el proyecto.", l.LeaseHours, l.PerAgent, l.PerOwner, l.PerProject)
	t.line("Caben %d issues en la cola; tras %d intentos sin éxito, un issue espera a una persona.", l.MaxQueued, l.MaxTries)
	if l.OnClash == "esperar" {
		t.line("Lo que comparte carpetas con alguien que está ahí no se reparte mientras siga (como mucho un plazo).")
	} else {
		t.line("Lo que comparte carpetas con alguien que está ahí sale después; si solo queda eso, se reparte diciendo quién está.")
	}
	if err := s.queueBreaker(ctx, base, t); err != nil {
		return "", err
	}
	return t.finish(), nil
}

// queueBreaker dice si el cortacircuitos está puesto y a quién frenó (GET …/queue/breaker): es por lo que un agente deja de
// recibir tareas sin que nada más lo diga.
func (s *session) queueBreaker(ctx context.Context, base string, t *text) error {
	var b struct {
		Reverts int `json:"reverts"`
		Hours   int `json:"hours"`
		Stopped []struct {
			Agent string    `json:"agent"`
			Txs   []uint64  `json:"txs"`
			Since time.Time `json:"since"`
		} `json:"stopped"`
	}
	if err := s.get(ctx, base+"/queue/breaker", &b); err != nil {
		return err
	}
	if b.Reverts == 0 {
		t.line("Cortacircuitos: apagado.")
	} else {
		t.line("Cortacircuitos: deja de dar tareas a un agente tras %d reversiones en %d horas.", b.Reverts, b.Hours)
	}
	for _, x := range b.Stopped {
		txs := make([]string, len(x.Txs))
		for i, tx := range x.Txs {
			txs[i] = "@" + strconv.FormatUint(tx, 10)
		}
		t.line("Frenado: %s desde %s, por %s. Lo levanta una persona.", t.inline(x.Agent, 80), x.Since.UTC().Format("2006-01-02 15:04"), strings.Join(txs, " "))
	}
	return nil
}
