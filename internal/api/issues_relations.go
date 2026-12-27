package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Sub-issues y dependencias en la API de issues (docs/ISSUES.md, «Sub-issues y dependencias»). Todo lo de aquí es del mismo
// proyecto; lo de otros proyectos, en issues_cross.go.
//
//	GET   .../issues            cada issue trae parent (número, 0 = sin padre), sub_issues_total, sub_issues_closed y blocked
//	GET   .../issues/{n}        además sub_issues, blocked_by y blocking: [{number, title, state, state_reason}]
//	PATCH .../issues/{n}        parent (número; 0 lo quita), sub_issues, blocked_by, blocking (listas de números que reemplazan
//	                            a las actuales) y add_blocked_by, remove_blocked_by (ponen y quitan). Piden project.land. Cerrar un
//	                            padre con sub-issues abiertos responde `warnings`. sub_issues_order ordena los hijos.
//	GET   .../issue-map         las dependencias abiertas por pasos, del proyecto o de un hito (?milestone=)
//	GET   .../issues/{n}/sub-issues  el árbol entero, en preorden: cada uno con parent, depth y el avance de lo que le cuelga

type refJSON struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	State       string `json:"state"`
	StateReason string `json:"state_reason,omitempty"`
	HiddenText  bool   `json:"hidden_text,omitempty"` // el título lleva algo que la web no enseña
}

func refsView(rs []issues.Ref) *[]refJSON {
	out := make([]refJSON, 0, len(rs))
	for _, r := range rs {
		out = append(out, refJSON{Number: r.Number, Title: r.Title, HiddenText: hiddenLines(r.Title), State: r.State, StateReason: r.CloseReason})
	}
	return &out
}

// relationsInto completa la ficha con las listas de relaciones.
func (a *API) relationsInto(ctx context.Context, cp conv.Project, n int, j *issueJSON) error {
	rel, err := a.iss.Issues.Relations(ctx, cp, n)
	if err != nil {
		return err
	}
	j.SubIssues, j.BlockedBy, j.Blocking = refsView(rel.Children), refsView(rel.BlockedBy), refsView(rel.Blocking)
	j.Duplicates = refsView(rel.Duplicates)
	return a.crossInto(ctx, cp, n, j)
}

type subNodeJSON struct {
	refJSON
	Project         string `json:"project,omitempty"`        // slug, si es de otro proyecto de la organización
	Parent          int    `json:"parent"`                   // número de su padre
	ParentProject   string `json:"parent_project,omitempty"` // slug del proyecto del padre, si no es el del issue pedido
	Depth           int    `json:"depth"`
	SubIssuesTotal  int    `json:"sub_issues_total"` // a cualquier nivel por debajo
	SubIssuesClosed int    `json:"sub_issues_closed"`
}

type subTreeJSON struct {
	Total     int           `json:"total"`
	Closed    int           `json:"closed"`
	Truncated bool          `json:"truncated,omitempty"` // hay más y las cuentas se quedan cortas
	SubIssues []subNodeJSON `json:"sub_issues"`
}

func (a *API) issueTree(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	tree, err := a.iss.Issues.Tree(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := subTreeJSON{Total: tree.Total, Closed: tree.Closed, Truncated: tree.More, SubIssues: []subNodeJSON{}}
	for _, x := range tree.Flat() {
		out.SubIssues = append(out.SubIssues, subNodeJSON{
			refJSON: refJSON{Number: x.Number, Title: x.Title, HiddenText: hiddenLines(x.Title), State: x.State, StateReason: x.CloseReason},
			Project: x.Project, Parent: x.Parent, ParentProject: x.ParentProject, Depth: x.Depth, SubIssuesTotal: x.Total, SubIssuesClosed: x.Closed,
		})
	}
	ok(w, out)
}

type mapNodeJSON struct {
	Project       string   `json:"project,omitempty"` // slug, si es de otro proyecto de la organización
	Number        int      `json:"number"`
	Title         string   `json:"title"`
	HiddenText    bool     `json:"hidden_text,omitempty"`
	Step          int      `json:"step"` // 1: se puede empezar ya
	InMilestone   bool     `json:"in_milestone,omitempty"`
	WaitsFor      []int    `json:"waits_for"`                 // números del proyecto del mapa
	WaitsForOther []string `json:"waits_for_other,omitempty"` // los de otros proyectos, como `otro#7`
	Unblocks      []int    `json:"unblocks"`
	UnblocksOther []string `json:"unblocks_other,omitempty"`
}

type issueMapJSON struct {
	Milestone string        `json:"milestone,omitempty"`
	Steps     int           `json:"steps"`
	Truncated bool          `json:"truncated,omitempty"`
	Issues    []mapNodeJSON `json:"issues"` // por paso, proyecto y número
}

func (a *API) issueMap(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	var milestone *uuid.UUID
	title := ""
	if t := strings.TrimSpace(r.URL.Query().Get("milestone")); t != "" {
		m, err := a.milestoneByTitle(r.Context(), cp, t)
		if err != nil {
			a.failIssue(w, err)
			return
		}
		milestone, title = &m.ID, m.Title
	}
	dm, err := a.iss.Issues.DepMap(r.Context(), cp, milestone)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := issueMapJSON{Milestone: title, Steps: len(dm.Steps), Truncated: dm.More, Issues: []mapNodeJSON{}}
	for _, n := range dm.Nodes() {
		waits, otherWaits := splitRefs(n.WaitsFor)
		unblocks, otherUnblocks := splitRefs(n.Unblocks)
		out.Issues = append(out.Issues, mapNodeJSON{Project: n.Project, Number: n.Number, Title: n.Title, HiddenText: hiddenLines(n.Title), Step: n.Step,
			InMilestone: n.In, WaitsFor: waits, WaitsForOther: otherWaits, Unblocks: unblocks, UnblocksOther: otherUnblocks})
	}
	ok(w, out)
}

// splitRefs separa los números del proyecto del mapa de las referencias a otros.
func splitRefs(refs []issues.MapRef) (own []int, other []string) {
	own = []int{}
	for _, r := range refs {
		if r.Project == "" {
			own = append(own, r.Number)
		} else {
			other = append(other, r.String())
		}
	}
	return own, other
}

func (in issueIn) touchesRelations() bool {
	return in.SubIssuesOrder != nil || in.Parent != nil || in.SubIssues != nil || in.BlockedBy != nil || in.Blocking != nil || in.AddBlockedBy != nil || in.RemoveBlockedBy != nil
}

// checkRelations mira, antes de que el PATCH escriba nada, que las relaciones que pide entren.
func (a *API) checkRelations(w http.ResponseWriter, ctx context.Context, cp conv.Project, n int, in issueIn) bool {
	svc := a.iss.Issues
	rel, err := svc.Relations(ctx, cp, n)
	check := func(e error) {
		// El issue n ya existe: el que no aparece es uno de los que pide, y eso es un dato mal puesto, no una página que falta.
		if errors.Is(e, issues.ErrNotFound) {
			e = issues.ErrRelation
		}
		if err == nil {
			err = e
		}
	}
	numbers := func(refs []issues.Ref) map[int]bool {
		m := map[int]bool{}
		for _, r := range refs {
			m[r.Number] = true
		}
		return m
	}
	list := func(p *[]int) []int {
		if p == nil {
			return nil
		}
		return *p
	}
	if err == nil && in.Parent != nil && *in.Parent > 0 && (rel.Parent == nil || rel.Parent.Number != *in.Parent) {
		check(svc.CheckParent(ctx, cp, n, *in.Parent))
	}
	kids, blockers, blocked := numbers(rel.Children), numbers(rel.BlockedBy), numbers(rel.Blocking)
	for _, x := range list(in.SubIssues) {
		if err == nil && !kids[x] {
			check(svc.CheckParent(ctx, cp, x, n))
		}
	}
	by := toSet(append(append([]int{}, list(in.BlockedBy)...), list(in.AddBlockedBy)...))
	for x := range by {
		if err == nil && !blockers[x] {
			check(svc.CheckBlock(ctx, cp, n, x))
		}
	}
	for _, x := range list(in.Blocking) {
		if by[x] {
			check(issues.ErrBlockCycle)
		}
		if err == nil && !blocked[x] {
			check(svc.CheckBlock(ctx, cp, x, n))
		}
	}
	// Quitar un bloqueo que no está no cambia nada, pero el número tiene que ser el de otro issue.
	for _, x := range list(in.RemoveBlockedBy) {
		if err == nil && x == n {
			check(issues.ErrSelfRelation)
		} else if err == nil && !blockers[x] {
			_, e := svc.Get(ctx, cp, x)
			check(e)
		}
	}
	// El padre pedido no puede ser a la vez sub-issue: por separado las dos relaciones pasan.
	if in.Parent != nil && slices.Contains(list(in.SubIssues), *in.Parent) {
		check(issues.ErrParentCycle)
	}
	// Se ordenan los sub-issues que quedarán, sin repetir.
	if in.SubIssuesOrder != nil {
		left := kids
		if in.SubIssues != nil {
			left = toSet(*in.SubIssues)
		}
		for _, x := range *in.SubIssuesOrder {
			if !left[x] {
				check(issues.ErrOrder)
			}
			delete(left, x)
		}
	}
	if err != nil {
		a.failIssue(w, err)
		return false
	}
	return true
}

// patchRelations aplica los campos de relaciones de un PATCH; false si ya respondió con un error.
func (a *API) patchRelations(w http.ResponseWriter, ctx context.Context, cp conv.Project, n int, actor conv.Actor, in issueIn) bool {
	svc := a.iss.Issues
	fail := func(err error) bool {
		if err != nil {
			a.failIssue(w, err)
			return false
		}
		return true
	}
	rel, err := svc.Relations(ctx, cp, n)
	if !fail(err) {
		return false
	}
	if in.Parent != nil {
		switch {
		case *in.Parent <= 0:
			if !fail(svc.ClearParent(ctx, cp, n, actor)) {
				return false
			}
		case rel.Parent == nil || rel.Parent.Number != *in.Parent:
			if !fail(svc.SetParent(ctx, cp, n, actor, *in.Parent)) {
				return false
			}
		}
	}
	if in.SubIssues != nil {
		want := toSet(*in.SubIssues)
		for _, c := range rel.Children {
			if !want[c.Number] && !fail(svc.ClearParentOf(ctx, cp, n, actor, c.Number)) {
				return false
			}
		}
		for _, c := range *in.SubIssues {
			if !fail(svc.SetParent(ctx, cp, c, actor, n)) {
				return false
			}
		}
	}
	// Después de sub_issues: ordena los que quedan.
	if in.SubIssuesOrder != nil && !fail(svc.OrderChildren(ctx, cp, n, *in.SubIssuesOrder)) {
		return false
	}
	if in.BlockedBy != nil {
		want := toSet(*in.BlockedBy)
		for _, b := range rel.BlockedBy {
			if !want[b.Number] && !fail(svc.RemoveBlocker(ctx, cp, n, actor, b.Number)) {
				return false
			}
		}
		for _, b := range *in.BlockedBy {
			if !fail(svc.AddBlocker(ctx, cp, n, actor, b)) {
				return false
			}
		}
	}
	if in.Blocking != nil {
		want := toSet(*in.Blocking)
		for _, b := range rel.Blocking {
			if !want[b.Number] && !fail(svc.RemoveBlocking(ctx, cp, n, actor, b.Number)) {
				return false
			}
		}
		for _, b := range *in.Blocking {
			if !fail(svc.AddBlocking(ctx, cp, n, actor, b)) {
				return false
			}
		}
	}
	if in.RemoveBlockedBy != nil {
		for _, b := range *in.RemoveBlockedBy {
			if !fail(svc.RemoveBlocker(ctx, cp, n, actor, b)) {
				return false
			}
		}
	}
	if in.AddBlockedBy != nil {
		for _, b := range *in.AddBlockedBy {
			if !fail(svc.AddBlocker(ctx, cp, n, actor, b)) {
				return false
			}
		}
	}
	return true
}

func toSet(ns []int) map[int]bool {
	m := make(map[int]bool, len(ns))
	for _, n := range ns {
		m[n] = true
	}
	return m
}

// openChildrenWarning es el aviso al cerrar un padre con sub-issues abiertos (cierra igual).
func (a *API) openChildrenWarning(ctx context.Context, cp conv.Project, n int) string {
	rel, err := a.iss.Issues.Relations(ctx, cp, n)
	if err != nil {
		return ""
	}
	// Los de otros proyectos solo cuentan si quien cierra los puede leer.
	out, err := a.iss.Issues.Cross(ctx, cp, n)
	if err != nil {
		return ""
	}
	open := rel.OpenChildren() + out.OpenSubIssues()
	if open == 0 {
		return ""
	}
	return "tiene " + strconv.Itoa(open) + " sub-issues abiertos"
}
