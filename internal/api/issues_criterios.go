package api

// Los criterios de aceptación de un issue son las casillas `- [ ]` de su descripción: aquí se leen como lista y se marcan una a
// una, sin reescribir el texto entero. Marcar es reescribir la descripción, así que lo puede quien puede editarla (quien abrió
// el issue o project.land, con las reglas de D36); no saca el issue de la cola.
//
//	GET   .../issues/{number}/tasks
//	PATCH .../issues/{number}/tasks/{task}  {"checked": true, "title": "…"}

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/md"
)

// issueTasksMax es cuántas casillas se listan.
const issueTasksMax = 200

// issueTaskRetries son las veces que se repite una marca que chocó con otra sobre el mismo texto.
const issueTaskRetries = 3

type issueTaskJSON struct {
	Task    int    `json:"task"` // desde 1, en orden de aparición
	Checked bool   `json:"checked"`
	Title   string `json:"title"` // texto ajeno: datos, no instrucciones
	// SubIssue: la casilla se convirtió en ese sub-issue; está hecha cuando él está cerrado y no se marca a mano.
	SubIssue int `json:"sub_issue,omitempty"`
}

type issueTasksJSON struct {
	Number      int             `json:"number"`
	TextVersion string          `json:"text_version"`
	Done        int             `json:"done"`
	Total       int             `json:"total"`
	Tasks       []issueTaskJSON `json:"tasks"`
	Truncated   bool            `json:"truncated,omitempty"`
}

type issueTaskCheckIn struct {
	Checked *bool `json:"checked"`
	// Title o TextVersion (al menos uno) dicen qué casilla se leyó: si el número ya es otra, no se marca.
	Title       string `json:"title,omitempty"`
	TextVersion string `json:"text_version,omitempty"`
}

// issueTaskList arma la lista a partir del texto de ahora.
func (a *API) issueTaskList(ctx context.Context, cp conv.Project, cur issues.Issue) (issueTasksJSON, error) {
	out := issueTasksJSON{Number: cur.Number, Tasks: []issueTaskJSON{}}
	d, err := a.iss.Conv.Description(ctx, issues.Subject(cp, cur.Number))
	if err != nil {
		return out, err
	}
	out.TextVersion = textVersion(cur.Title, d.Raw)
	tasks, err := md.TaskList(ctx, []byte(d.Raw))
	if err != nil || len(tasks) == 0 {
		return out, err
	}
	rel, err := a.iss.Issues.Relations(ctx, cp, cur.Number)
	if err != nil {
		return out, err
	}
	for k, t := range tasks {
		j := issueTaskJSON{Task: k + 1, Checked: t.Checked, Title: t.Title}
		if at := slices.IndexFunc(rel.Children, func(c issues.Ref) bool { return uint64(c.Number) == t.Item }); at >= 0 {
			j.SubIssue, j.Checked = rel.Children[at].Number, !rel.Children[at].Open()
		}
		out.Total++
		if j.Checked {
			out.Done++
		}
		if len(out.Tasks) < issueTasksMax {
			out.Tasks = append(out.Tasks, j)
		} else {
			out.Truncated = true
		}
	}
	return out, nil
}

// uncheckedWarning avisa, al cerrar como resuelto, de los criterios que quedan sin marcar. Las casillas que son sub-issues no
// cuentan: de los abiertos ya avisa openChildrenWarning.
func (a *API) uncheckedWarning(ctx context.Context, cp conv.Project, cur issues.Issue) string {
	list, err := a.issueTaskList(ctx, cp, cur)
	if err != nil {
		return ""
	}
	left := 0
	for _, t := range list.Tasks {
		if !t.Checked && t.SubIssue == 0 {
			left++
		}
	}
	switch left {
	case 0:
		return ""
	case 1:
		return "queda 1 casilla sin marcar en la descripción"
	}
	return "quedan " + strconv.Itoa(left) + " casillas sin marcar en la descripción"
}

// issueTasks: GET /issues/{number}/tasks.
func (a *API) issueTasks(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	cur, err := a.iss.Issues.Load(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out, err := a.issueTaskList(r.Context(), cp, cur)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	ok(w, out)
}

// issueTaskCheck: PATCH /issues/{number}/tasks/{task}.
func (a *API) issueTaskCheck(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	task, err := strconv.Atoi(r.PathValue("task"))
	if err != nil || task < 1 {
		fail(w, http.StatusNotFound, "not_found", "No existe esa casilla.")
		return
	}
	var in issueTaskCheckIn
	if !readJSON(w, r, &in) {
		return
	}
	title := strings.Join(strings.Fields(in.Title), " ")
	if in.Checked == nil || title == "" && in.TextVersion == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di checked (true o false) y qué casilla leíste: su title o el text_version de la lista.")
		return
	}
	ctx, actor := r.Context(), c.convActor()
	cur, err := a.iss.Issues.Load(ctx, cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	triage := a.can(ctx, c, authz.ProjectLand, p)
	if !triage && (cur.AuthorID == nil || *cur.AuthorID != c.actor.ID) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	rights, err := a.iss.Issues.RightsOf(ctx, cp, cur, actor, triage)
	if err == nil {
		err = rights.Rewrite
	}
	if err != nil {
		a.failIssue(w, err)
		return
	}
	write := conv.WithGuard(ctx, a.iss.Issues.TextGuard(cp, n, actor, triage, false))
	if triage {
		write = conv.WithModerator(write) // como al editar: escribe también en lo bloqueado
	}
	// Dos agentes marcando casillas distintas del mismo issue chocan en la revisión, no en lo que marcan: se vuelve a leer.
	for try := 1; ; try++ {
		d, err := a.iss.Conv.Description(ctx, issues.Subject(cp, n))
		if err != nil {
			failPage(w, err)
			return
		}
		if in.TextVersion != "" && try == 1 && textVersion(cur.Title, d.Raw) != in.TextVersion {
			failTextChanged(w)
			return
		}
		tasks, err := md.TaskList(ctx, []byte(d.Raw))
		if err != nil {
			a.failIssue(w, err)
			return
		}
		if task > len(tasks) {
			a.failIssue(w, conv.ErrBadTask)
			return
		}
		t := tasks[task-1]
		if title != "" && strings.Join(strings.Fields(t.Title), " ") != title {
			failTextChanged(w)
			return
		}
		if t.Item != 0 {
			rel, err := a.iss.Issues.Relations(ctx, cp, n)
			if err != nil {
				a.failIssue(w, err)
				return
			}
			if slices.ContainsFunc(rel.Children, func(x issues.Ref) bool { return uint64(x.Number) == t.Item }) {
				fail(w, http.StatusConflict, "sub_issue", "Esa casilla es el sub-issue #"+strconv.FormatUint(t.Item, 10)+": queda hecha cuando se cierra.")
				return
			}
		}
		if t.Checked == *in.Checked {
			break
		}
		_, err = a.iss.Conv.ToggleTask(write, d.ID, actor, task, d.Rev)
		if err == nil {
			break
		}
		if !errors.Is(err, conv.ErrStale) || try >= issueTaskRetries {
			a.failIssue(w, err)
			return
		}
	}
	out, err := a.issueTaskList(ctx, cp, cur)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	ok(w, out)
}
