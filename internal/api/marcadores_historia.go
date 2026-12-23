package api

import (
	"net/http"
	"time"

	"jighub/internal/authz"
)

func init() {
	docs["GET "+projectGroup+"/markers/{name}/history"] = opDoc{Tag: tVers, Summary: "Historia de un marcador", Public: true, Perm: authz.ProjectRead, Resp: markerHistoryJSON{}, Query: []Param{pTrunk},
		Desc: "Cuándo se creó y cada movimiento (desde qué @N, quién y por qué), de lo más nuevo a lo más viejo, hasta 200 (`truncated` si hay más). Los marcadores del servidor salen sin historia."}
}

type markerEventJSON struct {
	Op     string    `json:"op"` // create | move | delete
	Tx     uint64    `json:"tx"`
	From   uint64    `json:"from,omitempty"`
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

type markerHistoryJSON struct {
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Tx        uint64            `json:"tx"`
	Events    []markerEventJSON `json:"events"`
	Truncated bool              `json:"truncated,omitempty"`
}

// markerHistory da la historia de un marcador, de la más nueva a la más vieja. La ve quien ve los marcadores.
func (a *API) markerHistory(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := trunkCtx(r)
	all, err := a.markers(ctx, p)
	if err != nil {
		a.failTrunk(w, err)
		return
	}
	name := r.PathValue("name")
	for _, m := range all {
		if m.Name != name {
			continue
		}
		out := markerHistoryJSON{Name: m.Name, Kind: m.Kind, Tx: m.Tx, Events: []markerEventJSON{}}
		if m.Kind != "server" { // los del servidor los mueve jig solo y no guardan historia
			events, more, err := a.rel.Trunks.MarkerHistory(ctx, p, name)
			if err != nil {
				a.failTrunk(w, err)
				return
			}
			for _, e := range events {
				v := markerEventJSON{Op: e.Op, Tx: e.Tx, From: e.From, By: e.By, Reason: e.Reason}
				if e.TimeMs > 0 {
					v.At = time.UnixMilli(e.TimeMs).UTC()
				}
				out.Events = append(out.Events, v)
			}
			out.Truncated = more
		}
		ok(w, out)
		return
	}
	fail(w, http.StatusNotFound, "not_found", "No hay ningún marcador con ese nombre.")
}
