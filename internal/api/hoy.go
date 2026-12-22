package api

// GET /api/v1/user/today: el resumen del día de la persona del token (internal/hoy, docs/diseno/RESUMEN-DEL-DIA.md). Solo
// cuenta proyectos que el token alcanza. No hay ruta para encender el correo: eso es de la página, como el resto de ajustes
// de avisos.

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/hoy"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func (a *API) registerToday() {
	a.handle("GET /api/v1/user/today", a.need(a.today))
}

type todayAgentJSON struct {
	Agent    string   `json:"agent"`
	Changes  int      `json:"changes"`
	Reverted int      `json:"reverted"`
	Projects []string `json:"projects"`
}

type todayRevertJSON struct {
	Project    string    `json:"project"`
	Tx         int64     `json:"tx"`
	RevertedTx int64     `json:"reverted_tx"`
	Agent      string    `json:"agent"`
	At         time.Time `json:"at"`
}

type todayQuestionJSON struct {
	ID       string    `json:"id"`
	Project  string    `json:"project"`
	Agent    string    `json:"agent"`
	Question string    `json:"question"`
	Blocked  bool      `json:"blocked"`
	AskedAt  time.Time `json:"asked_at"`
}

type todayProposalJSON struct {
	Project   string    `json:"project"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Author    string    `json:"author"`
	UpdatedAt time.Time `json:"updated_at"`
}

type todayPendingJSON struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type todayJSON struct {
	Since         time.Time           `json:"since"`
	Until         time.Time           `json:"until"`
	Changes       int                 `json:"changes"`
	Agents        []todayAgentJSON    `json:"agents"`
	Reverts       []todayRevertJSON   `json:"reverts"`
	Questions     []todayQuestionJSON `json:"questions"`
	Proposals     []todayProposalJSON `json:"proposals"`
	Pending       []todayPendingJSON  `json:"pending"`
	Truncated     bool                `json:"truncated"`
	MoreQuestions bool                `json:"more_questions"`
	MoreProposals bool                `json:"more_proposals"`
	EmailEnabled  bool                `json:"email_enabled"`
}

func (a *API) today(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	broken := func(err error) {
		slog.ErrorContext(ctx, "api: resumen del día", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar el resumen.")
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		broken(err)
		return
	}
	if u.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "El resumen del día es de una persona.")
		return
	}
	projects, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		broken(err)
		return
	}
	readers := notify.NewReader(a.d.Q)
	s, err := hoy.Load(ctx, a.d.Q, u.ID, hoy.Access{
		Projects: projects,
		Member:   func(p store.Project) bool { return a.member(ctx, c, p) },
		Shows: func(kind string, project *uuid.UUID) bool {
			return readers.ShowsToToken(ctx, c.actor, kind, project, nil)
		},
	}, time.Now())
	if err != nil {
		broken(err)
		return
	}
	out := todayJSON{Since: s.Since, Until: s.Until, Changes: s.Changes, Truncated: s.Truncated, MoreQuestions: s.MoreQuestions, MoreProposals: s.MoreProposals,
		Agents: []todayAgentJSON{}, Reverts: []todayRevertJSON{}, Questions: []todayQuestionJSON{}, Proposals: []todayProposalJSON{}, Pending: []todayPendingJSON{}}
	if prefs, err := a.d.Q.GetPrefs(ctx, u.ID); err == nil {
		out.EmailEnabled = prefs.DailySummary
	}
	for _, x := range s.Agents {
		out.Agents = append(out.Agents, todayAgentJSON{Agent: x.Name, Changes: x.Changes, Reverted: x.Reverted, Projects: x.Projects})
	}
	for _, x := range s.Reverts {
		out.Reverts = append(out.Reverts, todayRevertJSON{Project: x.Project, Tx: x.Tx, RevertedTx: x.OfTx, Agent: x.Agent, At: x.At})
	}
	for _, x := range s.Questions {
		out.Questions = append(out.Questions, todayQuestionJSON{ID: x.ID.String(), Project: x.Project, Agent: x.Agent, Question: x.Text, Blocked: x.Blocked, AskedAt: x.At})
	}
	for _, x := range s.Proposals {
		out.Proposals = append(out.Proposals, todayProposalJSON{Project: x.Project, Number: x.Number, Title: x.Title, Author: x.Author, UpdatedAt: x.At})
	}
	for _, x := range s.Pending {
		out.Pending = append(out.Pending, todayPendingJSON{Kind: x.Kind, Count: x.Count})
	}
	ok(w, out)
}
