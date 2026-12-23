package api

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issuefile"
)

// La historia de un issue: GET …/issues/{number}/history. Es la línea de tiempo de la página sin los comentarios, que van
// en el `thread` del issue.

type issueEventJSON struct {
	ID    int64        `json:"id"`
	Event string       `json:"event"` // closed, reopened, renamed, assigned, labeled, moved…
	Actor assigneeJSON `json:"actor"`
	At    time.Time    `json:"at"`
	// Data depende de event. `hidden`: nombraba algo de un proyecto que no puedes leer, y eso no va.
	Data map[string]any `json:"data"`
}

// historyKeys son las claves de datos que salen además de las que viajan al exportar (issuefile.EventKeys): las de
// eventos que no viajan y las marcas de otro proyecto. Una clave que no está en ninguna de las dos no sale.
var historyKeys = map[string][]string{
	"closed":            {"discussion"},
	"estimated":         {"from", "to"},
	"typed":             {"from", "to"},
	"to_discussion":     {"discussion"},
	"conversion_undone": {"discussion"},
}

var historyMarks = []string{"hidden", "project", "transfer"}

func historyData(kind string, all map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range slices.Concat(issuefile.EventKeys[kind], historyKeys[kind], historyMarks) {
		if v, has := all[k]; has {
			out[k] = v
		}
	}
	return out
}

func init() {
	docs["GET "+projectGroup+"/issues/{number}/history"] = opDoc{Tag: tIssues, Summary: "Historia de un issue", Public: true, Perm: authz.ProjectRead, List: true,
		Resp: issueEventJSON{}, Query: paged(),
		Desc: "Qué se le hizo, quién y cuándo (estado, título, etiquetas, asignados, hito, relaciones, transferencias…), de lo más viejo a lo más nuevo. Sin los comentarios. Sale lo mismo que ve quien llama en la página del issue."}
}

func (a *API) issueHistory(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var after int64
	if cursor != "" {
		v, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || v < 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		after = v
	}
	var viewer conv.Viewer
	if !c.actor.IsAnonymous() {
		role, err := a.d.Authz.HasRole(r.Context(), c.actor, authz.ProjectRes(p))
		viewer = conv.Viewer{UserID: &c.actor.ID, HasRole: err == nil && role}
	}
	entries, next, err := a.iss.Issues.History(r.Context(), cp, n, viewer, after, limit)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	page := Page[issueEventJSON]{Data: []issueEventJSON{}}
	for _, e := range entries {
		if ev := e.Event; ev != nil {
			page.Data = append(page.Data, issueEventJSON{ID: ev.ID, Event: ev.Kind, Actor: assigneeJSON{Handle: ev.Actor.Name, Kind: kindOf(ev.Actor.Kind)}, At: ev.At, Data: historyData(ev.Kind, ev.Data)})
		}
	}
	if next > 0 {
		s := encodeCursor(strconv.FormatInt(next, 10))
		page.NextCursor = &s
	}
	ok(w, page)
}
