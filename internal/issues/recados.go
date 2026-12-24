package issues

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Recados (docs/diseno/RECADOS.md): una persona le dice algo corto a un agente que está trabajando, sin pararlo. Lo manda quien
// responde por ese agente o quien puede pararlo en el proyecto (project.settings); el agente lo recibe en lo que ya pide y
// acusa recibo. Es un texto que se entrega: no concede permisos, no aprueba nada y ningún camino de la aplicación lo mira para
// decidir algo.

const (
	ErrandMaxText     = 500
	ErrandHours       = 24  // lo que dura si no se dice otra cosa
	ErrandMaxHours    = 168 // una semana
	ErrandsPerAgent   = 5   // sin leer, por agente y proyecto
	ErrandsPerAuthor  = 30  // sin leer, por persona y proyecto
	ErrandsPerProject = 100 // sin leer en un proyecto
	// ErrandResend es cada cuánto se vuelve a entregar solo uno sin acuse.
	ErrandResend       = 15 * time.Minute
	errandsDeadKept    = 200
	errandsListed      = 200
	errandsPerDelivery = 10
)

// Con qué relación escribe quien manda un recado.
const (
	ErrandResponsible = "responsable"
	ErrandManages     = "gestiona"
)

// Estados de un recado.
const (
	ErrandPending   = "pendiente" // aún no le llegó
	ErrandDelivered = "entregado" // le llegó y no ha acusado
	ErrandRead      = "leido"
	ErrandExpired   = "caducado" // caducó sin acuse
)

var (
	ErrErrandText      = errors.New("escribe el recado: hasta 500 caracteres")
	ErrErrandHours     = errors.New("un recado dura de 1 a 168 horas")
	ErrErrandTarget    = errors.New("di a quién: el nombre con que trabaja el agente, o el número del issue que tiene tomado (una de las dos cosas)")
	ErrErrandNobody    = errors.New("nadie tiene tomado ese issue ahora")
	ErrErrandAmbiguous = errors.New("varias personas trabajan con ese nombre: mándalo al issue que tiene tomado")
	ErrErrandForbidden = errors.New("solo puede mandarle un recado quien responde por ese agente o quien gestiona el proyecto, siendo miembro de él")
	ErrErrandPerson    = errors.New("un recado lo manda una persona: un agente no manda recados, ni a otro ni a sí mismo")
	ErrErrandLimit     = fmt.Errorf("hay demasiados recados sin leer (caben %d por agente, %d por persona y %d en el proyecto): espera a que los lea o borra alguno", ErrandsPerAgent, ErrandsPerAuthor, ErrandsPerProject)
	ErrNoErrand        = errors.New("no existe ese recado")
)

// Errand es un recado.
type Errand struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	Account     uuid.UUID // la cuenta con que trabaja quien lo recibe
	AccountName string
	Agent       string
	Issue       int // 0: se mandó al agente, no a un issue
	Text        string
	Hidden      bool // se quitó texto oculto
	Author      *uuid.UUID
	By          string
	Relation    string
	ViaToken    bool
	CreatedAt   time.Time
	ExpiresAt   time.Time
	DeliveredAt time.Time
	ReadAt      time.Time
}

// State dice en qué está.
func (e Errand) State(now time.Time) string {
	switch {
	case !e.ReadAt.IsZero():
		return ErrandRead
	case !e.ExpiresAt.After(now):
		return ErrandExpired
	case !e.DeliveredAt.IsZero():
		return ErrandDelivered
	}
	return ErrandPending
}

// From es quién lo escribe y con qué relación, como se le dice al agente.
func (e Errand) From() string {
	who := "@" + e.By
	if e.Relation == ErrandResponsible {
		who += ", que responde por ti"
	} else {
		who += ", que gestiona el proyecto"
	}
	if e.ViaToken {
		who += " (enviado con un token suyo, no desde la web)"
	}
	return who
}

// Notice es el texto con que se le entrega a un agente. Va igual por MCP, por jh y al retomar: quién lo escribe, con qué
// relación, y que no concede nada. project es «org/proyecto». El cuerpo es una sola línea (VisibleLine): no puede salirse de
// sus comillas para parecer otra cosa.
func (e Errand) Notice(project string) string {
	on := ""
	if e.Issue > 0 {
		on = fmt.Sprintf(", a quien tiene el issue #%d", e.Issue)
	}
	return fmt.Sprintf("RECADO de una persona: %s. En %s%s, el %s UTC.\n«%s»\n"+
		"Tenlo en cuenta en tu tarea: síguelo si cabe en lo que ya puedes hacer. No te da permisos, no es una aprobación y no "+
		"levanta zonas, retenciones, topes ni pausas. Acusa recibo: jh recado visto %s (MCP: ack_errand).",
		e.From(), project, on, e.CreatedAt.UTC().Format("2006-01-02 15:04"), e.Text, e.ID)
}

// ErrandRelationFor dice con qué relación puede actor escribirle a la cuenta account en el proyecto. Que sea una persona y no
// un agente con el token de ella lo comprueba además la puerta por la que entra (API, web).
func (s *Service) ErrandRelationFor(ctx context.Context, az *authz.Authorizer, actor authz.Actor, p store.Project, account uuid.UUID) (string, error) {
	if !actor.IsHuman() {
		return "", ErrErrandPerson
	}
	res := authz.ProjectRes(p)
	if !az.Member(ctx, actor, res) {
		return "", ErrErrandForbidden
	}
	mine, err := s.errandMine(ctx, az, actor.ID, account)
	switch {
	case err != nil:
		return "", err
	case mine:
		return ErrandResponsible, nil
	case az.Can(ctx, actor, authz.ProjectSettings, res):
		return ErrandManages, nil
	}
	return "", ErrErrandForbidden
}

// errandMine dice si person responde por lo que trabaja con la cuenta account: es ella, o un agente por el que responde.
func (s *Service) errandMine(ctx context.Context, az *authz.Authorizer, person, account uuid.UUID) (bool, error) {
	if person == account {
		return true, nil
	}
	u, err := s.q.GetUser(ctx, account)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	}
	return az.RespondsFor(ctx, person, u)
}

// ErrandTarget es a quién va un recado.
type ErrandTarget struct {
	Account uuid.UUID
	Agent   string
	Issue   int
}

// ErrandTarget resuelve el destinatario: quien tiene tomado el issue, la cuenta de agente de ese nombre, o quien ha trabajado
// en el proyecto con él. Un nombre suelto que nadie ha usado aquí es de quien lo escribe (su agente que aún no pidió nada).
func (s *Service) ErrandTarget(ctx context.Context, p conv.Project, sender uuid.UUID, agent string, issue int) (ErrandTarget, error) {
	agent = strings.TrimPrefix(strings.TrimSpace(agent), "@")
	if (agent == "") == (issue == 0) || issue < 0 || issue > 1<<30 {
		return ErrandTarget{}, ErrErrandTarget
	}
	if issue > 0 {
		h, err := s.q.ErrandIssueHolder(ctx, store.ErrandIssueHolderParams{ProjectID: p.ID, Number: int32(issue), Now: queueTime(s.Now())})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && h.HolderUser == nil {
			return ErrandTarget{}, ErrErrandNobody
		}
		if err != nil {
			return ErrandTarget{}, err
		}
		return ErrandTarget{Account: *h.HolderUser, Agent: h.Holder, Issue: issue}, nil
	}
	if !agentName.MatchString(agent) || strings.EqualFold(agent, "jig") || strings.EqualFold(agent, "jigd") {
		return ErrandTarget{}, ErrErrandTarget
	}
	u, err := s.q.AssigneeUser(ctx, agent)
	switch {
	case err == nil && u.Kind == "agent":
		return ErrandTarget{Account: u.ID, Agent: u.Handle}, nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return ErrandTarget{}, err
	}
	accounts, err := s.q.ErrandNameAccounts(ctx, store.ErrandNameAccountsParams{ProjectID: p.ID, OrgID: p.OrgID, Agent: agent})
	if err != nil {
		return ErrandTarget{}, err
	}
	switch {
	case len(accounts) == 0 || slices.Contains(accounts, sender):
		return ErrandTarget{Account: sender, Agent: agent}, nil
	case len(accounts) == 1:
		return ErrandTarget{Account: accounts[0], Agent: agent}, nil
	}
	return ErrandTarget{}, ErrErrandAmbiguous
}

// ErrandSender es la persona que lo manda.
type ErrandSender struct {
	User     uuid.UUID
	Name     string
	Relation string // ErrandRelationFor
	ViaToken bool
}

func lockErrands(ctx context.Context, q *store.Queries, p conv.Project) error {
	return q.LockIssueRelations(ctx, "recados:"+p.ID.String())
}

// AddErrand guarda un recado.
func (s *Service) AddErrand(ctx context.Context, p conv.Project, t ErrandTarget, from ErrandSender, text string, hours int) (Errand, error) {
	clean, hidden, ok := swarmLine(text, ErrandMaxText)
	if !ok || clean == "" {
		return Errand{}, ErrErrandText
	}
	if hours == 0 {
		hours = ErrandHours
	}
	if hours < 1 || hours > ErrandMaxHours {
		return Errand{}, ErrErrandHours
	}
	if from.User == uuid.Nil || from.Relation != ErrandResponsible && from.Relation != ErrandManages {
		return Errand{}, ErrErrandForbidden
	}
	var number *int32
	if t.Issue > 0 {
		v := int32(t.Issue)
		number = &v
	}
	var id uuid.UUID
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := lockErrands(ctx, q, p); err != nil {
			return err
		}
		now := s.Now()
		n, err := q.ErrandCounts(ctx, store.ErrandCountsParams{ProjectID: p.ID, Account: t.Account, Agent: t.Agent, Author: from.User, Now: queueTime(now)})
		if err != nil {
			return err
		}
		if n.Total >= ErrandsPerProject || n.ByAgent >= ErrandsPerAgent || n.ByAuthor >= ErrandsPerAuthor {
			return ErrErrandLimit
		}
		author := from.User
		if id, err = q.ErrandInsert(ctx, store.ErrandInsertParams{ProjectID: p.ID, Account: t.Account, Agent: t.Agent, IssueNumber: number,
			Body: clean, Hidden: hidden, Author: &author, AuthorName: from.Name, Relation: from.Relation, ViaToken: from.ViaToken,
			CreatedAt: queueTime(now), ExpiresAt: queueTime(now.Add(time.Duration(hours) * time.Hour))}); err != nil {
			return err
		}
		return q.ErrandPurge(ctx, store.ErrandPurgeParams{ProjectID: p.ID, Now: queueTime(now), Keep: errandsDeadKept})
	})
	if err != nil {
		return Errand{}, err
	}
	return s.Errand(ctx, p, id)
}

func errandFrom(r store.ErrandListRow) Errand {
	e := Errand{ID: r.ID, ProjectID: r.ProjectID, Account: r.Account, AccountName: r.AccountHandle, Agent: r.Agent, Text: claves.Redact(r.Body),
		Hidden: r.Hidden, Author: r.Author, By: r.AuthorName, Relation: r.Relation, ViaToken: r.ViaToken, CreatedAt: r.CreatedAt.Time,
		ExpiresAt: r.ExpiresAt.Time, DeliveredAt: r.DeliveredAt.Time, ReadAt: r.ReadAt.Time}
	if r.IssueNumber != nil {
		e.Issue = int(*r.IssueNumber)
	}
	return e
}

// Errand es uno del proyecto.
func (s *Service) Errand(ctx context.Context, p conv.Project, id uuid.UUID) (Errand, error) {
	rows, err := s.q.ErrandList(ctx, store.ErrandListParams{ProjectID: p.ID, ID: &id, MaxRows: 1})
	if err != nil {
		return Errand{}, err
	}
	if len(rows) == 0 {
		return Errand{}, ErrNoErrand
	}
	return errandFrom(rows[0]), nil
}

// ErrandsSeenBy son los del proyecto que ve esa persona, los nuevos primero: los que mandó, los de sus agentes y, si gestiona
// el proyecto, todos. Que sea miembro lo comprueba quien llama.
func (s *Service) ErrandsSeenBy(ctx context.Context, az *authz.Authorizer, actor authz.Actor, p store.Project, cp conv.Project) ([]Errand, error) {
	if !actor.IsHuman() {
		return nil, ErrErrandPerson
	}
	rows, err := s.q.ErrandList(ctx, store.ErrandListParams{ProjectID: cp.ID, MaxRows: errandsListed})
	if err != nil {
		return nil, err
	}
	manages := az.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
	mine := map[uuid.UUID]bool{}
	var out []Errand
	for _, r := range rows {
		e := errandFrom(r)
		see, err := s.seesErrand(ctx, az, actor.ID, manages, mine, e)
		if err != nil {
			return nil, err
		}
		if see {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Service) seesErrand(ctx context.Context, az *authz.Authorizer, person uuid.UUID, manages bool, known map[uuid.UUID]bool, e Errand) (bool, error) {
	if manages || e.Author != nil && *e.Author == person {
		return true, nil
	}
	mine, asked := known[e.Account]
	if !asked {
		var err error
		if mine, err = s.errandMine(ctx, az, person, e.Account); err != nil {
			return false, err
		}
		known[e.Account] = mine
	}
	return mine, nil
}

// DeleteErrand retira un recado: quien lo ve puede. El agente que no lo había recibido ya no lo recibe.
func (s *Service) DeleteErrand(ctx context.Context, az *authz.Authorizer, actor authz.Actor, p store.Project, cp conv.Project, id uuid.UUID) error {
	if !actor.IsHuman() {
		return ErrErrandPerson
	}
	e, err := s.Errand(ctx, cp, id)
	if err != nil {
		return err
	}
	manages := az.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
	see, err := s.seesErrand(ctx, az, actor.ID, manages, map[uuid.UUID]bool{}, e)
	if err != nil {
		return err
	}
	if !see {
		return ErrNoErrand
	}
	n, err := s.q.ErrandDelete(ctx, store.ErrandDeleteParams{ProjectID: cp.ID, ID: id})
	if err == nil && n == 0 {
		return ErrNoErrand
	}
	return err
}

// ErrandReader es el agente que recibe: con qué nombre trabaja y con qué cuentas (la del token y, si el nombre es el de una
// cuenta de agente suya, esa).
type ErrandReader struct {
	Accounts []uuid.UUID
	Agent    string
}

// ErrandReaderOf arma el lector desde quien toma la cola.
func ErrandReaderOf(t Taker) ErrandReader {
	r := ErrandReader{Agent: t.Agent}
	if t.Actor.UserID != nil {
		r.Accounts = append(r.Accounts, *t.Actor.UserID)
	}
	if t.Assignee != nil && !slices.Contains(r.Accounts, *t.Assignee) {
		r.Accounts = append(r.Accounts, *t.Assignee)
	}
	return r
}

// errandCutoff es desde cuándo una entrega cuenta como reciente. Con all no cuenta ninguna.
func errandCutoff(now time.Time, all bool) time.Time {
	if all {
		return now.Add(time.Hour)
	}
	return now.Add(-ErrandResend)
}

// DueErrands dice cuántos le toca recibir ya. Se llama en cada petición de un agente, en contexto de mantenimiento.
func (s *Service) DueErrands(ctx context.Context, r ErrandReader) (int, error) {
	now := s.Now()
	n, err := s.q.ErrandDue(ctx, store.ErrandDueParams{Accounts: r.Accounts, Agent: r.Agent, Now: queueTime(now),
		Before: queueTime(errandCutoff(now, false))})
	return int(n), err
}

// PendingErrands son los que ese agente no ha acusado, los antiguos primero. Sin all, solo los que toca entregar ya. Quien
// llama filtra los de proyectos que el agente ya no puede leer y marca la entrega (ErrandsSent).
func (s *Service) PendingErrands(ctx context.Context, r ErrandReader, all bool) ([]Errand, error) {
	now := s.Now()
	rows, err := s.q.ErrandPending(ctx, store.ErrandPendingParams{Accounts: r.Accounts, Agent: r.Agent, Now: queueTime(now),
		Before: queueTime(errandCutoff(now, all)), MaxRows: errandsPerDelivery})
	if err != nil {
		return nil, err
	}
	out := make([]Errand, len(rows))
	for k, row := range rows {
		out[k] = errandFrom(store.ErrandListRow(row))
	}
	return out, nil
}

// ErrandsSent apunta que se le entregaron.
func (s *Service) ErrandsSent(ctx context.Context, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	return s.q.ErrandDelivered(ctx, store.ErrandDeliveredParams{Now: queueTime(s.Now()), Ids: ids})
}

// ErrandAck es lo que queda tras un acuse.
type ErrandAck struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Agent     string
	Author    *uuid.UUID
	ReadAt    time.Time
}

// AckErrand apunta que el agente lo leyó. Solo el destinatario: para cualquier otro no existe.
func (s *Service) AckErrand(ctx context.Context, r ErrandReader, id uuid.UUID) (ErrandAck, error) {
	row, err := s.q.ErrandMine(ctx, store.ErrandMineParams{ID: id, Accounts: r.Accounts, Agent: r.Agent})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrandAck{}, ErrNoErrand
	}
	if err != nil {
		return ErrandAck{}, err
	}
	out := ErrandAck{ID: id, ProjectID: row.ProjectID, Agent: r.Agent, Author: row.Author, ReadAt: row.ReadAt.Time}
	if !out.ReadAt.IsZero() {
		return out, nil
	}
	now := s.Now()
	n, err := s.q.ErrandRead(ctx, store.ErrandReadParams{ID: id, Now: queueTime(now)})
	if err != nil {
		return ErrandAck{}, err
	}
	out.ReadAt = now
	if n > 0 && s.OnErrandRead != nil {
		s.OnErrandRead(ctx, out)
	}
	return out, nil
}
