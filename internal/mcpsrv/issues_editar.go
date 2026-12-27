package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// update_issue: cambiar un issue que ya existe. Es el PATCH de la API, con sus permisos: aquí no hay ninguna regla propia.
// No bloquea conversaciones: es moderar, y eso es de personas.

type updateIssueInput struct {
	Project         string   `json:"project" jsonschema:"org/proyecto"`
	Number          int      `json:"number"`
	Title           string   `json:"title,omitempty"`
	Body            *string  `json:"body,omitempty" jsonschema:"descripción entera en Markdown"`
	TextVersion     string   `json:"text_version,omitempty" jsonschema:"la marca que da get_issue; obligatoria con title o body"`
	State           string   `json:"state,omitempty" jsonschema:"open o closed"`
	StateReason     string   `json:"state_reason,omitempty" jsonschema:"al cerrar: resolved, not_planned o duplicate"`
	DuplicateOf     int      `json:"duplicate_of,omitempty" jsonschema:"el issue original, con state_reason=duplicate"`
	Comment         string   `json:"comment,omitempty" jsonschema:"comentario al cerrar (el motivo) o al reabrir"`
	ResolvedBy      uint64   `json:"resolved_by,omitempty" jsonschema:"cierra como resuelto por ese @N, que get_issue marca como «no lo cerró»; si se revierte, se reabre"`
	ResolvedProject string   `json:"resolved_by_project,omitempty" jsonschema:"el proyecto de resolved_by, si no es el del issue"`
	WithoutTests    bool     `json:"without_tests,omitempty" jsonschema:"cierra sin esperar las pruebas de los cambios «espera verde»; solo si te lo pidieron"`
	AddLabels       []string `json:"add_labels,omitempty"`
	RemoveLabels    []string `json:"remove_labels,omitempty"`
	AddAssignees    []string `json:"add_assignees,omitempty" jsonschema:"handles sin @"`
	RemoveAssignees []string `json:"remove_assignees,omitempty"`
	Milestone       *string  `json:"milestone,omitempty" jsonschema:"título del hito; vacío lo quita"`
	Type            *string  `json:"type,omitempty" jsonschema:"tipo de issue; vacío lo quita"`
	Estimate        *string  `json:"estimate,omitempty" jsonschema:"puntos (3) o talla (M), según el proyecto; vacío la quita"`
	DueOn           *string  `json:"due_on,omitempty" jsonschema:"fecha límite AAAA-MM-DD; vacío la quita"`
	Status          string   `json:"status,omitempty" jsonschema:"todo, doing o review"`
	Pinned          *bool    `json:"pinned,omitempty" jsonschema:"fijar arriba de la lista (hasta 3)"`
	Parent          *int     `json:"parent,omitempty" jsonschema:"issue del que es parte (sub-issue); 0 lo saca"`
	AddBlockedBy    []int    `json:"add_blocked_by,omitempty" jsonschema:"issues que lo bloquean"`
	RemoveBlockedBy []int    `json:"remove_blocked_by,omitempty"`
	SubIssuesOrder  []int    `json:"sub_issues_order,omitempty" jsonschema:"sub-issues de este que van primero, en este orden"`
}

func registerIssueEdit(srv *mcp.Server, s *session) {
	registerIssueBulk(srv, s)        // issues_lote.go
	registerProjectRelations(srv, s) // issues_cross.go
	add(srv, "issue_map", "Mapa de dependencias", "Los issues abiertos con dependencias, por pasos: cuáles se pueden empezar ya y qué espera cada uno. Del proyecto o de un hito.", true, s.issueMap)
	add(srv, "update_issue", "Cambiar un issue", "Edita, cierra, reabre, etiqueta, asigna o relaciona un issue; manda solo lo que cambia. Lo tuyo pide project.comment; lo demás, project.land. title y body piden text_version de get_issue.", false, s.updateIssue)
}

type issueMapInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Milestone string `json:"milestone,omitempty" jsonschema:"título del hito; sin él, todo el proyecto"`
	restInput        // corte.go
}

func (s *session) issueMap(ctx context.Context, in issueMapInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if m := strings.TrimSpace(in.Milestone); m != "" {
		base += "/issue-map?milestone=" + url.QueryEscape(m)
	} else {
		base += "/issue-map"
	}
	var out struct {
		Truncated bool `json:"truncated"`
		Issues    []struct {
			Project       string   `json:"project"`
			Number        int      `json:"number"`
			Title         string   `json:"title"`
			Step          int      `json:"step"`
			InMilestone   bool     `json:"in_milestone"`
			WaitsFor      []int    `json:"waits_for"`
			WaitsForOther []string `json:"waits_for_other"`
		} `json:"issues"`
	}
	if err := s.get(ctx, base, &out); err != nil {
		return "", err
	}
	if len(out.Issues) == 0 {
		return "No hay dependencias abiertas.", nil
	}
	t := newText(ctx, textInput{})
	t.line("Paso 1: se puede empezar ya; cada paso siguiente espera a algo del anterior.")
	t.open() // los títulos los escribió alguien
	for _, n := range out.Issues {
		waits := ""
		for _, w := range n.WaitsFor {
			waits += " #" + strconv.Itoa(w)
		}
		for _, w := range n.WaitsForOther {
			waits += " " + t.inline(w, 80)
		}
		if waits != "" {
			waits = " · espera a" + waits
		}
		in := ""
		if n.InMilestone {
			in = " · del hito"
		}
		t.line("paso %d · %s#%d %s%s%s", n.Step, t.inline(n.Project, 80), n.Number, t.inline(n.Title, 80), waits, in)
	}
	t.close()
	if out.Truncated {
		t.line("Hay más dependencias: el mapa está incompleto.")
	}
	return t.finish(), nil
}

// body es el PATCH: solo lo que se dijo.
func (in updateIssueInput) body() (map[string]any, error) {
	out := map[string]any{}
	text := func(k, v string) {
		if v != "" {
			out[k] = v
		}
	}
	list := func(k string, v []string) {
		if len(v) > 0 {
			out[k] = v
		}
	}
	text("title", in.Title)
	text("state", in.State)
	text("state_reason", in.StateReason)
	text("comment", in.Comment)
	text("resolved_by_project", in.ResolvedProject)
	if in.ResolvedBy > 0 {
		out["resolved_by"] = in.ResolvedBy
	}
	if in.WithoutTests {
		out["without_tests"] = true
	}
	if (in.ResolvedBy > 0 || in.WithoutTests) && in.State == "" {
		out["state"] = "closed"
	}
	text("status", in.Status)
	list("add_labels", in.AddLabels)
	list("remove_labels", in.RemoveLabels)
	list("add_assignees", in.AddAssignees)
	list("remove_assignees", in.RemoveAssignees)
	if len(in.AddBlockedBy) > 0 {
		out["add_blocked_by"] = in.AddBlockedBy
	}
	if len(in.RemoveBlockedBy) > 0 {
		out["remove_blocked_by"] = in.RemoveBlockedBy
	}
	if len(in.SubIssuesOrder) > 0 {
		out["sub_issues_order"] = in.SubIssuesOrder
	}
	if in.DuplicateOf > 0 {
		out["duplicate_of"] = in.DuplicateOf
	}
	if in.Body != nil {
		out["body"] = *in.Body
	}
	if in.Milestone != nil {
		out["milestone"] = *in.Milestone
	}
	if in.Type != nil {
		out["type"] = *in.Type
	}
	if in.Estimate != nil {
		out["estimate"] = *in.Estimate
	}
	if in.DueOn != nil {
		out["due_on"] = *in.DueOn
	}
	if in.Pinned != nil {
		out["pinned"] = *in.Pinned
	}
	if in.Parent != nil {
		out["parent"] = *in.Parent
	}
	if len(out) == 0 {
		return nil, errors.New("di qué cambiar")
	}
	if in.Title != "" || in.Body != nil {
		// Sin la marca se escribiría encima de lo que otra persona cambió después de que lo leyeras.
		if in.TextVersion == "" {
			return nil, errors.New("title y body piden text_version: léelo con get_issue")
		}
		out["text_version"] = in.TextVersion
	}
	return out, nil
}

func (s *session) updateIssue(ctx context.Context, in updateIssueInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body, err := in.body()
	if err != nil {
		return "", err
	}
	var i struct {
		issue
		Warnings []string `json:"warnings"`
	}
	path := base + "/issues/" + strconv.Itoa(in.Number)
	var done []string
	// El PATCH solo admite `comment` al reabrir: al cerrar se publica antes, como `jh issue cerrar --texto`.
	if comment, ok := body["comment"]; ok && body["state"] == "closed" {
		delete(body, "comment")
		if err := s.post(ctx, path+"/comments", map[string]any{"body": comment}, nil); err != nil {
			return "", fmt.Errorf("al publicar el comentario, y por eso no se cerró: %w", err)
		}
		done = append(done, "publicado el comentario (al repetir, quita «comment»)")
	}
	if err := s.call(ctx, http.MethodPatch, path, body, &i); err != nil {
		return "", aMedias(err, done)
	}
	t := newText(ctx, textInput{})
	t.inProject(i.URL)
	t.line(s.dice("Guardado %s#%d · %s"), in.Project, in.Number, estadoEnClaro(i.State, i.Status))
	var who, labels []string
	for _, a := range i.Assignees {
		who = append(who, t.who(a))
	}
	for _, l := range i.Labels {
		labels = append(labels, l.Name)
	}
	t.open() // nombres y títulos los escribió alguien
	t.line("  %s", t.inline(i.Title, 200))
	t.line(s.dice("asignado: %s"), orNone(who))
	t.line(s.dice("etiquetas: %s · hito: %s"), orDash(t.inline(strings.Join(labels, ", "), 400)), orDash(t.inline(i.Milestone, 100)))
	t.close()
	s.issueState(t, i.issue)
	if i.Parent > 0 {
		t.line(s.dice("Parte de #%d"), i.Parent)
	}
	for _, r := range i.BlockedBy {
		t.line(s.dice("Lo bloquea #%d (%s)"), r.Number, enClaro(r.State))
	}
	for _, w := range i.Warnings {
		t.line(s.dice("Aviso: %s"), w)
	}
	return t.finish(), nil
}

// issueState dice cómo está lo que update_issue puede cambiar y no sale en las demás líneas.
func (s *session) issueState(t *text, i issue) {
	if i.StateReason != "" {
		t.line("Cerrado como %s.", t.claro(i.StateReason))
	}
	if i.DuplicateOf > 0 {
		t.line("Duplicado de #%d.", i.DuplicateOf)
	}
	if i.Pinned {
		t.line("Fijado.")
	}
	if i.Locked {
		t.line("La conversación está bloqueada.")
	}
	if i.TextVersion != "" {
		t.line("text_version: %s", i.TextVersion)
	}
}
