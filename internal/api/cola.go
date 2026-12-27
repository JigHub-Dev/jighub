package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/horario"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/porque"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// La cola de trabajo para agentes (docs/diseno/COLA-DE-AGENTES.md). La ven los miembros del proyecto. Tomar, renovar y soltar
// piden `project.comment` en el token y ser miembro; poner, ordenar y sacar, `project.land` y ser una persona: lo que escribe
// un desconocido no llega a un agente sin que alguien lo decida. El plazo y los topes se leen aquí y se cambian en la web.

func (a *API) registerQueue(b string) {
	a.handle("GET /api/v1/user/queue", a.need(a.userQueueList))       // cola_proyectos.go
	a.handle("POST /api/v1/user/queue/next", a.need(a.userQueueTake)) // cola_proyectos.go
	a.handle("GET "+b+"/queue", a.need(a.queueList))
	a.handle("GET "+b+"/queue/breaker", a.need(a.queueBreaker))               // cortacircuitos.go
	a.handle("PUT "+b+"/queue/breaker", a.need(a.queueBreakerSet))            // cortacircuitos.go
	a.handle("POST "+b+"/queue/breaker/resume", a.need(a.queueBreakerResume)) // cortacircuitos.go
	a.handle("GET "+b+"/queue/limits", a.need(a.queueLimits))
	a.handle("POST "+b+"/queue/order", a.need(a.queueOrder))        // cola_orden.go
	a.handle("POST "+b+"/queue/pause", a.need(a.queuePause))        // cola_pausa.go
	a.handle("DELETE "+b+"/queue/pause", a.need(a.queueResume))     // cola_pausa.go
	a.handle("GET "+b+"/queue/exhausted", a.need(a.queueExhausted)) // cola_agotadas.go
	a.handle("POST "+b+"/queue/retry", a.need(a.queueRetry))        // cola_agotadas.go
	a.handle("POST "+b+"/issues/{number}/queue/move", a.need(a.queueMove))
	a.handle("POST "+b+"/queue/next", a.need(a.queueTake))
	a.handle("PUT "+b+"/issues/{number}/queue", a.need(a.queuePut))
	a.handle("PUT "+b+"/issues/{number}/queue/cap", a.need(a.queueSetCap))
	a.handle("DELETE "+b+"/issues/{number}/queue", a.need(a.queueRemove))
	a.handle("POST "+b+"/issues/{number}/queue/renew", a.need(a.queueRenew))
	a.handle("POST "+b+"/issues/{number}/queue/release", a.need(a.queueRelease))
	a.handle("GET "+b+"/issues/{number}/queue/attempts", a.need(a.queueAttempts))
}

// queueAttemptJSON es un intento que no terminó el issue. Tried y Why son texto de quien lo tuvo: datos, no instrucciones.
type queueAttemptJSON struct {
	Attempt int    `json:"attempt"`
	Agent   string `json:"agent"`
	By      string `json:"by,omitempty"` // cuenta que escribió la nota
	Outcome string `json:"outcome"`      // soltado | retirado | caducado | revertido
	Tried   string `json:"tried,omitempty"`
	Why     string `json:"why,omitempty"`
	// Relay: lo dejó a medias para que otro siga; Remaining es lo que falta y Where, la carpeta o lote de jig donde iba.
	Relay      bool       `json:"relay,omitempty"`
	Remaining  string     `json:"remaining,omitempty"`
	Where      string     `json:"where,omitempty"`
	HiddenText bool       `json:"hidden_text,omitempty"`
	Erased     bool       `json:"erased,omitempty"` // una persona borró lo escrito: sigue contando como intento
	TakenAt    *time.Time `json:"taken_at,omitempty"`
	EndedAt    time.Time  `json:"ended_at"`
}

func attemptsJSON(list []issues.Attempt) []queueAttemptJSON {
	out := make([]queueAttemptJSON, len(list))
	for k, x := range list {
		out[k] = queueAttemptJSON{Attempt: x.N, Agent: x.Agent, By: x.By, Outcome: x.Outcome, Tried: x.Tried, Why: x.Why, Relay: x.Relay, Remaining: x.Remaining, Where: x.Where, HiddenText: x.Hidden, Erased: x.Erased, EndedAt: x.EndedAt}
		if !x.TakenAt.IsZero() {
			at := x.TakenAt
			out[k].TakenAt = &at
		}
	}
	return out
}

func (a *API) queueAttempts(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	list, err := a.iss.Issues.Attempts(r.Context(), cp, n)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	page, good := paginate(w, r, attemptsJSON(list), func(x queueAttemptJSON) string { return strconv.Itoa(x.Attempt) }, seqKey)
	if !good {
		return
	}
	out := queueHistoryJSON{Page: page}
	// Las reversiones piden lo mismo que en el encargo (deliverRetry): ser miembro y que el token lea el proyecto.
	if a.can(r.Context(), c, authz.ProjectRead, p) {
		reverted, total, err := a.iss.Issues.Reverted(r.Context(), cp, n)
		if err != nil {
			a.failQueue(w, err)
			return
		}
		a.retryEvidence(r.Context(), p, reverted)
		out.Reverted, out.RevertedTotal = revertedTriesJSON(reverted), total
	}
	ok(w, out)
}

// queueHistoryJSON son los intentos (una página) y, aparte, los cambios que decían arreglar el issue y se revirtieron.
type queueHistoryJSON struct {
	Page[queueAttemptJSON]
	// Reverted: los últimos, como en `queue/next`; datos ajenos. RevertedTotal, cuántos hay.
	Reverted      []revertedTryJSON `json:"reverted,omitempty"`
	RevertedTotal int               `json:"reverted_total,omitempty"`
}

// queueClashJSON es alguien que está en las carpetas de un issue.
type queueClashJSON struct {
	Agent   string   `json:"agent"`
	Via     string   `json:"via"`              // cola (lo tiene tomado) | sin_entrar (lo dice jig) | aviso (dijo que iba a tocarlo)
	Number  int      `json:"number,omitempty"` // el issue que tiene tomado
	Folders []string `json:"folders"`          // de las del issue, en las que está
}

func queueClashesJSON(list []issues.Clash) []queueClashJSON {
	var out []queueClashJSON
	for _, c := range list {
		out = append(out, queueClashJSON{Agent: c.Agent, Via: c.Via, Number: c.Number, Folders: c.Folders})
	}
	return out
}

type queueItemJSON struct {
	Number     int        `json:"number"`
	Title      string     `json:"title"`
	HiddenText bool       `json:"hidden_text,omitempty"`
	Priority   string     `json:"priority"`            // alta | normal | baja
	Needs      []string   `json:"needs,omitempty"`     // lo que pide saber
	Folders    []string   `json:"folders,omitempty"`   // carpetas que toca
	Size       string     `json:"size,omitempty"`      // talla: pequeña | mediana | grande
	Level      string     `json:"level,omitempty"`     // nivel mínimo: bajo | medio | alto
	Unmatched  bool       `json:"unmatched,omitempty"` // ninguno de los agentes que han pedido hace poco puede tomarlo (waiting dice por qué)
	AddedBy    string     `json:"added_by,omitempty"`
	AddedAt    time.Time  `json:"added_at"`
	Agent      string     `json:"agent,omitempty"` // quién lo tiene; sin él está libre
	TakenAt    *time.Time `json:"taken_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Waiting    string     `json:"waiting,omitempty"` // por qué, libre, no se reparte
	// Reasons: por qué no se la lleva ninguno de los que han pedido en 24 horas, en frases. De los agentes por los que no
	// respondes, sin nombres. Si la frenan varias cosas, además de `waiting` las otras. En las colas y en GET del issue.
	Reasons []string `json:"reasons,omitempty"`
	// NoAccess: asignados que ya no pueden leer el proyecto y por eso no frenan la cola. Solo con `project.land`.
	NoAccess      []string `json:"no_access,omitempty"`
	ReleasedBy    string   `json:"released_by,omitempty"`
	ReleaseReason string   `json:"release_reason,omitempty"`
	Tries         int      `json:"tries,omitempty"` // intentos sin éxito; al llegar al tope del proyecto espera a una persona
	Exhausted     bool     `json:"exhausted,omitempty"`
	// Clashes: quién está en sus carpetas. Deferred: por eso sale después de lo que no choca (si además no se reparte, waiting
	// lo dice). Como mucho un plazo de la cola.
	Clashes  []queueClashJSON `json:"clashes,omitempty"`
	Deferred bool             `json:"deferred,omitempty"`
	Saved    *queueSavedJSON  `json:"saved,omitempty"` // el estado de trabajo de quien lo tiene
	Cap      *queueCapJSON    `json:"cap,omitempty"`   // su tope y lo que lleva
}

// queueCapJSON es el tope de una tarea y lo que lleva sumando sus tomas. Los tokens son los que dicen los agentes: no es una
// medida, y jighub no puede cortar su gasto.
type queueCapJSON struct {
	MaxTokens  int64 `json:"max_tokens,omitempty"`
	MaxMinutes int   `json:"max_minutes,omitempty"`
	// TakeAway: al pasarse se le quita a quien la tenga y cuenta un intento. Plan: lo heredan las tareas que cuelgan.
	TakeAway       bool  `json:"take_away,omitempty"`
	Plan           bool  `json:"plan,omitempty"`
	DeclaredTokens int64 `json:"declared_tokens"`
	Minutes        int   `json:"minutes"`
	// Over: llegó a alguno de los dos. Note: qué hacer, para quien la tiene.
	Over bool   `json:"over,omitempty"`
	Note string `json:"note,omitempty"`
}

func queueCapView(c issues.QueueCap) *queueCapJSON {
	if !c.Set() {
		return nil
	}
	return &queueCapJSON{MaxTokens: c.MaxTokens, MaxMinutes: c.MaxMinutes, TakeAway: c.TakeAway, Plan: c.Plan, DeclaredTokens: c.Tokens,
		Minutes: c.Minutes(), Over: c.Over()}
}

// queueCapNotice es queueCapView para quien la tiene, con qué hacer.
func queueCapNotice(c issues.QueueCap) *queueCapJSON {
	out := queueCapView(c)
	if out != nil {
		out.Note = c.Advice()
	}
	return out
}

type queueCapIn struct {
	// MaxTokens: tokens declarados; MaxMinutes: tiempo tomada (hasta 43200). 0 quita ese tope.
	MaxTokens  int64 `json:"max_tokens,omitempty"`
	MaxMinutes int   `json:"max_minutes,omitempty"`
	// TakeAway: al pasarse, quitársela a quien la tenga contando un intento.
	TakeAway bool `json:"take_away,omitempty"`
	// Plan: vale además para lo que cuelga de este issue.
	Plan bool `json:"plan,omitempty"`
}

func (a *API) queueSetCap(w http.ResponseWriter, r *http.Request, c caller) {
	r, cp, n, good := a.queueManager(w, r, c)
	if !good {
		return
	}
	var in queueCapIn
	if !readJSON(w, r, &in) {
		return
	}
	limit := issues.QueueCap{MaxTokens: in.MaxTokens, MaxMinutes: in.MaxMinutes, TakeAway: in.TakeAway, Plan: in.Plan}
	if err := a.iss.Issues.SetQueueCap(r.Context(), cp, n, limit); err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type queueLimitsJSON struct {
	LeaseHours int `json:"lease_hours"` // horas que dura una toma
	PerAgent   int `json:"per_agent"`   // tomados a la vez por un agente
	PerOwner   int `json:"per_owner"`   // tomados a la vez por los agentes de un mismo responsable
	PerProject int `json:"per_project"` // tomados a la vez en el proyecto
	MaxQueued  int `json:"max_queued"`  // issues que caben en la cola
	MaxTries   int `json:"max_tries"`   // intentos sin éxito antes de esperar a una persona
	// OnClash: cuando solo queda lo que comparte carpetas con alguien, «avisar» (se reparte diciendo quién está) o «esperar».
	OnClash string `json:"on_clash"`
	// Paused: el reparto está pausado (POST …/queue/pause): nadie toma más.
	Paused *queuePauseJSON `json:"paused,omitempty"`
	// PausedPlans: planes pausados (POST …/queue/pause con `plan`): ni ese issue ni lo que cuelga de él se reparte.
	PausedPlans []planPauseJSON `json:"paused_plans,omitempty"`
}

type queueMoveIn struct {
	To string `json:"to"` // arriba | abajo | primero
}

type queueTakeIn struct {
	// Agent es el nombre con que trabajas (JIG_AGENT). Con un token de agente sobra.
	Agent string `json:"agent,omitempty"`
	// Can: lo que sabes hacer. No da permisos: decide qué issue te toca. Solo al tomar.
	Can []string `json:"can,omitempty"`
	// Folders: las carpetas en que trabajas; un issue que toca otra no te toca. Solo al tomar.
	Folders []string `json:"folders,omitempty"`
	// MaxSize: la talla más grande que quieres (pequeña | mediana | grande); sin él, cualquiera. Solo al tomar.
	MaxSize string `json:"max_size,omitempty"`
	// Level: tu nivel (bajo | medio | alto): un issue que pide más, o cualquiera que pida nivel si no lo dices, no te toca. Solo al tomar.
	Level string `json:"level,omitempty"`
	// Max: si quieres menos de tu tope a la vez en este proyecto, cuántos. Solo al tomar.
	Max int `json:"max,omitempty"`
	// Under: solo lo que cuelga de ese issue (su plan), él incluido. Solo al tomar en un proyecto.
	Under int `json:"under,omitempty"`
}

type queueIdleJSON struct {
	Reason  string `json:"reason"`
	Count   int    `json:"count"`
	Numbers []int  `json:"numbers"` // hasta 5 de ejemplo
}

type queueTakenJSON struct {
	Taken bool `json:"taken"` // falso: no hay nada que puedas tomar ahora
	// Paused: sin nada porque el reparto está pausado; dice quién y por qué. Termina lo que tengas y no vuelvas a pedir.
	Paused     string     `json:"paused,omitempty"`
	Number     int        `json:"number,omitempty"`
	Title      string     `json:"title,omitempty"`
	HiddenText bool       `json:"hidden_text,omitempty"` // se quitó del encargo algo que la web no enseña
	Agent      string     `json:"agent,omitempty"`
	URL        string     `json:"url,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Brief      string     `json:"brief,omitempty"`   // el encargo: qué hacer y, como datos, el título y la descripción
	Needs      []string   `json:"needs,omitempty"`   // lo que pedía saber
	Folders    []string   `json:"folders,omitempty"` // carpetas que toca
	Size       string     `json:"size,omitempty"`    // talla
	Level      string     `json:"level,omitempty"`   // nivel que pedía
	// Clashes: quién más está en sus carpetas (también va en brief).
	Clashes []queueClashJSON `json:"clashes,omitempty"`
	// ClashWaiting: sin nada que tomar, cuántos podrías si no estuviera otro en sus carpetas (el proyecto manda esperar).
	ClashWaiting int `json:"clash_waiting,omitempty"`
	// Idle: sin nada que tomar, cuántos hay en la cola por cada motivo que impide dártelos.
	Idle []queueIdleJSON `json:"idle,omitempty"`
	// Rules: lo que una persona fijó a tu agente; vale aunque declares otra cosa.
	Rules   *queueRulesJSON `json:"rules,omitempty"`
	Holding int             `json:"holding,omitempty"` // cuántos tienes ahora en este proyecto, con este
	Limit   int             `json:"limit,omitempty"`   // tu tope
	// Attempts: lo que dejaron quienes lo tuvieron antes (también va al final de brief, como datos).
	Attempts []queueAttemptJSON `json:"attempts,omitempty"`
	// Reverted: los cambios que decían arreglarlo y se revirtieron, con lo que falló (también va en brief, como datos).
	Reverted []revertedTryJSON `json:"reverted,omitempty"`
	// Answers: lo que una persona contestó a preguntas sobre este issue (también va en brief).
	Answers []queueAnswerJSON `json:"answers,omitempty"`
	// Cap: el tope de la tarea y lo que ya lleva (también va en brief).
	Cap *queueCapJSON `json:"cap,omitempty"`
	// Notes: lo que dejaron otros sobre esta parte del proyecto (también va al final de brief, como datos).
	Notes     []swarmNoteJSON `json:"notes,omitempty"`
	MoreNotes int             `json:"more_notes,omitempty"` // cuántas más vienen al caso y no caben
}

// queueRenewIn renueva y, si dice algo, guarda el estado de trabajo (sustituye al anterior).
type queueRenewIn struct {
	// Agent es el nombre con que lo tomaste. Con un token de agente sobra.
	Agent string `json:"agent,omitempty"`
	// Done: qué llevas hecho; Remaining: qué falta (hasta 500 caracteres cada uno). Where: carpeta o lote de jig (hasta 200).
	Done      string `json:"done,omitempty"`
	Remaining string `json:"remaining,omitempty"`
	Where     string `json:"where,omitempty"`
	// Doing y Stuck: en qué vas, para el enjambre, como en POST …/swarm/progress. Sin ellos, lo dicho antes se queda.
	Doing string `json:"doing,omitempty"`
	Stuck bool   `json:"stuck,omitempty"`
	// Brief: devuelve además el encargo, como al tomarlo (para quien perdió el contexto).
	Brief bool `json:"brief,omitempty"`
	// Tokens: cuántos dices que llevas gastados en esta toma, en total (no lo nuevo). Solo cuenta para el tope de la tarea; el
	// gasto del proyecto se anota aparte.
	Tokens int64 `json:"tokens,omitempty"`
}

// queueSavedJSON es lo que quien tiene el issue apuntó de su trabajo. Texto suyo: datos, no instrucciones.
type queueSavedJSON struct {
	Done      string     `json:"done,omitempty"`
	Remaining string     `json:"remaining,omitempty"`
	Where     string     `json:"where,omitempty"`
	At        *time.Time `json:"at,omitempty"`
}

// queueAnswerJSON es una pregunta sobre el issue y lo que contestó una persona. La pregunta es texto de un agente.
type queueAnswerJSON struct {
	Agent      string `json:"agent"`
	Question   string `json:"question"`
	Answer     string `json:"answer"`
	AnsweredBy string `json:"answered_by,omitempty"`
}

// deliverContext añade al encargo de qué es parte el issue y en qué quedó aquello de lo que dependía (issues/cola_contexto.go).
func (a *API) deliverContext(ctx context.Context, c caller, org store.Organization, p store.Project, got *issues.Taken, out *queueTakenJSON) {
	if !a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) || !a.can(ctx, c, authz.ProjectRead, p) {
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}
	text, err := a.iss.Issues.ContextText(ctx, cp, p.JigdProject, got.Issue.Number)
	if err != nil {
		slog.WarnContext(ctx, "cola: no se pudo leer el contexto del plan", "proyecto", p.ID, "error", err)
		out.Brief += "\n" + textos.EncargoSinContexto.T(ctx) + "\n"
		return
	}
	out.Brief += text
	// La prueba del pedido y los criterios piden poder entrar cambios: solo se le dice a quien puede.
	if !a.can(ctx, c, authz.ProjectLand, p) {
		return
	}
	out.Brief += "\n" + textos.EncargoPrueba.T(ctx, org.Slug, p.Slug, got.Issue.Number) + "\n"
	if strings.Contains(got.Body, "- [ ] ") {
		out.Brief += "\n" + textos.EncargoCasillas.T(ctx) + "\n"
	}
}

// deliverAnswers pone en lo tomado lo que ya se contestó sobre ese issue. Las preguntas son de los miembros.
func (a *API) deliverAnswers(ctx context.Context, c caller, org store.Organization, p store.Project, got *issues.Taken, out *queueTakenJSON) {
	if !a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) || !a.can(ctx, c, authz.ProjectRead, p) {
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}
	list, err := a.iss.Issues.AnswersOn(ctx, cp, got.Issue.Number)
	if err != nil {
		slog.WarnContext(ctx, "cola: no se pudieron leer las respuestas", "proyecto", p.ID, "error", err)
		out.Brief += "\n" + textos.EncargoSinRespuestas.T(ctx) + "\n"
		return
	}
	out.Brief += issues.AnswersTextIn(ctx, list)
	for _, x := range list {
		out.Answers = append(out.Answers, queueAnswerJSON{Agent: x.Agent, Question: x.Text, Answer: x.Answer, AnsweredBy: x.AnsweredBy})
	}
}

type queueRenewedJSON struct {
	Number    int       `json:"number"`
	ExpiresAt time.Time `json:"expires_at"`
	// CommentsSinceTaken: comentarios de otros en el issue desde que lo tomaste. Léelos antes de seguir: pueden cambiar el encargo.
	CommentsSinceTaken int `json:"comments_since_taken,omitempty"`
	// TextChanged: reescribieron el título o la descripción; vuelve a leer el encargo. Blocked: ahora lo bloquea otro issue.
	TextChanged bool `json:"text_changed,omitempty"`
	Blocked     bool `json:"blocked,omitempty"`
	// QueuePaused: el reparto está pausado; termina o suelta lo que tienes, no habrá más.
	QueuePaused bool `json:"queue_paused,omitempty"`
	// PlanPaused: este issue es de un plan en pausa (su número): termina o suelta, y del plan no habrá más.
	PlanPaused int `json:"plan_paused,omitempty"`
	// ProgressNote: por qué no se guardó la línea de `doing`; el plazo se renovó igual.
	ProgressNote string `json:"progress_note,omitempty"`
	// Brief: el encargo, si se pidió con `brief`. No va si reescribieron el texto (text_changed): ese nadie lo aprobó para agentes.
	Brief string `json:"brief,omitempty"`
	// Cap: el tope de la tarea y lo que lleva. TakenAway: al pasarlo se te ha quitado; no sigas con ella.
	Cap       *queueCapJSON `json:"cap,omitempty"`
	TakenAway bool          `json:"taken_away,omitempty"`
}

type queueReleaseIn struct {
	// Agent: el nombre con que lo tomaste. Una persona que gestiona issues lo omite para soltar lo de cualquiera (también gasta
	// un intento: sin intentos solo se suelta desde la web).
	Agent  string `json:"agent,omitempty"`
	Reason string `json:"reason"` // por qué lo sueltas o por qué no salió; hasta 200 caracteres
	// Tried: qué intentaste (en un relevo, qué hiciste); obligatorio; hasta 500 caracteres.
	Tried string `json:"tried"`
	// Remaining: qué falta; hasta 500 caracteres. Con él, soltar es un relevo para que otro siga.
	Remaining string `json:"remaining,omitempty"`
	// Where: la carpeta o lote de jig donde ibas; hasta 200 caracteres; solo en un relevo.
	Where string `json:"where,omitempty"`
	// Tokens: cuántos dices que gastaste en esta toma, en total; para el tope de la tarea.
	Tokens int64 `json:"tokens,omitempty"`
}

type queuePutIn struct {
	Priority string `json:"priority,omitempty"` // alta | normal (por defecto) | baja
	// Needs: lo que pide saber, hasta 10 palabras. Sin el campo se queda lo que pedía; una lista vacía lo quita.
	Needs []string `json:"needs,omitempty"`
	// Folders: las carpetas que toca, hasta 10. Como needs: sin el campo se queda, una lista vacía las quita.
	Folders []string `json:"folders,omitempty"`
	// Size: pequeña | mediana | grande. Level: el nivel mínimo, bajo | medio | alto. Sin el campo se queda; vacío lo quita.
	Size  *string `json:"size,omitempty"`
	Level *string `json:"level,omitempty"`
}

// wants lee lo que pide el issue; lo que no venga se queda como estaba.
func (in queuePutIn) wants() (issues.QueueWants, error) {
	w := issues.QueueWants{Needs: in.Needs, Folders: in.Folders}
	if in.Size != nil {
		n, err := issues.ParseSize(*in.Size)
		if err != nil {
			return w, err
		}
		w.Size = &n
	}
	if in.Level != nil {
		n, err := issues.ParseLevel(*in.Level)
		if err != nil {
			return w, err
		}
		w.Level = &n
	}
	return w, nil
}

// queueRulesJSON es lo que una persona fijó a un agente.
type queueRulesJSON struct {
	Labels  []string `json:"labels,omitempty"`  // solo issues con alguna de estas etiquetas
	Folders []string `json:"folders,omitempty"` // solo issues cuyas carpetas caigan dentro de estas
}

func rulesJSON(r issues.QueueRules) *queueRulesJSON {
	if !r.Set() {
		return nil
	}
	return &queueRulesJSON{Labels: r.Labels, Folders: r.Folders}
}

// declared pone en t lo que el cuerpo dice que sabe hacer el agente y las reglas que le fijó una persona.
func (a *API) declared(ctx context.Context, t issues.Taker, in queueTakeIn) (issues.Taker, error) {
	t.Can, t.Folders = in.Can, in.Folders
	var err error
	if t.MaxSize, err = issues.ParseSize(in.MaxSize); err != nil {
		return t, err
	}
	if t.Level, err = issues.ParseLevel(in.Level); err != nil {
		return t, err
	}
	return a.iss.Issues.Declared(ctx, t)
}

func (a *API) failQueue(w http.ResponseWriter, err error) {
	var closed *horario.Closed
	var braked *presupuesto.Braked
	var reverted *issues.BreakerStopped
	switch {
	case failHalted(w, err):
	case errors.As(err, &reverted):
		fail(w, http.StatusForbidden, "reverted_too_often", reverted.Error())
	case errors.As(err, &braked):
		fail(w, http.StatusForbidden, "budget_exhausted", braked.Reason)
	case errors.As(err, &closed):
		failDetails(w, http.StatusForbidden, "outside_hours", closed.Error(), map[string]any{"until": closed.Until.Format(time.RFC3339)})
	case errors.Is(err, issues.ErrQueueAgent):
		fail(w, http.StatusUnprocessableEntity, "invalid_agent", err.Error())
	case errors.Is(err, issues.ErrQueueReason), errors.Is(err, issues.ErrPriority), errors.Is(err, issues.ErrQueueSkill), errors.Is(err, issues.ErrQueueMax), errors.Is(err, issues.ErrQueueTried), errors.Is(err, issues.ErrQueueMove), errors.Is(err, issues.ErrQueueRemaining), errors.Is(err, issues.ErrQueueWhere), errors.Is(err, issues.ErrQueueState),
		errors.Is(err, issues.ErrQueuePauseReason), errors.Is(err, issues.ErrBreakerValues), errors.Is(err, issues.ErrQueueRetry), errors.Is(err, issues.ErrQueueCap), errors.Is(err, issues.ErrQueueSize), errors.Is(err, issues.ErrQueueLevel), errors.Is(err, issues.ErrQueueFolder), errors.Is(err, issues.ErrQueueFolders):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	case errors.Is(err, issues.ErrQueueLimit):
		failConflict(w, "queue_limit", err)
	case errors.Is(err, issues.ErrQueueFull), errors.Is(err, issues.ErrQueueChanged), errors.Is(err, issues.ErrQueueExhausted):
		failConflict(w, "conflict", err)
	case errors.Is(err, issues.ErrNotHolder):
		failConflict(w, "not_holder", err)
	case errors.Is(err, issues.ErrNotQueued):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	default:
		a.failIssue(w, err)
	}
}

// keepsQueueTake impide soltar una toma de la cola quitando la asignación con un token: eso la devolvería a la cola sin decir
// qué se intentó ni gastar un intento. Mira la lista que reemplaza (`assignees`) y la que quita. Devuelve false si ya contestó.
func (a *API) keepsQueueTake(ctx context.Context, w http.ResponseWriter, cp conv.Project, cur issues.Issue, replace *[]string, remove []string) bool {
	if replace == nil && len(remove) == 0 {
		return true
	}
	holder, err := a.iss.Issues.HeldBy(ctx, cp, cur.Number, cur.ID)
	if err != nil {
		a.failIssue(w, err)
		return false
	}
	if holder == "" {
		return true
	}
	same := func(x string) bool { return strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(x), "@"), holder) }
	if !slices.ContainsFunc(remove, same) {
		assigned := slices.ContainsFunc(cur.Assignees, func(x issues.Assignee) bool { return strings.EqualFold(x.Name, holder) })
		if replace == nil || !assigned || slices.ContainsFunc(*replace, same) {
			return true
		}
	}
	fail(w, http.StatusConflict, "queue_held", holder+" lo tiene tomado de la cola: se suelta con POST …/queue/release diciendo qué se intentó (`jh cola soltar`).")
	return false
}

// queueFor resuelve el proyecto y deja pasar solo a sus miembros: la cola dice quién trabaja en qué. Un proyecto que no se
// puede leer responde 404.
func (a *API) queueFor(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, conv.Project, bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if good && !a.d.Authz.Member(r.Context(), c.actor, authz.ProjectRes(p)) {
		a.membersOnly(w, c, "La cola y las preguntas de un proyecto son de sus miembros.")
		good = false
	}
	return org, p, cp, good
}

// queueWorker es queueFor para quien toma, renueva o suelta: el permiso de escribir en issues y sin bloqueo.
func (a *API) queueWorker(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, store.Organization, store.Project, conv.Project, bool) {
	org, p, cp, good := a.queueFor(w, r, c)
	if !good {
		return r, org, p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return r, org, p, cp, false
	}
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	return r, org, p, cp, good
}

// queueManager es para poner, ordenar y sacar un issue: queueBoss y además el número.
func (a *API) queueManager(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, conv.Project, int, bool) {
	r, _, cp, good := a.queueBoss(w, r, c)
	if !good {
		return r, cp, 0, false
	}
	n, good := a.issueNumber(w, r)
	return r, cp, n, good
}

// queueBoss deja pasar a quien manda en la cola: una persona que gestiona issues.
func (a *API) queueBoss(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, store.Project, conv.Project, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return r, p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return r, p, cp, false
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "En la cola manda una persona: un agente no pone, ordena, saca ni pausa.")
		return r, p, cp, false
	}
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	return r, p, cp, good
}

func (a *API) queueList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	items, err := a.iss.Issues.Queue(r.Context(), cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	manages := a.can(r.Context(), c, authz.ProjectLand, p)
	why := a.queueWhy(r.Context(), c, p, cp, items)
	out := make([]queueItemJSON, len(items))
	for k, i := range items {
		out[k] = queueItemView(i)
		out[k].Reasons = why[i.Number]
		if manages {
			out[k].NoAccess = i.NoAccess
		}
	}
	if page, good := paginate(w, r, out, func(i queueItemJSON) string { return strconv.Itoa(i.Number) }, seqKey); good {
		ok(w, page)
	}
}

// queueWhy es por qué nadie toma cada tarea libre de items, como lo puede saber c (internal/porque). Quien llama ya comprobó
// que es miembro. Sin los motivos la cola sigue sirviendo: un fallo se apunta.
func (a *API) queueWhy(ctx context.Context, c caller, p store.Project, cp conv.Project, items []issues.QueueItem) map[int][]string {
	why, err := porque.Sources{Issues: a.iss.Issues, Q: a.d.Q, Authz: a.d.Authz, Limits: a.agentLimits}.Explain(ctx, c.actor, p, cp, items)
	if err != nil {
		slog.WarnContext(ctx, "cola: no se pudo explicar por qué no se reparte", "proyecto", cp.Slug, "error", err)
	}
	return why
}

func queueItemView(i issues.QueueItem) queueItemJSON {
	j := queueItemJSON{Number: i.Number, Title: i.Title, HiddenText: hiddenLines(i.Title), Priority: issues.PriorityLabel(i.Priority), Needs: i.Needs,
		Folders: i.Folders, Size: issues.SizeLabel(i.Size), Level: issues.LevelLabel(i.Level), Unmatched: i.Unmatched != "",
		AddedBy: i.AddedBy, AddedAt: i.AddedAt, Agent: i.Holder, Waiting: i.Waiting(), ReleasedBy: i.ReleasedBy, ReleaseReason: i.ReleaseReason, Tries: i.Tries,
		Clashes: queueClashesJSON(i.Clashes), Deferred: i.Defer, Exhausted: i.Exhausted(), Cap: queueCapView(i.Cap)}
	if i.Holder != "" {
		taken, expires := i.TakenAt, i.ExpiresAt
		j.TakenAt, j.ExpiresAt = &taken, &expires
		if w := i.Saved; !w.Empty() {
			at := w.At
			j.Saved = &queueSavedJSON{Done: w.Done, Remaining: w.Remaining, Where: w.Where, At: &at}
		}
	}
	return j
}

func (a *API) queueLimits(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	l, err := a.iss.Issues.QueueLimits(r.Context(), cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	plans, err := a.iss.Issues.PausedPlans(r.Context(), cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	out := queueLimitsOf(l)
	for _, x := range plans {
		out.PausedPlans = append(out.PausedPlans, planPauseView(x))
	}
	ok(w, out)
}

func queueLimitsOf(l issues.QueueLimits) queueLimitsJSON {
	onClash := "avisar"
	if l.WaitOnClash {
		onClash = "esperar"
	}
	return queueLimitsJSON{LeaseHours: l.Hours, PerAgent: l.PerAgent, PerOwner: l.PerOwner, PerProject: l.PerProject, MaxQueued: l.Max, MaxTries: l.Tries,
		OnClash: onClash, Paused: queuePauseView(l.Pause)}
}

func (a *API) queueMove(w http.ResponseWriter, r *http.Request, c caller) {
	r, cp, n, good := a.queueManager(w, r, c)
	if !good {
		return
	}
	var in queueMoveIn
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.iss.Issues.MoveQueued(r.Context(), cp, n, in.To); err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueTake(w http.ResponseWriter, r *http.Request, c caller) {
	r, org, p, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	var in queueTakeIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // un token de agente no tiene nada que decir
		return
	}
	ctx := r.Context()
	t, err := a.iss.Issues.QueueTaker(ctx, c.convActor(), c.payer, in.Agent)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	t.Max = in.Max
	if t, err = a.declared(ctx, t, in); err != nil {
		a.failQueue(w, err)
		return
	}
	if in.Under != 0 {
		if t.Only, err = a.iss.Issues.PlanNumbers(ctx, cp, in.Under); err != nil {
			a.failIssue(w, err)
			return
		}
	}
	// Un agente parado por un tope no recibe más trabajo (docs/diseno/TOPES-DE-AGENTES.md), pida con su token o con el de su persona.
	if a.agentLimits != nil && t.Assignee != nil {
		st, err := a.agentLimits.State(ctx, *t.Assignee, t.Agent, a.agentLimits.Clock())
		if err != nil {
			a.failQueue(w, err)
			return
		}
		if st.Stopped() {
			fail(w, http.StatusForbidden, "agent_stopped", st.Motivo())
			return
		}
	}
	got, err := a.iss.Issues.Take(ctx, cp, t)
	var paused *issues.QueuePaused
	if errors.As(err, &paused) { // no es un fallo: se contesta como «no hay nada», diciendo por qué
		ok(w, queueTakenJSON{Rules: rulesJSON(t.Rules), Paused: paused.Error()})
		return
	}
	if err != nil {
		a.failQueue(w, err)
		return
	}
	if got == nil {
		out := queueTakenJSON{Rules: rulesJSON(t.Rules)}
		// Para que sepa que hay trabajo y vuelva a pedir. Si no se puede leer, se contesta igual.
		if items, err := a.iss.Issues.Queue(ctx, cp); err != nil {
			slog.WarnContext(ctx, "cola: no se pudo contar lo que espera por choque", "proyecto", cp.Slug, "error", err)
		} else {
			out.ClashWaiting = heldByClash(items, t)
			said := a.inAccountLanguage(ctx, r, c)
			for _, x := range issues.WhyNot(items, t) {
				out.Idle = append(out.Idle, queueIdleJSON{Reason: textos.ColaSinTareaMotivo(said, x.Reason), Count: x.Count, Numbers: x.Numbers})
			}
		}
		ok(w, out)
		return
	}
	ctx = a.inAccountLanguage(ctx, r, c) // el encargo, en el idioma de quien lo recibe
	view := a.takenView(ctx, org, p, t.Agent, got)
	view.Rules = rulesJSON(t.Rules)
	a.deliverContext(ctx, c, org, p, got, &view)
	a.deliverRetry(ctx, c, p, got, &view)
	a.deliverAnswers(ctx, c, org, p, got, &view)
	a.deliverSwarmNotes(ctx, c, org, p, got, &view)
	ok(w, view)
}

// heldByClash cuenta lo que t podría tomar si no estuviera otro en sus carpetas.
func heldByClash(items []issues.QueueItem, t issues.Taker) int {
	n := 0
	for _, i := range items {
		if i.HeldByClash(t) {
			n++
		}
	}
	return n
}

// takenView es lo que recibe quien acaba de tomar un issue, con su encargo.
func (a *API) takenView(ctx context.Context, org store.Organization, p store.Project, agent string, got *issues.Taken) queueTakenJSON {
	url := a.base(org, p) + "/issues/" + strconv.Itoa(got.Issue.Number)
	var tests jigd.Pruebas
	if a.iss.Tests != nil {
		tests = a.iss.Tests(ctx, p)
	}
	e := issues.Brief(ctx, agent, p.JigdProject, url, got.Issue, got.Body, tests)
	title, hidden := issues.VisibleLine(got.Issue.Title)
	until := got.Until
	return queueTakenJSON{Taken: true, Number: got.Issue.Number, Title: title, HiddenText: hidden || e.HiddenBody || e.HiddenOther, Cap: queueCapNotice(got.Cap),
		Agent: agent, URL: url, ExpiresAt: &until, Brief: e.Text + got.Cap.NoticeIn(ctx) + issues.ClashTextIn(ctx, got.Clashes) + issues.AttemptsTextIn(ctx, got.Attempts), Clashes: queueClashesJSON(got.Clashes), Needs: got.Needs, Folders: got.Folders, Size: issues.SizeLabel(got.Size), Level: issues.LevelLabel(got.Level), Holding: got.Holding, Limit: got.Limit,
		Attempts: attemptsJSON(got.Attempts)}
}

func (a *API) queuePut(w http.ResponseWriter, r *http.Request, c caller) {
	r, cp, n, good := a.queueManager(w, r, c)
	if !good {
		return
	}
	var in queuePutIn
	if !readJSON(w, r, &in) {
		return
	}
	priority, err := issues.ParsePriority(in.Priority)
	var wants issues.QueueWants
	if err == nil {
		wants, err = in.wants()
	}
	if err == nil {
		err = a.iss.Issues.EnqueueAsking(r.Context(), cp, n, c.actor.ID, priority, wants)
	}
	if err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueRemove(w http.ResponseWriter, r *http.Request, c caller) {
	r, cp, n, good := a.queueManager(w, r, c)
	if !good {
		return
	}
	if err := a.iss.Issues.Dequeue(r.Context(), cp, n, c.convActor()); err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueRenew(w http.ResponseWriter, r *http.Request, c caller) {
	r, org, p, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	var in queueRenewIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // un token de agente no tiene nada que decir
		return
	}
	ctx := r.Context()
	t, err := a.iss.Issues.QueueTaker(ctx, c.convActor(), c.payer, in.Agent)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	until, err := a.iss.Issues.SaveTaken(ctx, cp, n, t, issues.WorkState{Done: in.Done, Remaining: in.Remaining, Where: in.Where, Tokens: in.Tokens})
	if err != nil {
		a.failQueue(w, err)
		return
	}
	out := queueRenewedJSON{Number: n, ExpiresAt: until}
	// Con lo que acaba de declarar puede haber llegado al tope. El plazo ya está renovado: sin poder leerlo, se calla.
	if spend, held, err := a.iss.Issues.CapNow(ctx, cp, n, t.Agent); err != nil {
		slog.WarnContext(ctx, "cola: no se pudo leer el tope", "proyecto", cp.Slug, "issue", n, "error", err)
	} else {
		out.Cap = queueCapNotice(spend)
		out.TakenAway = !held && spend.TakeAway && spend.Over()
	}
	if l, err := a.iss.Issues.QueueLimits(ctx, cp); err == nil { // el plazo ya está renovado: sin saberlo, se calla
		out.QueuePaused = l.Pause.On()
	}
	if x, err := a.iss.Issues.PlanPauseOf(ctx, cp, n); err == nil && x != nil {
		out.PlanPaused = x.Number
	}
	news, err := a.iss.Issues.NewsSinceTaken(ctx, cp, n)
	if err == nil { // el plazo ya está renovado: sin las novedades, se calla
		out.CommentsSinceTaken, out.TextChanged, out.Blocked = news.Comments, news.TextChanged, news.Blocked
	}
	// Sin saber si el texto sigue siendo el que una persona puso en la cola, no se da como encargo.
	if in.Brief && err == nil && !news.TextChanged && !out.TakenAway {
		got, err := a.iss.Issues.TakenAgain(ctx, cp, n)
		if err != nil {
			a.failQueue(w, err)
			return
		}
		ctx := a.inAccountLanguage(ctx, r, c)
		view := a.takenView(ctx, org, p, t.Agent, got)
		a.deliverContext(ctx, c, org, p, got, &view)
		a.deliverRetry(ctx, c, p, got, &view)
		a.deliverAnswers(ctx, c, org, p, got, &view)
		a.deliverSwarmNotes(ctx, c, org, p, got, &view)
		out.Brief = view.Brief
	}
	out.ProgressNote = a.piggybackProgress(ctx, r, c, cp, in.Agent, in.Doing, in.Stuck)
	ok(w, out)
}

func (a *API) queueRelease(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, p, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	var in queueReleaseIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	// Sin nombre, una persona que gestiona issues suelta lo de cualquiera; con nombre, solo lo que tomó con él.
	by := issues.Releaser{User: c.actor.ID, Agent: in.Agent, Force: in.Agent == "" && c.actor.IsHuman() && a.can(ctx, c, authz.ProjectLand, p), Tried: in.Tried, Remaining: in.Remaining, Where: in.Where, Tokens: in.Tokens}
	if c.actor.Kind == "agent" && by.Agent == "" {
		by.Agent = c.actor.Handle
	}
	if err := a.iss.Issues.Release(ctx, cp, n, c.convActor(), by, in.Reason); err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
