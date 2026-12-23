package api

// Informes de estado de un tablero (docs/diseno/INFORMES-DE-TABLERO.md). Se leen con el tablero; los publica quien puede
// cambiarlo (org.project.create); borrar uno, que no se deshace, solo una persona.

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
)

type boardStatusIn struct {
	Status   string `json:"status"` // on_track | at_risk | off_track | complete | inactive
	Body     string `json:"body,omitempty"`
	StartsOn string `json:"starts_on,omitempty"` // AAAA-MM-DD
	TargetOn string `json:"target_on,omitempty"` // AAAA-MM-DD
}

type boardStatusJSON struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	Body       string    `json:"body"`
	StartsOn   *string   `json:"starts_on"`
	TargetOn   *string   `json:"target_on"`
	Author     string    `json:"author"`
	AuthorKind string    `json:"author_kind"`
	CreatedAt  time.Time `json:"created_at"`
	// URL es la página donde se ve; va al crearlo.
	URL string `json:"url,omitempty"`
}

type boardStatusList struct {
	Data []boardStatusJSON `json:"data"`
	// Truncated: hay informes anteriores a los que salen.
	Truncated bool `json:"truncated,omitempty"`
	// NextCursor va solo cuando truncated: con `cursor` se leen los anteriores.
	NextCursor *string `json:"next_cursor,omitempty"`
}

func boardStatusView(u boards.StatusUpdate) boardStatusJSON {
	day := func(t *time.Time) *string {
		if t == nil {
			return nil
		}
		s := t.Format(time.DateOnly)
		return &s
	}
	return boardStatusJSON{ID: u.ID.String(), Status: u.Status, Body: u.Body, StartsOn: day(u.StartsOn), TargetOn: day(u.TargetOn),
		Author: u.Author, AuthorKind: u.AuthorKind, CreatedAt: u.CreatedAt}
}

func (a *boardAPI) boardStatusList(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardOf(w, r, c)
	if !good {
		return
	}
	at, after, good := dateCursorOf(w, r)
	if !good {
		return
	}
	list, err := a.Boards.StatusUpdatesBefore(r.Context(), b, boards.MaxStatusList+1, at, after)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := boardStatusList{Data: []boardStatusJSON{}, Truncated: len(list) > boards.MaxStatusList}
	list = list[:min(len(list), boards.MaxStatusList)]
	for _, u := range list {
		out.Data = append(out.Data, boardStatusView(u))
	}
	if out.Truncated {
		last := list[len(list)-1]
		next := dateCursor(last.CreatedAt, last.ID)
		out.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, out)
}

func (a *boardAPI) boardStatusPost(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in boardStatusIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	u, err := a.Boards.PostStatus(r.Context(), b, a.boardActor(c), boards.StatusInput{Status: in.Status, Body: in.Body, StartsOn: in.StartsOn, TargetOn: in.TargetOn})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := boardStatusView(u)
	out.URL = a.boardPageURL(r, b) + "/informes"
	created(w, out)
}

func (a *boardAPI) boardStatusDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Un informe publicado solo lo borra una persona. Si algo cambió, publica otro.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failBoard(w, boards.ErrUpdate)
		return
	}
	a.noContent(w, a.Boards.DeleteStatus(r.Context(), b, id))
}

func init() {
	const p = "/api/v1/orgs/{org}/boards/{number}/status-updates"
	docs["GET "+p] = opDoc{Tag: tBoards, Summary: "Informes de estado de un tablero", Public: true, Perm: authz.OrgRead, Resp: boardStatusList{}, Query: []Param{pCursor},
		Desc: "De 50 en 50, el más nuevo primero; si hay anteriores, `truncated` y `next_cursor`: con `cursor` se siguen. Los lee quien puede leer el tablero (sin token, los de un tablero público)."}
	docs["POST "+p] = opDoc{Tag: tBoards, Summary: "Publicar un informe de estado", Perm: authz.OrgProjectCreate, Body: boardStatusIn{}, Resp: boardStatusJSON{}, Status: 201,
		Desc: "`status`: `on_track`, `at_risk`, `off_track`, `complete` o `inactive`; `body` hasta 4000 caracteres; `starts_on` y `target_on` opcionales. No se editan: se publica otro. Un tablero cerrado no cambia."}
	docs["DELETE "+p+"/{id}"] = opDoc{Tag: tBoards, Summary: "Borrar un informe de estado", Perm: authz.OrgProjectCreate, NoContent: true,
		Desc: "Solo una persona: con un token de agente, 403."}
}
