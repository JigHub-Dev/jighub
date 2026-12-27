package review

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores de las solicitudes de revisión.
var (
	ErrNoReviewer = idioma.NuevoError(textos.OrgGRevisorNoEsta)
	ErrSelf       = idioma.NuevoError(textos.OrgGNoATi)
	ErrNoRequest  = idioma.NuevoError(textos.OrgGSolicitudNoPendiente)
	// ErrNotYourRequest: un agente intentó retirar una solicitud que no hizo él ni va dirigida a él (Withdraw).
	ErrNotYourRequest = idioma.NuevoError(textos.OrgGNoEsTuSolicitud)
	ErrNoteLong       = idioma.NuevoError(textos.OrgGNotaLarga)
)

// MaxRequestNote es el tope de la nota que acompaña a una solicitud.
const MaxRequestNote = 500

// Person es alguien a quien se puede pedir una revisión: una persona, un agente con cuenta (con su responsable) o un
// agente que solo se conoce por los cambios que entró.
type Person struct {
	Name        string
	DisplayName string
	Kind        string // user | agent
	UserID      *uuid.UUID
	Account     bool
	// Responsible es el handle de quien responde por el agente y ResponsibleID su cuenta; vacíos si no se sabe.
	Responsible   string
	ResponsibleID *uuid.UUID
}

// Roster son las cuentas y los nombres de agente de los que salen los candidatos, todavía sin cruzar.
type Roster struct {
	rows  []store.ReviewCandidatesRow
	names []string
}

// Roster lee, en una ida, las cuentas y los nombres de agente del proyecto.
func (s *Service) Roster(ctx context.Context, p conv.Project) (Roster, error) {
	var r Roster
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { r.rows, err = s.q.ReviewCandidates(ctx, p.ID); return err },
		func(ctx context.Context) (err error) { r.names, err = s.q.KnownAgentNames(ctx, p.ID); return err },
	)
	return r, err
}

func (r Roster) agents() []uuid.UUID {
	var out []uuid.UUID
	for _, row := range r.rows {
		if row.Kind == "agent" {
			out = append(out, row.ID)
		}
	}
	return out
}

// people cruza las dos listas; former son quienes se llamaban como alguno de esos nombres de agente.
func (r Roster) people(former []store.UsersByFormerHandlesRow) []Person {
	seen := map[string]bool{}
	var out []Person
	for _, r := range r.rows {
		id := r.ID
		who := Person{Name: r.Handle, DisplayName: r.DisplayName, Kind: "user", UserID: &id, Account: true}
		if r.Kind == "agent" {
			who.Kind = "agent"
			who.Responsible, who.ResponsibleID = r.ResponsibleHandle, r.ResponsibleUserID
		}
		out = append(out, who)
		seen[strings.ToLower(r.Handle)] = true
	}
	// El nombre de antes de alguien que ya está en la lista no es un agente más.
	for _, f := range former {
		if seen[strings.ToLower(f.User.Handle)] {
			seen[f.Written] = true
		}
	}
	for _, n := range r.names {
		if n != "" && n != "jighub" && n != "jig" && n != "jigd" && !seen[strings.ToLower(n)] { // así firma el sistema: no revisa
			out = append(out, Person{Name: n, Kind: "agent"})
		}
	}
	return out
}

// Candidates lista a quien se puede pedir una revisión: miembros de la organización, agentes con responsable de la
// organización y agentes que ya entraron cambios en el proyecto.
func (s *Service) Candidates(ctx context.Context, p conv.Project) ([]Person, error) {
	roster, err := s.Roster(ctx, p)
	if err != nil {
		return nil, err
	}
	old := make([]string, len(roster.names))
	for i, n := range roster.names {
		old[i] = strings.ToLower(n)
	}
	former, err := s.q.UsersByFormerHandles(ctx, old)
	if err != nil {
		return nil, err
	}
	return roster.people(former), nil
}

// Landed dice si @tx ya está en el índice del tronco (ErrNoLand si no); lo leído se recuerda con Memo.
func (s *Service) Landed(ctx context.Context, p conv.Project, tx uint64) error {
	_, err := landedOf(ctx, s.q, p, tx)
	return err
}

// Reviewer busca a quien se nombra (con o sin @) entre quienes pueden revisar el proyecto.
func (s *Service) Reviewer(ctx context.Context, p conv.Project, name string) (Person, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if name == "" {
		return Person{}, ErrNoReviewer
	}
	all, err := s.Candidates(ctx, p)
	if err != nil {
		return Person{}, err
	}
	for _, c := range all {
		if strings.EqualFold(c.Name, name) {
			return c, nil
		}
	}
	// Escrito con un nombre de antes (CODEOWNERS, un guion): es la misma cuenta.
	u, err := s.q.GetUserByFormerHandle(ctx, strings.ToLower(name))
	if errors.Is(err, pgx.ErrNoRows) {
		return Person{}, ErrNoReviewer
	} else if err != nil {
		return Person{}, err
	}
	for _, c := range all {
		if c.UserID != nil && *c.UserID == u.ID {
			return c, nil
		}
	}
	return Person{}, ErrNoReviewer
}

// Request es una solicitud de revisión lista para pintar.
type Request struct {
	ID          uuid.UUID
	Name        string
	Kind        string // user | agent
	By          string
	Note        string
	At          time.Time
	State       string // pending | done | withdrawn
	ClosedAt    *time.Time
	ClosedBy    string
	ReviewID    *uuid.UUID
	Responsible string
}

// Pending dice si todavía espera.
func (r Request) Pending() bool { return r.State == "pending" }

// Request pide a name que revise el cambio @tx; no a quien no puede darle el visto bueno (ErrPartyReviewer, ver OwnChange). Si esa persona ya tiene una solicitud pendiente en ese cambio no se
// repite nada (ni evento ni aviso) y created es falso. La persona recibe un aviso para «Avisos»; un agente con
// cuenta avisa a su responsable y a él mismo por su nombre; un agente sin cuenta, solo por su nombre.
func (s *Service) Request(ctx context.Context, p conv.Project, tx uint64, actor conv.Actor, name, note string) (req store.ReviewRequest, created bool, err error) {
	note = strings.TrimSpace(note)
	if len(note) > MaxRequestNote {
		return req, false, ErrNoteLong
	}
	who, err := s.Reviewer(ctx, p, name)
	if err != nil {
		return req, false, err
	}
	if strings.EqualFold(who.Name, actor.Name) {
		return req, false, ErrSelf
	}
	rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)})
	if errors.Is(err, pgx.ErrNoRows) {
		return req, false, ErrNoLand
	} else if err != nil {
		return req, false, err
	}
	if party, err := s.OwnChange(ctx, p, tx, who.actor()); err != nil {
		return req, false, err
	} else if party {
		return req, false, ErrPartyReviewer
	}
	req, err = s.q.InsertReviewRequest(ctx, store.InsertReviewRequestParams{
		ProjectID: p.ID, Tx: int64(tx), RequestedName: who.Name, RequestedKind: who.Kind, RequestedUserID: who.UserID,
		RequestedByKind: actor.Kind, RequestedByID: actor.UserID, RequestedByName: actor.Name, Note: note,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		req, err = s.q.PendingReviewRequest(ctx, store.PendingReviewRequestParams{ProjectID: p.ID, Tx: int64(tx), Lower: who.Name})
		return req, false, err
	} else if err != nil {
		return req, false, err
	}
	subj := sub(p, tx)
	if err := s.conv.RecordEvent(ctx, subj, actor, "review_requested", map[string]any{"who": who.Name, "kind": who.Kind, "request": req.ID.String()}); err != nil {
		return req, true, err
	}
	text := note
	if text == "" {
		text = mensaje.Titulo(rec.Motive)
	}
	notice := func(user *uuid.UUID, agent, excerpt string) error {
		return s.conv.NotifyReviewRequest(ctx, subj, user, agent, actor, excerpt, req.ID)
	}
	if who.Kind == "user" {
		return req, true, notice(who.UserID, "", text)
	}
	// Un agente: él se entera por su nombre y, si responde alguien, esa persona lo ve en «Avisos».
	if who.ResponsibleID != nil {
		if err := notice(who.ResponsibleID, "", "Para "+who.Name+": "+text); err != nil {
			return req, true, err
		}
	}
	return req, true, notice(nil, who.Name, text)
}

// Withdraw retira una solicitud pendiente. Quien pidió, o cualquiera con permiso de revisar, puede hacerlo: la capa web
// decide el permiso. Un agente, además, solo las que hizo él o van dirigidas a él (ErrNotYourRequest).
func (s *Service) Withdraw(ctx context.Context, p conv.Project, id uuid.UUID, actor conv.Actor) error {
	r, err := s.q.GetReviewRequest(ctx, id)
	if err != nil || r.ProjectID != p.ID {
		return ErrNoRequest
	}
	mine := func(id *uuid.UUID) bool { return id != nil && actor.UserID != nil && *id == *actor.UserID }
	if actor.Kind == "agent" && !mine(r.RequestedByID) && !mine(r.RequestedUserID) {
		return ErrNotYourRequest
	}
	r, err = s.q.WithdrawReviewRequest(ctx, store.WithdrawReviewRequestParams{ID: id, ClosedBy: &actor.Name})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoRequest
	} else if err != nil {
		return err
	}
	s.markNoticesRead(ctx, r)
	return s.conv.RecordEvent(ctx, sub(p, uint64(r.Tx)), actor, "review_request_withdrawn", map[string]any{"who": r.RequestedName, "kind": r.RequestedKind, "request": id.String()})
}

// Requests devuelve las solicitudes de un cambio, de la más vieja a la más nueva.
func (s *Service) Requests(ctx context.Context, p conv.Project, tx uint64) ([]Request, error) {
	rows, err := s.q.ListReviewRequests(ctx, store.ListReviewRequestsParams{ProjectID: p.ID, Tx: int64(tx)})
	if err != nil {
		return nil, err
	}
	out := make([]Request, 0, len(rows))
	for _, r := range rows {
		it := Request{ID: r.ID, Name: r.RequestedName, Kind: r.RequestedKind, By: r.RequestedByName, Note: r.Note, At: r.CreatedAt.Time, State: r.State, ReviewID: r.ReviewID}
		if r.ClosedAt.Valid {
			t := r.ClosedAt.Time
			it.ClosedAt = &t
		}
		if r.ClosedBy != nil {
			it.ClosedBy = *r.ClosedBy
		}
		out = append(out, it)
	}
	return out, nil
}

// completeRequests cierra como hechas las solicitudes pendientes de quien acaba de dejar una revisión.
func (s *Service) completeRequests(ctx context.Context, p conv.Project, tx uint64, rev store.LandReview) {
	by := rev.ReviewerName
	rid := rev.ID
	done, err := s.q.CompleteReviewRequests(ctx, store.CompleteReviewRequestsParams{ProjectID: p.ID, Tx: int64(tx), Lower: rev.ReviewerName, ClosedBy: &by, ReviewID: &rid})
	if err != nil {
		slog.Warn("no se pudo cerrar la solicitud de revisión", "tx", tx, "error", err)
		return
	}
	for _, r := range done {
		s.markNoticesRead(ctx, r)
	}
}

// markNoticesRead deja leído el aviso de «te pidieron revisar»: ya no espera nada.
func (s *Service) markNoticesRead(ctx context.Context, r store.ReviewRequest) {
	if err := s.q.MarkReviewRequestNoticesRead(ctx, &r.ID); err != nil {
		slog.Warn("no se pudo marcar leído el aviso de revisión", "tx", r.Tx, "error", err)
	}
}
