package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"jighub/internal/avisoref"
)

// Para que decenas de agentes no inunden a una persona (docs/NOTIFICACIONES.md, «Con muchos agentes»): lo repetido se junta en una
// entrada y lo que le pide algo va delante de lo que solo cuenta. Nada se pierde: cada aviso sigue suelto en la web.

// GroupFrom es desde cuántos avisos del mismo tipo y proyecto se juntan: hasta tres se leen bien enteros.
const GroupFrom = 4

// groupShown son los avisos de un grupo que se nombran en el correo.
const groupShown = 3

// informational son los tipos que solo cuentan algo. Lo que no está aquí (ni va en resúmenes) se tiene por que pide algo, para
// que un tipo nuevo no quede enterrado.
var informational = map[string]bool{
	string(KindHistory): true, string(KindRelease): true, string(KindMarker): true, string(KindPath): true, string(KindSearch): true,
	string(KindFilter): true, string(KindSnippetComment): true, string(KindReportReviewed): true,
	// Los de la conversación y de los issues (internal/conv).
	"closed": true, "reopened": true, "unblocked": true, "subs_done": true, "sub_replaced": true, "dep_removed": true,
	"stale": true, "ref": true, "answer_accepted": true, "review_ok": true, "announcement": true, "welcome": true,
	"follow_comment": true, "follow_version": true, "follow_merged": true, "follow_closed": true, "follow_approved": true,
	"follow_changes": true, "follow_discussion": true,
}

// Informational dice si un aviso solo cuenta algo: no espera que la persona haga nada.
func Informational(kind, urgency string) bool {
	return urgency == string(Summary) || informational[kind]
}

// groupNames es cómo se dicen en plural los tipos que se juntan. Las preguntas tienen su propia frase (GroupTitle).
var groupNames = map[Kind]string{
	KindApproval:   "aprobaciones pendientes",
	KindRevert:     "reversiones de lo tuyo",
	KindRepair:     "reparaciones pendientes",
	KindConcern:    "reparos de revisión",
	KindStalled:    "agentes parecen parados",
	KindStuck:      "atascos en la cola de land",
	KindStall:      "alertas de que el enjambre se atasca",
	KindAgentStuck: "agentes dicen que están atascados",
	KindAgentLimit: "paradas de agentes por un tope",
	KindBudget:     "avisos de presupuesto",
	KindQueue:      "avisos de la cola de agentes",
	KindTaskHold:   "avisos de tareas y su aprobación",
	KindTaskFailed: "tareas que fallan",
	KindProposal:   "avisos de propuestas",
}

// Groupable dice si un aviso se puede juntar con los de su tipo. agent es quien lo causó (`detail.por`): una pregunta sin él es
// la respuesta que le llega a un agente, no alguien preguntando.
func Groupable(kind, agent string) bool {
	if kind == string(KindQuestion) {
		return agent != ""
	}
	_, ok := groupNames[Kind(kind)]
	return ok
}

// NoticeAgent es el nombre del agente que causó un aviso, si su detalle lo dice.
func NoticeAgent(detail []byte) string {
	var d struct {
		Por string `json:"por"`
	}
	_ = json.Unmarshal(detail, &d)
	return d.Por
}

// GroupTitle es la frase de n avisos del mismo tipo: «12 agentes preguntan». agents son quienes los causan, uno por aviso.
func GroupTitle(kind string, n int, agents []string) string {
	if kind != string(KindQuestion) {
		return fmt.Sprintf("%d %s", n, groupNames[Kind(kind)])
	}
	distinct := slices.Compact(slices.Sorted(slices.Values(agents)))
	switch {
	case len(distinct) == n:
		return fmt.Sprintf("%d agentes preguntan", n)
	case len(distinct) == 1:
		return fmt.Sprintf("%d preguntas de %s", n, distinct[0])
	}
	return fmt.Sprintf("%d preguntas de %d agentes", n, len(distinct))
}

type groupKey struct {
	kind, project string
	informa       bool
}

// groupEntries junta en una entrada los avisos repetidos de un correo, en el sitio del primero.
func groupEntries(base string, list []entry) []entry {
	members := map[groupKey][]entry{}
	for _, e := range list {
		if Groupable(e.kind, e.by) {
			k := groupKey{e.kind, e.project, e.informa}
			members[k] = append(members[k], e)
		}
	}
	var out []entry
	done := map[groupKey]bool{}
	for _, e := range list {
		k := groupKey{e.kind, e.project, e.informa}
		m := members[k]
		if !Groupable(e.kind, e.by) || len(m) < GroupFrom {
			out = append(out, e)
			continue
		}
		if !done[k] {
			done[k] = true
			out = append(out, groupOf(base, k, m))
		}
	}
	return out
}

func groupOf(base string, k groupKey, m []entry) entry {
	agents := make([]string, len(m))
	for i, e := range m {
		agents[i] = e.by
	}
	// Primero quien está parado esperando la respuesta.
	stopped := func(e entry) int {
		if k.kind == string(KindQuestion) && strings.Contains(e.title, " pregunta (está parado)") {
			return 0
		}
		return 1
	}
	first := slices.Clone(m)
	slices.SortStableFunc(first, func(a, b entry) int { return cmp.Compare(stopped(a), stopped(b)) })
	var lines []string
	for _, e := range first[:min(len(first), groupShown)] {
		lines = append(lines, "- "+e.title)
		if e.link != "" {
			lines = append(lines, "  "+avisoref.Marked(e.link))
		}
	}
	if rest := len(m) - groupShown; rest > 0 {
		lines = append(lines, fmt.Sprintf("y %d más", rest))
	}
	return entry{kind: k.kind, project: k.project, informa: k.informa, category: m[0].category, count: len(m),
		title: GroupTitle(k.kind, len(m), agents), body: strings.Join(lines, "\n"), link: listLink(base, k.kind, k.project)}
}

// listLink es dónde se ve entero un grupo: la página de preguntas del proyecto o «Para mirar» filtrado (los tipos de
// conv.NoticeType).
func listLink(base, kind, project string) string {
	if kind == string(KindQuestion) && project != "" {
		return base + "/" + project + "/preguntas"
	}
	switch Kind(kind) {
	case KindQueue:
		kind = "issue"
	case KindTaskHold, KindTaskFailed:
		kind = "tarea"
	case KindRepair:
		kind = string(KindRevert)
	}
	v := url.Values{"tipo": {kind}}
	if project != "" {
		v.Set("proyecto", project)
	}
	return base + "/para-mirar?" + v.Encode()
}

// overflow resume lo que no se detalló en un correo: cuánto queda de cada proyecto y cuánto de ello pide algo.
func overflow(base string, rest []entry) string {
	type tally struct{ all, asks int }
	var projects []string
	by := map[string]*tally{}
	total := 0
	for _, e := range rest {
		n := max(e.count, 1)
		t := by[e.project]
		if t == nil {
			t = &tally{}
			by[e.project] = t
			projects = append(projects, e.project)
		}
		t.all, total = t.all+n, total+n
		if !e.informa {
			t.asks += n
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Y %d más: %s/para-mirar\n", total, base)
	for _, p := range projects {
		t := by[p]
		name := p
		if name == "" {
			name = "tu cuenta"
		}
		fmt.Fprintf(&b, "  %s: %d", name, t.all)
		if t.asks > 0 {
			fmt.Fprintf(&b, " (te piden algo: %d)", t.asks)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return b.String()
}
