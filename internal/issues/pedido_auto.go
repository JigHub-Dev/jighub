package issues

// El pedido automático: lo que entró desde una misma conversación, sin que nadie cree nada. Se calcula al leer, del tronco ya
// indexado; no tiene tabla. La conversación se reconoce por el nombre del agente: lo que cuelga de él (subagentes, «raíz/hijo»)
// es suyo. Cuando el nombre lo puso el arnés (claude-<resumen de la sesión>) es una sola conversación; con un nombre elegido,
// que se puede repetir días después, se corta tras autoRequestGap sin cambios.

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

const (
	// autoRequestGap es cuánto puede pasar entre dos cambios de un nombre elegido para que sigan siendo el mismo pedido.
	autoRequestGap = 3 * time.Hour
	// autoRequestWindow son los cambios más recientes que se agrupan.
	autoRequestWindow = 2000
)

var harnessSession = regexp.MustCompile(`^claude-[0-9a-f]{6}$`)

// AutoRequest es un pedido automático.
type AutoRequest struct {
	ID      uint64 // el @N de su primer cambio
	Title   string // la tarea de jig del primer cambio de quien dirige; sin ella, la del primero o su motivo
	Human   string
	Changes []PedidoChange // del más antiguo al más nuevo
	First   time.Time
	Last    time.Time
}

// Unseen son los cambios sin dar por vistos.
func (r AutoRequest) Unseen() (n int) {
	for _, c := range r.Changes {
		if !c.Seen {
			n++
		}
	}
	return n
}

// AutoRequests son los pedidos automáticos de un proyecto, el que se movió último primero.
type AutoRequests struct {
	Requests  []AutoRequest
	Truncated bool // hay cambios más viejos que no se miraron: el más antiguo puede estar cortado
}

// agentRoot es el nombre del que dirige: sin la persona que jig antepone y sin lo que cuelga de él.
func agentRoot(agent, human string) string {
	if human != "" {
		agent = strings.TrimPrefix(agent, human+"/")
	}
	root, _, _ := strings.Cut(agent, "/")
	return root
}

// AutoRequests agrupa los últimos cambios de p. Quien llama ya comprobó que puede leer su código; viewer es la cuenta que
// mira (uuid.Nil: nadie) y solo cambia Seen.
func (s *Service) AutoRequests(ctx context.Context, p conv.Project, viewer uuid.UUID) (AutoRequests, error) {
	var out AutoRequests
	rows, err := s.q.AutoRequestLands(ctx, store.AutoRequestLandsParams{ProjectID: p.ID, MaxRows: autoRequestWindow})
	if err != nil {
		return out, err
	}
	out.Truncated = len(rows) == autoRequestWindow
	slices.Reverse(rows) // del más antiguo al más nuevo

	var txs []int64
	out.Requests = groupLands(p, rows)
	for _, g := range out.Requests {
		for _, c := range g.Changes {
			txs = append(txs, int64(c.Tx))
		}
	}
	if len(txs) == 0 {
		return out, nil
	}
	reverted, err := s.revertStates(ctx, p, txs)
	if err != nil {
		return out, err
	}
	for i := range out.Requests {
		for k := range out.Requests[i].Changes {
			c := &out.Requests[i].Changes[k]
			c.RevertedBy = uint64(reverted[int64(c.Tx)].by)
		}
	}
	groups := make([][]PedidoChange, len(out.Requests))
	for i := range out.Requests {
		groups[i] = out.Requests[i].Changes
	}
	if err := s.fillSeen(ctx, viewer, groups...); err != nil {
		return out, err
	}
	slices.SortStableFunc(out.Requests, func(a, b AutoRequest) int { return b.Last.Compare(a.Last) })
	return out, nil
}

// groupLands agrupa cambios de p, del más antiguo al más nuevo, en pedidos automáticos. Cada grupo es de una persona y una raíz
// de agente: con todos los cambios de esas dos sale igual que con los de todo el proyecto (autoRequestsOf cuenta con ello).
func groupLands(p conv.Project, rows []store.AutoRequestLandsRow) []AutoRequest {
	type key struct{ human, root string }
	open := map[key]int{}
	var titled []bool // el título ya es la tarea de quien dirige
	var out []AutoRequest
	for _, r := range rows {
		human := ""
		if r.Human != nil {
			human = *r.Human
		}
		root := agentRoot(r.Agent, human)
		k := key{human, root}
		i, had := open[k]
		at := r.LandedAt.Time
		if !had || !harnessSession.MatchString(root) && at.Sub(out[i].Last) > autoRequestGap {
			i = len(out)
			open[k] = i
			out = append(out, AutoRequest{ID: uint64(r.Tx), Human: mensaje.SinCorreos(human), First: at,
				Title: mensaje.SinCorreos(r.Task)})
			titled = append(titled, false)
		}
		g := &out[i]
		if !titled[i] && r.Task != "" && strings.TrimPrefix(r.Agent, human+"/") == root {
			g.Title, titled[i] = mensaje.SinCorreos(r.Task), true
		}
		if g.Title == "" {
			g.Title = mensaje.Titulo(r.Motive)
		}
		g.Last = at
		g.Changes = append(g.Changes, PedidoChange{Project: p, Tx: uint64(r.Tx), Agent: r.Agent, Human: mensaje.SinCorreos(human),
			Motive: mensaje.Titulo(r.Motive), Task: mensaje.SinCorreos(r.Task), At: at, Declared: r.Declared})
	}
	return out
}
