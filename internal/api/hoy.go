package api

// GET /api/v1/user/today: el resumen del día de la persona del token (internal/hoy, docs/diseno/RESUMEN-DEL-DIA.md). Solo
// cuenta proyectos que el token alcanza. GET …/today/email es la suscripción por correo (un agente lee la de quien responde por
// él); PUT la cambia, pide `user.notifications` y es solo de la persona.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/hoy"
	"jighub/internal/notify"
	"jighub/internal/porrevisar"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

func (a *API) registerToday() {
	a.handle("GET /api/v1/user/today", a.need(a.today))
	a.handle("GET /api/v1/user/red-projects", a.need(a.redProjects)) // proyectos_en_rojo.go
	a.handle("GET /api/v1/user/today/email", a.need(a.todayEmailGet))
	a.handle("PUT /api/v1/user/today/email", a.need(a.todayEmail))
}

// SetMail dice si esta instalación envía correo: sin él el resumen por correo no se enciende.
func (a *API) SetMail(on bool) { a.mailOn = on }

// todayEmailIn cambia la suscripción: lo que no va se queda como está.
type todayEmailIn struct {
	Frequency string    `json:"frequency,omitempty"` // nunca, dia o semana
	Hour      *int      `json:"hour,omitempty"`      // 0 a 23, en su zona
	Timezone  *string   `json:"timezone,omitempty"`  // IANA, como «America/Bogota»
	Projects  *[]string `json:"projects,omitempty"`  // «org/proyecto»; vacío: todos los suyos
}

type todayEmailJSON struct {
	Frequency string `json:"frequency"`
	Hour      int    `json:"hour"`
	Timezone  string `json:"timezone"`
	// AllProjects dice si eligió proyectos: con false, Projects son los elegidos que este token puede leer.
	AllProjects bool     `json:"all_projects"`
	Projects    []string `json:"projects"`
	Mail        bool     `json:"mail"` // la instalación envía correo
}

// todayEmailState es la suscripción de owner tal como la puede leer c.
func (a *API) todayEmailState(ctx context.Context, c caller, owner uuid.UUID) (todayEmailJSON, error) {
	every, sched, err := notify.DaySettings(ctx, a.d.Q, owner)
	out := todayEmailJSON{Frequency: every, Hour: sched.Hour, Timezone: sched.Zone, AllProjects: len(sched.Projects) == 0, Projects: []string{}, Mail: a.mailOn}
	if err != nil {
		return out, err
	}
	for _, id := range sched.Projects {
		p, err := a.d.Q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return out, err
		}
		if !a.can(ctx, c, authz.ProjectRead, p) {
			continue
		}
		org, err := a.d.Q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return out, err
		}
		out.Projects = append(out.Projects, org.Slug+"/"+p.Slug)
	}
	slices.Sort(out.Projects)
	return out, nil
}

// todayEmailProjects pasa los «org/proyecto» a sus ids; missing es el primero del que no es miembro, exista o no.
func (a *API) todayEmailProjects(ctx context.Context, c caller, names []string) (ids []uuid.UUID, missing string, err error) {
	for _, name := range names {
		orgSlug, slug, _ := strings.Cut(strings.TrimSpace(name), "/")
		org, err := a.d.Q.GetOrgBySlug(ctx, orgSlug)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, name, nil
		} else if err != nil {
			return nil, "", err
		}
		p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, name, nil
		} else if err != nil {
			return nil, "", err
		}
		if !a.member(ctx, c, p) {
			return nil, name, nil
		}
		if !slices.Contains(ids, p.ID) {
			ids = append(ids, p.ID)
		}
	}
	return ids, "", nil
}

func (a *API) todayEmailGet(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	broken := func(err error) {
		slog.ErrorContext(ctx, "api: correo del resumen", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer.")
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		broken(err)
		return
	}
	owner := u.ID
	if u.Kind == "agent" {
		if u.ResponsibleUserID == nil {
			fail(w, http.StatusNotFound, "not_found", "Este agente no tiene una persona que responda por él.")
			return
		}
		owner = *u.ResponsibleUserID
	}
	out, err := a.todayEmailState(ctx, c, owner)
	if err != nil {
		broken(err)
		return
	}
	ok(w, out)
}

func (a *API) todayEmail(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "La suscripción al resumen la cambia solo la persona.")
		return
	}
	var in todayEmailIn
	if !readJSON(w, r, &in) {
		return
	}
	invalid := func(msg string) { fail(w, http.StatusUnprocessableEntity, "invalid", msg) }
	broken := func(err error) {
		slog.ErrorContext(ctx, "api: correo del resumen", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar.")
	}
	reschedule := in.Hour != nil || in.Timezone != nil || in.Projects != nil
	switch in.Frequency {
	case "":
		if !reschedule {
			invalid("Manda `frequency`, `hour`, `timezone` o `projects`.")
			return
		}
	case notify.EveryNever:
	case notify.EveryDay, notify.EveryWeek:
		if !a.mailOn {
			fail(w, http.StatusConflict, "conflict", "Esta instalación no envía correo.")
			return
		}
	default:
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "frequency", []string{notify.EveryNever, notify.EveryDay, notify.EveryWeek})
		return
	}
	_, sched, err := notify.DaySettings(ctx, a.d.Q, c.actor.ID)
	if err != nil {
		broken(err)
		return
	}
	if in.Hour != nil {
		sched.Hour = *in.Hour
	}
	if in.Timezone != nil {
		sched.Zone = strings.TrimSpace(*in.Timezone)
	}
	if in.Projects != nil {
		if len(*in.Projects) > notify.DayMaxProjects {
			invalid("Se pueden elegir hasta " + strconv.Itoa(notify.DayMaxProjects) + " proyectos.")
			return
		}
		ids, missing, err := a.todayEmailProjects(ctx, c, *in.Projects)
		if err != nil {
			broken(err)
			return
		}
		if missing != "" {
			invalid("No eres miembro de ningún proyecto «" + missing + "».")
			return
		}
		sched.Projects = ids
	}
	if reschedule {
		if err := sched.Check(); err != nil {
			invalid("`hour` y `timezone`: " + err.Error() + ".")
			return
		}
	}
	if err := a.allOrNothing(ctx, func(q store.Querier) error {
		if reschedule {
			if err := notify.SetDaySchedule(ctx, q, c.actor.ID, sched); err != nil {
				return err
			}
		}
		if in.Frequency == "" {
			return nil
		}
		_, err := notify.SetDayFrequency(ctx, q, c.actor.ID, in.Frequency)
		return err
	}); err != nil {
		broken(err)
		return
	}
	out, err := a.todayEmailState(ctx, c, c.actor.ID)
	if err != nil {
		broken(err)
		return
	}
	ok(w, out)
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
	URL        string    `json:"url"`
}

// todayTakenJSON es una tarea de la cola que uno de tus agentes tiene tomada ahora.
type todayTakenJSON struct {
	Agent     string     `json:"agent"`
	Project   string     `json:"project"`
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	URL       string     `json:"url"`
}

// Lo que admite `hours` y cuánto se mira de lo tomado.
const (
	todayMaxHours    = 168
	todayTakenAgents = 50
	todayTakenEach   = 20
)

type todayQuestionJSON struct {
	ID       string    `json:"id"`
	Project  string    `json:"project"`
	Agent    string    `json:"agent"`
	Question string    `json:"question"`
	Blocked  bool      `json:"blocked"`
	AskedAt  time.Time `json:"asked_at"`
	URL      string    `json:"url"` // donde la contesta una persona
	// IfNoAnswer va en las que siguieron sin respuesta: lo que anunció. No es una aprobación.
	IfNoAnswer string `json:"if_no_answer,omitempty"`
}

type todayProposalJSON struct {
	Project   string    `json:"project"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Author    string    `json:"author"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
}

type todayPendingJSON struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type todayAnnouncementJSON struct {
	Project     string    `json:"project"`
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	PublishedAt time.Time `json:"published_at"`
}

type todayReviewJSON struct {
	Project  string `json:"project"`
	Kind     string `json:"kind"`
	Number   int    `json:"number,omitempty"`
	Change   uint64 `json:"change,omitempty"`
	Approval string `json:"approval,omitempty"`
	Title    string `json:"title,omitempty"`
}

type todayJSON struct {
	Since          time.Time           `json:"since"`
	Until          time.Time           `json:"until"`
	Changes        int                 `json:"changes"`
	Agents         []todayAgentJSON    `json:"agents"`
	Reverts        []todayRevertJSON   `json:"reverts"`
	Questions      []todayQuestionJSON `json:"questions"`
	Proposals      []todayProposalJSON `json:"proposals"`
	Pending        []todayPendingJSON  `json:"pending"`
	ToReview       []todayReviewJSON   `json:"to_review"` // lo primero de la cola de /user/review-queue
	ToReviewTotal  int                 `json:"to_review_total"`
	Truncated      bool                `json:"truncated"`
	MoreQuestions  bool                `json:"more_questions"`
	MoreProposals  bool                `json:"more_proposals"`
	EmailFrequency string              `json:"email_frequency"` // nunca, dia o semana
	// Los anuncios de las organizaciones de las que pidió aviso, publicados en la ventana.
	Announcements     []todayAnnouncementJSON `json:"announcements"`
	MoreAnnouncements bool                    `json:"more_announcements"`
	// Las que vencieron y con las que su agente siguió, sin que nadie las haya mirado.
	ProceededQuestions []todayQuestionJSON `json:"proceeded_questions"`
	MoreProceeded      bool                `json:"more_proceeded"`
	// Las tareas que tus agentes tienen tomadas ahora, en proyectos de los que eres miembro.
	Taken []todayTakenJSON `json:"taken"`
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
		fail(w, http.StatusForbidden, "forbidden", "El resumen del día es de una persona. Lo tuyo: «jh avisos --no-leidos», «jh eventos» y «jh por-revisar» (en MCP, my_work, list_events y review_queue).")
		return
	}
	var window time.Duration // cero: las 24 horas de siempre
	if v := r.URL.Query().Get("hours"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > todayMaxHours {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`hours` es un número de 1 a "+strconv.Itoa(todayMaxHours)+".")
			return
		}
		window = time.Duration(n) * time.Hour
	}
	only := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("agent")), "@")
	// wanted dice si algo de name (un agente, o «agente/subagente») entra en lo pedido.
	wanted := func(name string) bool {
		name, _, _ = strings.Cut(name, "/")
		return only == "" || strings.EqualFold(name, only)
	}
	projects, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		broken(err)
		return
	}
	readers := notify.NewReader(a.d.Q)
	var queue func(context.Context) (porrevisar.Queue, error)
	if a.prop.Props != nil {
		queue = func(ctx context.Context) (porrevisar.Queue, error) {
			return porrevisar.Service{Q: a.d.Q, Props: a.prop.Props, Authz: a.d.Authz, JD: a.t.JD}.Queue(ctx, c.actor, projects)
		}
	}
	s, err := hoy.Load(ctx, a.d.Q, u.ID, hoy.Access{
		Queue:    queue,
		Projects: projects,
		Window:   window,
		Member:   func(p store.Project) bool { return a.member(ctx, c, p) },
		Shows: func(kind string, project *uuid.UUID) bool {
			return readers.ShowsToToken(ctx, c.actor, kind, project, nil)
		},
	}, time.Now())
	if err != nil {
		broken(err)
		return
	}
	out := todayJSON{Since: s.Since, Until: s.Until, Taken: []todayTakenJSON{}, Truncated: s.Truncated, MoreQuestions: s.MoreQuestions, MoreProposals: s.MoreProposals,
		EmailFrequency: notify.EveryNever,
		Agents:         []todayAgentJSON{}, Reverts: []todayRevertJSON{}, Questions: []todayQuestionJSON{}, Proposals: []todayProposalJSON{}, Pending: []todayPendingJSON{},
		ToReview: []todayReviewJSON{}, ToReviewTotal: s.ToReviewTotal,
		Announcements: []todayAnnouncementJSON{}, MoreAnnouncements: s.MoreAnnouncements,
		ProceededQuestions: []todayQuestionJSON{}, MoreProceeded: s.MoreProceeded}
	for _, x := range s.Announcements {
		out.Announcements = append(out.Announcements, todayAnnouncementJSON{Project: x.Project, Number: x.Number, Title: x.Title, PublishedAt: x.At})
	}
	switch prefs, err := a.d.Q.GetPrefs(ctx, u.ID); {
	case err == nil:
		out.EmailFrequency = notify.DayFrequency(prefs.DailySummary, prefs.SummaryWeekly)
	case !errors.Is(err, pgx.ErrNoRows): // sin fila es «nunca»
		broken(err)
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	for _, x := range s.Agents {
		if !wanted(x.Name) {
			continue
		}
		out.Changes += x.Changes
		out.Agents = append(out.Agents, todayAgentJSON{Agent: x.Name, Changes: x.Changes, Reverted: x.Reverted, Projects: x.Projects})
	}
	for _, x := range s.Reverts {
		if wanted(x.Agent) {
			out.Reverts = append(out.Reverts, todayRevertJSON{Project: x.Project, Tx: x.Tx, RevertedTx: x.OfTx, Agent: x.Agent, At: x.At,
				URL: base + "/" + x.Project + "/cambio/" + strconv.FormatInt(x.Tx, 10)})
		}
	}
	question := func(x hoy.Question) todayQuestionJSON {
		return todayQuestionJSON{ID: x.ID.String(), Project: x.Project, Agent: x.Agent, Question: x.Text, Blocked: x.Blocked, AskedAt: x.At,
			URL: strings.TrimRight(a.d.BaseURL, "/") + "/" + x.Project + "/preguntas#p-" + x.ID.String(), IfNoAnswer: x.IfNoAnswer}
	}
	for _, x := range s.Questions {
		if wanted(x.Agent) {
			out.Questions = append(out.Questions, question(x))
		}
	}
	for _, x := range s.Proceeded {
		if wanted(x.Agent) {
			out.ProceededQuestions = append(out.ProceededQuestions, question(x))
		}
	}
	for _, x := range s.Proposals {
		if wanted(x.Author) {
			out.Proposals = append(out.Proposals, todayProposalJSON{Project: x.Project, Number: x.Number, Title: x.Title, Author: x.Author, UpdatedAt: x.At,
				URL: base + "/" + x.Project + "/propuestas/" + strconv.Itoa(x.Number)})
		}
	}
	if out.Taken, err = a.todayTaken(ctx, c, u.ID, projects, wanted); err != nil {
		broken(err)
		return
	}
	for _, x := range s.ToReview {
		out.ToReview = append(out.ToReview, todayReviewJSON{Project: x.Project, Kind: x.Kind, Number: x.Number, Change: x.Tx, Approval: x.Approval, Title: x.Title})
	}
	for _, x := range s.Pending {
		out.Pending = append(out.Pending, todayPendingJSON{Kind: x.Kind, Count: x.Count})
	}
	ok(w, out)
}

// todayTaken son las tareas de la cola que los agentes de user tienen tomadas, en los proyectos de los que es miembro.
func (a *API) todayTaken(ctx context.Context, c caller, user uuid.UUID, visible []store.Project, wanted func(string) bool) ([]todayTakenJSON, error) {
	out := []todayTakenJSON{}
	agents, err := a.d.Q.ListAgentsOfUser(ctx, &user)
	if err != nil {
		return out, err
	}
	agents = slices.DeleteFunc(agents, func(u store.User) bool { return !wanted(u.Handle) })
	if len(agents) == 0 {
		return out, nil
	}
	byID := map[uuid.UUID]store.Project{}
	var ids []uuid.UUID
	for _, p := range visible {
		if !secciones.Off(p, secciones.Issues) && a.member(ctx, c, p) {
			byID[p.ID] = p
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	orgs := map[uuid.UUID]string{}
	for _, agent := range agents[:min(len(agents), todayTakenAgents)] {
		rows, err := a.d.Q.ResumeQueue(ctx, store.ResumeQueueParams{Projects: ids, Owner: user, Agent: agent.Handle, MaxRows: todayTakenEach})
		if err != nil {
			return out, err
		}
		for _, x := range rows {
			p := byID[x.ProjectID]
			slug, found := orgs[p.OrgID]
			if !found {
				org, err := a.d.Q.GetOrg(ctx, p.OrgID)
				if err != nil {
					return out, err
				}
				slug, orgs[p.OrgID] = org.Slug, org.Slug
			}
			name, n := slug+"/"+p.Slug, int(x.Number)
			out = append(out, todayTakenJSON{Agent: agent.Handle, Project: name, Number: n, Title: resumeLine(x.Title), ExpiresAt: resumeTime(x.ExpiresAt),
				URL: base + "/" + name + "/issues/" + strconv.Itoa(n)})
		}
	}
	return out, nil
}
