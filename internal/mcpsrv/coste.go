package mcpsrv

// issue_cost: cuánto costó un issue o un plan y, sin número, los más caros del periodo. Son GET /issues/{number}/cost y
// GET /stats/issue-costs, solo para miembros.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type issueCostInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number,omitempty" jsonschema:"número del issue; sin él, los más caros del periodo"`
	Days    int    `json:"days,omitempty" jsonschema:"sin number: 7, 30 o 90 días; 30 si no se dice"`
}

type issueCostRow struct {
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	Takes       int      `json:"takes"`
	Finished    int      `json:"finished"`
	Failed      int      `json:"failed"`
	Relays      int      `json:"relays"`
	Removed     int      `json:"removed"`
	Holders     []string `json:"holders"`
	Agents      []string `json:"agents"`
	Changes     int      `json:"changes"`
	Reverted    int      `json:"reverted"`
	Tokens      int64    `json:"tokens"`
	QueueToLand *int64   `json:"seconds_queue_to_land"`
}

// line son las cifras de un issue en una línea; los nombres de agente van limpios como el resto del texto ajeno.
func (r issueCostRow) line(t *text) string {
	names := func(list []string) string { return t.inline(strings.Join(list, ", "), 600) }
	took := "sin tiempo desde la cola que conste"
	if r.QueueToLand != nil {
		took = "de la cola a entrar " + (time.Duration(*r.QueueToLand) * time.Second).String()
	}
	out := fmt.Sprintf("%d tokens declarados; %d cambios entrados (%d revertidos); tomado %d veces (%d terminaron, %d sin éxito, %d relevos, %d retiradas); %s",
		r.Tokens, r.Changes, r.Reverted, r.Takes, r.Finished, r.Failed, r.Relays, r.Removed, took)
	if len(r.Agents) > 0 {
		out += "; agentes: " + names(r.Agents)
	}
	if len(r.Holders) > 0 {
		out += "; ahora lo tiene " + names(r.Holders)
	}
	return out
}

func registerIssueCost(srv *mcp.Server, s *session) {
	add(srv, "issue_cost", "Cuánto costó un issue", "Cuánto costó un issue o plan: tomas, relevos, cambios, reversiones, tiempo y tokens. Sin number, los más caros. Solo miembros.", true, s.issueCost)
}

func (s *session) issueCost(ctx context.Context, in issueCostInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Number <= 0 {
		return s.issueCostTop(ctx, base, in.Days)
	}
	var out struct {
		Issue     issueCostRow   `json:"issue"`
		Tasks     []issueCostRow `json:"tasks"`
		Total     issueCostRow   `json:"total"`
		Unknown   []string       `json:"unknown"`
		Truncated bool           `json:"truncated"`
	}
	if err := s.get(ctx, base+"/issues/"+strconv.Itoa(in.Number)+"/cost", &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.foreign(func() {
		t.line("#%d %s", out.Issue.Number, t.inline(out.Issue.Title, 200))
		t.line("%s", out.Issue.line(t))
		if len(out.Tasks) > 0 {
			t.line("Con sus %d sub-issues, cada cambio una vez: %s", len(out.Tasks), out.Total.line(t))
			for _, x := range out.Tasks {
				t.line("#%d %s: %s", x.Number, t.inline(x.Title, 200), x.line(t))
			}
		}
	})
	t.line("Lo que no se sabe:")
	for _, u := range out.Unknown {
		t.line("- %s", u)
	}
	if out.Truncated {
		t.line("Hay más gasto del que se lee de una vez: las cifras se quedan cortas.")
	}
	return t.finish(), nil
}

func (s *session) issueCostTop(ctx context.Context, base string, days int) (string, error) {
	path := base + "/stats/issue-costs"
	if days > 0 {
		path += "?days=" + strconv.Itoa(days)
	}
	var out struct {
		Days         int   `json:"days"`
		Declared     int64 `json:"declared_tokens"`
		Unattributed int64 `json:"unattributed_tokens"`
		Truncated    bool  `json:"truncated"`
		Data         []struct {
			Number   int    `json:"number"`
			Title    string `json:"title"`
			Tokens   int64  `json:"tokens"`
			Changes  int    `json:"changes"`
			Reverted int    `json:"reverted"`
			Shared   int    `json:"shared_changes"`
			Failed   int    `json:"failed"`
			Relays   int    `json:"relays"`
		} `json:"data"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Últimos %d días: %d tokens declarados, de ellos %d no se pueden atribuir a ningún issue (sin @N, o de un cambio que no enlaza ninguno).",
		out.Days, out.Declared, out.Unattributed)
	if len(out.Data) > 0 {
		t.foreign(func() {
			for _, x := range out.Data {
				l := fmt.Sprintf("#%d %s: %d tokens, %d cambios (%d revertidos), %d intentos sin éxito, %d relevos", x.Number, t.inline(x.Title, 200), x.Tokens, x.Changes, x.Reverted, x.Failed, x.Relays)
				if x.Shared > 0 {
					l += fmt.Sprintf("; %d cambios son también de otros issues y cuentan entero en cada uno", x.Shared)
				}
				t.line("%s", l)
			}
		})
	}
	if out.Truncated {
		t.line("Hay más gasto del que se lee de una vez: las cifras se quedan cortas.")
	}
	return t.finish(), nil
}
