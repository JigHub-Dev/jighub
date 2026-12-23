package api

// Lo oculto o retirado de la cuenta propia y los reportes que puso, para leerlos sin navegador: un agente sabe así por qué no se
// ve algo que escribió. Apelar y resolver apelaciones son de personas y van por la web (/moderacion/retiradas).

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
)

const (
	takedownsRoute  = "GET /api/v1/user/takedowns"
	ownReportsRoute = "GET /api/v1/user/reports"
)

type takedownJSON struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Target     string    `json:"target"`
	Project    string    `json:"project,omitempty"`
	Subject    string    `json:"subject,omitempty"`
	Discussion int32     `json:"discussion,omitempty"`
	Reason     string    `json:"reason"`
	State      string    `json:"state"` // hidden | appealed | upheld | restored
	CreatedAt  time.Time `json:"created_at"`
	Appeal     string    `json:"appeal,omitempty"`
	Response   string    `json:"response,omitempty"`
	URL        string    `json:"url"`
}

type ownReportJSON struct {
	Kind      string    `json:"kind"`
	URL       string    `json:"url,omitempty"`
	Reason    string    `json:"reason"`
	State     string    `json:"state"` // open | actioned | dismissed
	CreatedAt time.Time `json:"created_at"`
}

func (a *API) registerTakedowns() {
	a.handle(takedownsRoute, a.need(a.takedownsMine))
	a.handle(ownReportsRoute, a.need(a.reportsMine))
}

func init() {
	docs[takedownsRoute] = opDoc{Tag: tCommunity, Summary: "Lo tuyo oculto o retirado, con el motivo", Perm: authz.UserRead, Resp: []takedownJSON{},
		Desc: "Lo que quien modera ocultó o retiró de tu cuenta o escribiste, sin el texto oculto y sin decir quién reportó. `state` es `hidden`, `appealed`, `upheld` (se mantiene tras apelar) o `restored`. Apelar es de personas y se hace en la web."}
	docs[ownReportsRoute] = opDoc{Tag: tCommunity, Summary: "En qué quedó lo que reportaste", Perm: authz.UserRead, Resp: []ownReportJSON{},
		Desc: "Los reportes que puso la cuenta: `open` sin revisar, `actioned` se actuó, `dismissed` no se actuó. No lleva datos de la otra parte."}
}

func takedownReasonText(k string) string {
	if k == "" {
		return ""
	}
	if l := conv.ReasonLabel(k); l != "" {
		return l
	}
	return community.ReasonLabel(k)
}

func takedownState(t community.Takedown) string {
	switch {
	case t.RestoredAt != nil:
		return "restored"
	case t.Outcome == "mantenida":
		return "upheld"
	case t.AppealedAt != nil:
		return "appealed"
	}
	return "hidden"
}

func (a *API) takedownsMine(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	ctx := r.Context()
	list, err := com.TakedownsOf(ctx, u)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	// Lo de dentro de un proyecto, solo si esta credencial lo lee.
	readable := list[:0]
	for _, t := range list {
		if t.ProjectLevel() {
			p, err := a.d.Q.GetProjectByID(ctx, *t.ProjectID)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				a.failCommunity(w, err)
				return
			}
			if !a.can(ctx, c, authz.ProjectRead, p) {
				continue
			}
		}
		readable = append(readable, t)
	}
	ids := make([]uuid.UUID, len(readable))
	for i, t := range readable {
		ids[i] = t.ID
	}
	places, err := com.TakedownPlaces(ctx, ids)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]takedownJSON, 0, len(readable))
	for _, t := range readable {
		p := places[t.ID]
		j := takedownJSON{ID: t.ID.String(), Kind: t.Kind, Target: t.Ref, Discussion: p.Discussion, Reason: takedownReasonText(t.Reason),
			State: takedownState(t), CreatedAt: t.CreatedAt, Appeal: t.Appeal, URL: a.webURL("/moderacion/retiradas")}
		if t.Outcome != "" {
			j.Response = t.OutcomeNote
		}
		if p.Org != "" && p.Project != "" {
			j.Project = p.Org + "/" + p.Project
		}
		if p.SubjectKind != "" {
			j.Subject = p.SubjectKind + "/" + p.SubjectKey
		}
		out = append(out, j)
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

func (a *API) reportsMine(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	list, err := com.ReportsOf(r.Context(), u.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]ownReportJSON, 0, len(list))
	for _, x := range list {
		j := ownReportJSON{Kind: x.Kind, Reason: community.ReasonLabel(x.Reason), State: "open", CreatedAt: x.CreatedAt}
		if x.Href != "" {
			j.URL = a.webURL(x.Href)
		}
		switch x.State {
		case "resuelto":
			j.State = "actioned"
		case "descartado":
			j.State = "dismissed"
		}
		out = append(out, j)
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
