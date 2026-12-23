package api

// En qué tableros está un issue (docs/TABLEROS.md). Salen solo los tableros que quien pide puede leer; los ítems archivados,
// solo a quien puede cambiar el tablero.

import (
	"net/http"

	"jighub/internal/authz"
)

type issueBoardJSON struct {
	Board      int              `json:"board"`
	Title      string           `json:"title"`
	HiddenText bool             `json:"hidden_text,omitempty"`
	Closed     bool             `json:"closed"`
	ItemID     string           `json:"item_id"`
	Archived   bool             `json:"archived"`
	Fields     []issueFieldJSON `json:"fields"`
}

type issueFieldJSON struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type issueBoardList struct {
	Data []issueBoardJSON `json:"data"`
}

func (a *boardAPI) issueBoards(w http.ResponseWriter, r *http.Request, c caller) {
	org, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	if _, err := a.iss.Issues.Get(r.Context(), cp, n); err != nil {
		a.failIssue(w, err)
		return
	}
	list, err := a.Boards.IssueBoards(r.Context(), org.ID, cp.ID, n)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := issueBoardList{Data: []issueBoardJSON{}}
	edit := a.Access.CanEdit(r.Context(), c.actor, org.ID)
	for _, x := range list {
		if !a.Access.CanRead(r.Context(), c.actor, x.Board) || a.hiddenPublic(r.Context(), c, org, x.Board) || x.Archived && !edit {
			continue
		}
		j := issueBoardJSON{Board: x.Board.Number, Title: x.Board.Title, HiddenText: hiddenLines(x.Board.Title), Closed: x.Board.Closed(),
			ItemID: x.ItemID.String(), Archived: x.Archived, Fields: []issueFieldJSON{}}
		for _, v := range x.Values {
			j.Fields = append(j.Fields, issueFieldJSON{Name: v.Field, Value: v.Value})
		}
		out.Data = append(out.Data, j)
	}
	ok(w, out)
}

func init() {
	docs["GET "+projectGroup+"/issues/{number}/boards"] = opDoc{Tag: tBoards, Summary: "Tableros en los que está un issue", Public: true, Perm: authz.ProjectRead, Resp: issueBoardList{},
		Desc: "Solo los tableros que puedes leer, con el valor de cada campo y el `item_id` para cambiarlo. Los ítems archivados salen solo a quien puede cambiar el tablero."}
}
