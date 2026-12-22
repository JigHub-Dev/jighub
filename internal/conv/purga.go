package conv

// Eliminar texto de verdad (DECISIONES D25 y D28). Todo lo que quita una copia de un comentario pasa por scrubCopies.
//
//   - D28 (PurgeVersion): una persona elimina a mano una versión anterior. La fila del historial queda, vacía.
//   - D25 (Purge, PurgeExpired, EmptyTrash): lo borrado se elimina con su historial. Solo con PurgeEnabled; sin él, el barrido
//     cuenta y no toca nada.
//   - D111 (segunda.go): a mano, lo ajeno lo confirma una segunda persona; el barrido solo elimina lo que borró quien lo escribió.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// PurgeAfter es lo que lo borrado espera antes de que el barrido lo elimine.
const PurgeAfter = 30 * 24 * time.Hour

var (
	// ErrPurgeOff: esta instalación no elimina lo borrado (PurgeEnabled apagado).
	ErrPurgeOff = errors.New("la eliminación de lo borrado está desactivada en esta instalación")
	// ErrNotAllowed: quien lo pide no puede eliminar esa versión.
	ErrNotAllowed = errors.New("no puedes eliminar esta versión")
	// ErrPurged: ya no hay nada que eliminar.
	ErrPurged = errors.New("esa versión ya está eliminada")
	// ErrReported: hay un reporte abierto sobre ese texto y no se elimina hasta que se resuelva.
	ErrReported = errors.New("hay un reporte abierto; se podrá vaciar cuando se resuelva")
)

// Purger es la persona que elimina a mano. La capa web ya comprobó que entró con su sesión y que no es un agente.
type Purger struct {
	UserID uuid.UUID
	Name   string
	// Moderator es quien cambia los ajustes del proyecto (project.settings).
	Moderator bool
}

// PurgeFacts son los hechos con los que MayPurge decide sobre un texto (comentario, descripción o título anterior) y quien
// quiere eliminarlo.
type PurgeFacts struct {
	Moderator bool // tiene project.settings
	Own       bool // el texto es suyo (lo escribió, o responde por el agente que lo escribió)
	Wrote     bool // escribió algo de lo que se elimina en un texto de otra persona
	Held      bool // reportado, oculto o borrado por moderación
	Reported  bool // tiene un reporte abierto
	Second    bool // hay una segunda persona: otra lo pidió, o quien lo pidió está solo y ya esperó (SecondPerson)
}

// PurgeVerdict es la respuesta de MayPurge.
type PurgeVerdict int

const (
	// PurgeNever: no puede, ni pidiéndolo.
	PurgeNever PurgeVerdict = iota
	// PurgeNeedsSecond: puede pedirlo; no se elimina hasta que haya una segunda persona.
	PurgeNeedsSecond
	// PurgeNow: se elimina ya.
	PurgeNow
)

// MayPurge es la única regla de quién elimina para siempre una versión. Cada quien elimina lo suyo, salvo que la moderación lo
// guarde; lo ajeno, solo quien modera, sin reporte abierto y con una segunda persona. Nadie, tampoco con una segunda, elimina
// lo que él mismo escribió mientras la moderación lo guarda. Ocultar y borrar no pasan por aquí: siguen siendo inmediatos.
func MayPurge(f PurgeFacts) PurgeVerdict {
	switch {
	case f.Held && (f.Own || f.Wrote):
		return PurgeNever
	case f.Own:
		return PurgeNow
	case !f.Moderator || f.Reported:
		return PurgeNever
	case !f.Second:
		return PurgeNeedsSecond
	}
	return PurgeNow
}

// PurgeRight es lo que alguien puede hacer con las versiones de un texto.
type PurgeRight struct {
	// Can: puede eliminar versiones (o pedirlo, con Second); las de id hasta KeptUpTo y, si KeptFrom no es 0, las de KeptFrom en
	// adelante, no.
	Can      bool
	KeptUpTo int64
	KeptFrom int64
	// Kept: es suyo, o escribió en él, y algo no lo puede eliminar por ahora. No dice por qué: se responde siempre igual.
	Kept bool
	// Second: el texto es ajeno; eliminar una versión pide una segunda persona.
	Second bool
	// Reported: el texto es ajeno y tiene un reporte abierto.
	Reported bool
	held     bool // lo guarda la moderación: quien confirma no puede haber escrito dentro
}

// Allows dice si puede eliminar (o pedir eliminar) la versión de ese id.
func (r PurgeRight) Allows(version int64) bool {
	return r.Can && version > r.KeptUpTo && (r.KeptFrom == 0 || version < r.KeptFrom)
}

// Origins son los originales que un traslado dejó de c: en ellos pueden quedar versiones de antes de trasladarlo.
func (s *Service) Origins(ctx context.Context, c store.ConvComment) ([]store.ConvComment, error) {
	chain, err := s.q.CommentChain(ctx, c.ID)
	return origins(chain, c.ID), err
}

// PurgesByHand dice si una persona puede eliminar a mano lo borrado de un sujeto de ese tipo. Con la eliminación apagada
// (JIGHUB_PURGA=contar) no se elimina nada solo; una página de la wiki borrada no tiene otro camino que este.
func (s *Service) PurgesByHand(kind string) bool { return s.PurgeEnabled || kind == WikiKind }

// PurgeReady comprueba que el esquema guarda quién borró cada texto y a dónde se trasladó: sin eso no se sabe qué borró la
// moderación y no se elimina nada.
func (s *Service) PurgeReady(ctx context.Context) error {
	n, err := s.q.PurgeGuardColumns(ctx)
	if err != nil {
		return err
	}
	if n != 4 {
		return errors.New("faltan columnas de la migración de borrado de textos (deleted_by_author, moved_to, by_id, minor)")
	}
	return nil
}

// EnablePurge enciende la eliminación de lo borrado si la protección de lo que borró la moderación está puesta; si no, la
// deja apagada y devuelve por qué.
func (s *Service) EnablePurge(ctx context.Context) error {
	if err := s.PurgeReady(ctx); err != nil {
		return err
	}
	s.PurgeEnabled = true
	return nil
}

// IsWriter dice si userID cuenta como quien escribió c (ver writerOf).
func (s *Service) IsWriter(ctx context.Context, c store.ConvComment, userID uuid.UUID) (bool, error) {
	wrote, _, err := s.writerOf(ctx, c, userID)
	return wrote, err
}

// Chain es c con sus traslados: los originales que llevan a él y las copias a las que fue.
func (s *Service) Chain(ctx context.Context, c store.ConvComment) ([]store.ConvComment, error) {
	return s.q.CommentChain(ctx, c.ID)
}

// origins son, de la cadena, los originales que llevan a c, del más cercano al más antiguo.
func origins(chain []store.ConvComment, c uuid.UUID) []store.ConvComment {
	var out []store.ConvComment
	next := []uuid.UUID{c}
	for len(next) > 0 {
		var found []uuid.UUID
		for _, x := range chain {
			if x.MovedTo != nil && slices.Contains(next, *x.MovedTo) && x.ID != c && !slices.ContainsFunc(out, func(o store.ConvComment) bool { return o.ID == x.ID }) {
				out, found = append(out, x), append(found, x.ID)
			}
		}
		next = found
	}
	return out
}

// AgentOf es la cuenta del agente que escribió un texto, o nil si no lo escribió la cuenta de un agente. Un texto que se
// quedó sin cuenta no es de ningún agente: el nombre no basta, porque cualquiera puede registrar otro igual.
func (s *Service) AgentOf(ctx context.Context, author *uuid.UUID) (*store.User, error) {
	if author == nil {
		return nil, nil
	}
	u, err := s.q.GetUser(ctx, *author)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.Kind != "agent" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// Wrote dice si userID es quien escribió un texto de project: la cuenta autora o, si es de un agente (agent, de AgentOf),
// quien responde HOY por él y puede leer HOY el proyecto. Se pregunta fuera de toda transacción: responder por el agente de
// una organización mira la suya, que puede no ser la del proyecto, y con una conexión en la mano pediría otra al pool.
func (s *Service) Wrote(ctx context.Context, project, userID uuid.UUID, author *uuid.UUID, agent *store.User) (bool, error) {
	if author != nil && *author == userID {
		return true, nil
	}
	if agent == nil || s.RespondsFor == nil || s.CanUserRead == nil || !s.CanUserRead(ctx, userID, project) {
		return false, nil
	}
	return s.RespondsFor(ctx, userID, *agent)
}

// writerOf dice si userID cuenta como quien escribió c y, si c es de un agente, su nombre. La descripción es de quien abrió
// el issue, la discusión o la propuesta; la de un cambio no tiene: solo quien modera.
func (s *Service) writerOf(ctx context.Context, c store.ConvComment, userID uuid.UUID) (wrote bool, agentName string, err error) {
	author := c.AuthorID
	if c.Role == "description" {
		author = s.creator(ctx, c.ProjectID, c.SubjectKind, c.SubjectKey)
	} else if c.AuthorKind == "agent" {
		agentName = c.AuthorName
	}
	agent, err := s.AgentOf(ctx, author)
	if err != nil {
		return false, "", err
	}
	if agent != nil {
		agentName = agent.Handle
	}
	wrote, err = s.Wrote(ctx, c.ProjectID, userID, author, agent)
	return wrote, agentName, err
}

// PurgeRightOf dice qué puede hacer who con las versiones de c.
func (s *Service) PurgeRightOf(ctx context.Context, c store.ConvComment, who Purger) (PurgeRight, error) {
	wrote, _, err := s.writerOf(ctx, c, who.UserID)
	if err != nil {
		return PurgeRight{}, err
	}
	return s.purgeRight(ctx, s.q, c, who, wrote)
}

// purgeRight aplica MayPurge con lo que la moderación guarda de c y sus traslados. wrote viene de writerOf.
func (s *Service) purgeRight(ctx context.Context, q store.Querier, c store.ConvComment, who Purger, wrote bool) (PurgeRight, error) {
	var out PurgeRight
	if c.PendingBy != nil || who.UserID == uuid.Nil {
		return out, nil
	}
	writer := uuid.Nil
	if wrote {
		writer = who.UserID
	} else if !who.Moderator {
		return out, nil
	}
	chain, err := q.CommentChain(ctx, c.ID)
	if err != nil {
		return out, err
	}
	h, err := s.holdingOf(ctx, q, chain, c.ID, writer)
	if err != nil {
		return out, err
	}
	out.held = h.held()
	facts := PurgeFacts{Moderator: who.Moderator, Own: wrote, Held: h.held(), Reported: h.reported}
	verdict := MayPurge(facts)
	out.Can = verdict != PurgeNever
	if wrote {
		out.KeptUpTo = h.editedUpTo
		out.Kept = !out.Can || !h.editedAt.IsZero()
		return out, nil
	}
	out.Second, out.Reported = verdict == PurgeNeedsSecond, h.reported
	if !h.held() {
		return out, nil
	}
	// Texto ajeno que la moderación guarda: quien escribió dentro no elimina desde que metió mano.
	from, in, err := s.wroteInto(ctx, q, chain, c, who.UserID)
	if err != nil {
		return out, err
	}
	facts.Wrote = in
	if in && MayPurge(facts) == PurgeNever {
		out.KeptFrom, out.Kept = from, true
	}
	return out, nil
}

// wroteInto dice si userID (o un agente suyo) escribió algo en c, que es ajeno: aquí o en el original del que vino. from es la
// primera versión de c que puede llevar algo suyo: la primera que él reemplazó y las siguientes (0: ninguna de las guardadas).
// Marcar una casilla no es escribir. Lo primero que se escribe en una descripción vacía no deja versión: lo dice su evento.
func (s *Service) wroteInto(ctx context.Context, q store.Querier, chain []store.ConvComment, c store.ConvComment, userID uuid.UUID) (from int64, in bool, err error) {
	own, err := NewOwners(ctx, q, nil, "", userID)
	if err != nil {
		return 0, false, err
	}
	for i, x := range append([]store.ConvComment{c}, origins(chain, c.ID)...) {
		versions, err := q.ListRevisions(ctx, x.ID)
		if err != nil {
			return 0, false, err
		}
		// mark anota que desde la versión id de x hay algo suyo; lo que venía del original alcanza a todas las de c.
		mark := func(id int64) {
			in = true
			if i > 0 {
				id = 1
			}
			if id > 0 && (from == 0 || id < from) {
				from = id
			}
		}
		for _, r := range versions {
			if r.Action != "edit" || r.Minor {
				continue
			}
			mine, err := own.Has(ctx, r.ByID, r.ByName)
			if err != nil {
				return 0, false, err
			}
			if mine {
				mark(r.ID)
				break
			}
		}
		if x.Role != "description" {
			continue
		}
		events, err := q.ListEvents(ctx, store.ListEventsParams{ProjectID: x.ProjectID, SubjectKind: x.SubjectKind, SubjectKey: x.SubjectKey})
		if err != nil {
			return 0, false, err
		}
		for _, e := range events {
			if e.Kind != "described" {
				continue
			}
			mine, err := own.Has(ctx, nil, e.ActorName)
			if err != nil {
				return 0, false, err
			}
			if !mine {
				continue
			}
			var next int64
			if at := slices.IndexFunc(versions, func(r store.ConvRevision) bool { return !r.At.Time.Before(e.CreatedAt.Time) }); at >= 0 {
				next = versions[at].ID
			}
			mark(next)
		}
	}
	return from, in, nil
}

// TitleHold es lo que MayPurge necesita saber de los títulos anteriores de un issue o una propuesta, para quien pide.
type TitleHold struct {
	// Held: su descripción está reportada u oculta (un título no se reporta ni se oculta por sí solo).
	Held bool
	// Reported: su descripción tiene un reporte abierto.
	Reported bool
	// Wrote: los títulos en los que pudo meter mano: los que hay desde el primer cambio de título que hizo.
	Wrote map[string]bool
}

// TitleHoldOf se llama dentro de la transacción q que elimina, con la fila del sujeto ya bloqueada: bloquea además su
// descripción y sus traslados, con sus reportes. events son sus cambios «renamed», también los de donde vino. Quien llama
// crea la descripción antes, fuera de la transacción (EnsureDescriptionID): crearla aquí bloquearía la copia antes que el
// original, al revés que lockChain.
func (s *Service) TitleHoldOf(ctx context.Context, q *store.Queries, sub Subject, events []store.ConvEvent, userID uuid.UUID) (TitleHold, error) {
	out := TitleHold{Wrote: map[string]bool{}}
	rows, err := q.ListComments(ctx, store.ListCommentsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return out, err
	}
	// Sin descripción no hay nada que reportar ni ocultar.
	if i := slices.IndexFunc(rows, func(c store.ConvComment) bool { return c.Role == "description" }); i >= 0 {
		chain, d, err := lockChain(ctx, q, rows[i].ID)
		if err != nil {
			return out, err
		}
		h, err := s.holdingOf(ctx, q, chain, d.ID, uuid.Nil)
		if err != nil {
			return out, err
		}
		out.Held, out.Reported = h.reported || h.hidden, h.reported
	}
	own, err := NewOwners(ctx, q, nil, "", userID)
	if err != nil {
		return out, err
	}
	sorted := slices.Clone(events)
	slices.SortFunc(sorted, func(a, b store.ConvEvent) int { return cmp.Compare(a.ID, b.ID) })
	in := false
	for _, e := range sorted {
		if e.Kind != "renamed" {
			continue
		}
		if !in {
			if in, err = own.Has(ctx, nil, e.ActorName); err != nil {
				return out, err
			}
		}
		if !in {
			continue
		}
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return out, err
		}
		for _, f := range []string{"from", "to"} {
			if t, _ := data[f].(string); t != "" {
				out.Wrote[t] = true
			}
		}
	}
	return out, nil
}

// reportTargets son los objetivos con los que un reporte alcanza el texto de c: el comentario y, si es la descripción de una
// discusión, la discusión.
func reportTargets(c store.ConvComment) []store.HasOpenTextReportParams {
	t := []store.HasOpenTextReportParams{{TargetKind: "comment", TargetID: c.ID.String()}}
	if c.Role == "description" && c.SubjectKind == "discussion" {
		t = append(t, store.HasOpenTextReportParams{TargetKind: "discussion", TargetID: c.ProjectID.String() + ":" + c.SubjectKey})
	}
	return t
}

// lockChain bloquea, hasta que acabe la transacción de q, las filas de id y de sus traslados, del original a la copia (el
// orden de HideComment y del traslado), la discusión en la que están y sus reportes (lockReports). Devuelve la cadena y la
// fila de id leídas ya con todo bloqueado: ocultar, editar, borrar o trasladar cualquiera de ellas espera. pgx.ErrNoRows: no
// existe.
func lockChain(ctx context.Context, q *store.Queries, id uuid.UUID) ([]store.ConvComment, store.ConvComment, error) {
	var none store.ConvComment
	locked := map[uuid.UUID]bool{}
	for {
		chain, err := q.CommentChain(ctx, id)
		if err != nil {
			return nil, none, err
		}
		self := slices.IndexFunc(chain, func(x store.ConvComment) bool { return x.ID == id })
		if self < 0 {
			return nil, none, pgx.ErrNoRows
		}
		if len(locked) == 0 {
			if n, err := strconv.ParseInt(chain[self].SubjectKey, 10, 32); err == nil && chain[self].SubjectKind == "discussion" {
				_, err := q.LockDiscussionRow(ctx, store.LockDiscussionRowParams{ProjectID: chain[self].ProjectID, Number: int32(n)})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return nil, none, err
				}
			}
		}
		order := slices.Clone(chain)
		slices.SortStableFunc(order, func(a, b store.ConvComment) int {
			return cmp.Compare(len(origins(chain, a.ID)), len(origins(chain, b.ID)))
		})
		fresh := false
		for _, x := range order {
			if locked[x.ID] {
				continue
			}
			if _, err := q.LockComment(ctx, x.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, none, err
			}
			locked[x.ID], fresh = true, true
		}
		// Un traslado que se confirmó mientras se esperaba añade una fila: se vuelve a leer hasta que no quede ninguna suelta.
		if fresh {
			continue
		}
		for _, x := range chain {
			if err := lockReports(ctx, q, x); err != nil {
				return nil, none, err
			}
		}
		return chain, chain[self], nil
	}
}

// lockReports hace esperar, hasta que acabe la transacción de q, a todo reporte nuevo sobre c: el disparador
// reports_bloquea_texto toma la misma llave, compartida. Va antes de preguntar por los abiertos: así ninguno se cuela entre
// la pregunta y el borrado, y uno que se esté guardando se espera y se ve.
func lockReports(ctx context.Context, q *store.Queries, c store.ConvComment) error {
	for _, t := range reportTargets(c) {
		if err := q.LockReportTarget(ctx, t.TargetKind+":"+t.TargetID); err != nil {
			return err
		}
	}
	return nil
}

func hasOpenReport(ctx context.Context, q store.Querier, c store.ConvComment) (bool, error) {
	for _, t := range reportTargets(c) {
		if open, err := q.HasOpenTextReport(ctx, t); err != nil || open {
			return open, err
		}
	}
	return false, nil
}

// PurgedVersion es lo que se eliminó, para anotarlo.
type PurgedVersion struct {
	Rev   int
	Bytes int
	// Agent es el agente cuyo era el texto («» si no era de un agente).
	Agent string
	// AskedBy es quien pidió eliminar un texto ajeno («» si el texto era de quien lo elimina).
	AskedBy string
	// IssueCopy es el issue, nacido de la discusión, del que se quitó la copia (0: ninguno).
	IssueCopy int32
	// DiscussionCopy es la discusión, nacida del issue, de la que se quitó la copia (0: ninguna).
	DiscussionCopy int32
}

// scrubCopies vacía, dentro de la transacción de q, todas las copias guardadas del texto de un comentario: extractos de
// avisos, bandeja, eventos y entregas de webhook. Lo ya enviado (correos, webhooks) no se recoge.
func scrubCopies(ctx context.Context, q *store.Queries, project, comment uuid.UUID) error {
	// Las imágenes que solo nombraba lo eliminado se van con ello.
	if err := q.DeleteUnnamedImages(ctx, comment); err != nil {
		return err
	}
	if err := q.ScrubCommentNotices(ctx, comment); err != nil {
		return err
	}
	if err := q.ScrubCommentEvents(ctx, store.ScrubCommentEventsParams{ProjectID: project, CommentID: comment}); err != nil {
		return err
	}
	if err := q.ScrubCommentInbox(ctx, store.ScrubCommentInboxParams{ProjectID: project, CommentID: comment}); err != nil {
		return err
	}
	return q.ScrubCommentDeliveries(ctx, store.ScrubCommentDeliveriesParams{ProjectID: project, CommentID: comment})
}

// PurgeVersion elimina el texto de una versión anterior (revision es el id de su fila) de un comentario o descripción y
// devuelve a la cuota lo que todavía contara. El texto vigente no es una versión: para eliminarlo, primero se edita.
func (s *Service) PurgeVersion(ctx context.Context, project, comment uuid.UUID, revision int64, who Purger) (PurgedVersion, error) {
	var out PurgedVersion
	// Quién escribió se averigua antes de abrir la transacción (ver Wrote).
	seen, err := s.q.GetComment(ctx, comment)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (seen.ProjectID != project || seen.PendingBy != nil) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	wrote, agent, err := s.writerOf(ctx, seen, who.UserID)
	if err != nil {
		return out, err
	}
	var approvers Approvers
	if !wrote {
		if approvers, err = s.ApproversOf(ctx, seen, who.UserID); err != nil {
			return out, err
		}
	}
	var ask PurgeAsk
	var pending *PurgePending
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		pending = nil
		chain, c, err := lockChain(ctx, q, comment)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (c.ProjectID != project || c.PendingBy != nil) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		right, err := s.purgeRight(ctx, q, c, who, wrote)
		if err != nil {
			return err
		}
		if !right.Can && right.Kept {
			return ErrKept
		}
		if !right.Can && right.Reported {
			return ErrReported
		}
		if !right.Can {
			return ErrNotAllowed
		}
		r, err := q.GetRevision(ctx, store.GetRevisionParams{ID: revision, CommentID: comment})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !right.Allows(r.ID) {
			return ErrKept
		}
		var askedBy string
		if !wrote {
			if r.PurgedAt.Valid {
				return ErrPurged
			}
			ask = PurgeAsk{Target: VersionTarget(comment, r.ID), Text: c, Approvers: approvers}
			if askedBy, pending, err = s.SecondPerson(ctx, q, ask, who, PurgeFacts{Moderator: who.Moderator, Held: right.held}); err != nil || pending != nil {
				return err // con la petición pendiente no se elimina, pero queda guardada
			}
		}
		// La primera versión guardada de una copia es el texto que llegó con el traslado: hace falta saberlo antes de vaciarla.
		versions, err := q.ListRevisions(ctx, comment)
		if err != nil {
			return err
		}
		n, err := q.PurgeRevision(ctx, store.PurgeRevisionParams{ID: revision, CommentID: comment, PurgedBy: who.Name, PurgedByID: &who.UserID})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrPurged
		}
		carried := len(versions) > 0 && versions[0].ID == r.ID
		var own *Owners
		if wrote {
			o, err := s.ownersOf(ctx, q, c, who.UserID)
			if err != nil {
				return err
			}
			own = &o
		}
		gone := []purgados.Entry{versionEntry(c, versions, r.ID)}
		if err := purgeInOrigins(ctx, q, origins(chain, comment), r.Body, carried, who, own, &gone); err != nil {
			return err
		}
		// La descripción de una discusión o de un issue convertidos se copió a la del otro: se va con ella.
		copied, err := s.purgeConvertedCopy(ctx, q, c, r.Body, own, who, &gone)
		if err != nil {
			return err
		}
		out = PurgedVersion{Rev: int(r.Rev), Bytes: len(r.Body), Agent: agent, AskedBy: askedBy, IssueCopy: copied}
		if c.SubjectKind == "issue" {
			out.IssueCopy, out.DiscussionCopy = 0, copied
		}
		if wrote {
			if err := q.CloseTargetPurgeRequests(ctx, store.CloseTargetPurgeRequestsParams{ProjectID: project, Target: VersionTarget(comment, r.ID)}); err != nil {
				return err
			}
		}
		if err := s.releaseVersion(ctx, q, c, r); err != nil {
			return err
		}
		// La copia que guardó el borrado y el texto de la fila borrada son el mismo: se van juntos.
		if c.DeletedAt.Valid && r.Action == "delete" {
			if err := q.EmptyDeletedBody(ctx, c.ID); err != nil {
				return err
			}
		}
		if err := scrubCopies(ctx, q, c.ProjectID, c.ID); err != nil {
			return err
		}
		return s.Purged.Record(ctx, q, gone...) // lo último antes de confirmar
	})
	if err == nil && pending != nil {
		if pending.New {
			s.NotifyPurge(ctx, ask, who)
		}
		return PurgedVersion{}, pending
	}
	return out, err
}

// purgeInOrigins elimina de los originales de un traslado el texto que se acaba de eliminar de la copia: las versiones que lo
// repiten y, si era el texto con el que llegó (carried; allí puede tener las referencias sin traducir), el que tenía el
// original al irse. own, si quien elimina escribió el texto, deja en paz lo que la moderación guardó allí.
func purgeInOrigins(ctx context.Context, q *store.Queries, from []store.ConvComment, body string, carried bool, who Purger, own *Owners, gone *[]purgados.Entry) error {
	for _, o := range from {
		versions, err := q.ListRevisions(ctx, o.ID)
		if err != nil {
			return err
		}
		var kept int64
		if own != nil {
			if _, kept, _, err = moderations(ctx, versions, *own); err != nil {
				return err
			}
		}
		edited := false
		for _, v := range versions {
			if v.Action != "delete" {
				edited = true
			}
			if v.ID <= kept || (body == "" || v.Body != body) && !(carried && v.Action == "delete") {
				continue
			}
			if _, err := q.PurgeRevision(ctx, store.PurgeRevisionParams{ID: v.ID, CommentID: o.ID, PurgedBy: who.Name, PurgedByID: &who.UserID}); err != nil {
				return err
			}
			*gone = append(*gone, versionEntry(o, versions, v.ID))
		}
		if carried || body != "" && o.Body == body {
			*gone = append(*gone, currentEntry(o, versions))
			if err := q.EmptyDeletedBody(ctx, o.ID); err != nil {
				return err
			}
		}
		if err := scrubCopies(ctx, q, o.ProjectID, o.ID); err != nil {
			return err
		}
		// Si el original no se había editado, lo que llegó a él en su propio traslado es ese mismo texto.
		carried = carried && !edited
	}
	return nil
}

// releaseVersion devuelve a la cuota lo que contaba la versión r de c, antes de vaciarla. Sigue la cuenta de heldBytes: todo
// va a nombre del autor del comentario; la copia que guarda un borrado no sumó nada (lo que cuenta es el texto de la fila); y
// de un borrado solo vuelve lo que aún esté retenido.
func (s *Service) releaseVersion(ctx context.Context, q *store.Queries, c store.ConvComment, r store.ConvRevision) error {
	n := len(r.Body)
	if r.Action == "delete" {
		n = len(c.Body)
	}
	var by uuid.UUID
	if c.AuthorID != nil {
		by = *c.AuthorID
	}
	if c.DeletedAt.Valid {
		if c.HeldBytes == nil {
			return nil // ya se devolvió al borrarlo o se mudó con su copia
		}
		held := int(*c.HeldBytes)
		n = min(n, held)
		left := int32(held - n)
		if err := q.SetHeldBytes(ctx, store.SetHeldBytesParams{ID: c.ID, HeldBytes: &left}); err != nil {
			return err
		}
	} else if c.AuthorID == nil {
		return nil // lo que no escribió una cuenta no se sumó
	}
	return s.ReleaseIn(ctx, q, c.ProjectID, by, n)
}

// ErrKept: es de quien lo pide, o escribió en él, y está guardado (reporte abierto, oculto, borrado o edición de moderación).
// El mensaje es el mismo para todos los motivos: a quien lo escribió no se le dice cuál.
var ErrKept = errors.New("este texto no se puede eliminar del todo por ahora")

// PurgeRecord anota, en la transacción que elimina, qué se eliminó: el comentario pedido (c), las filas que se vaciaron (él y
// los originales de un traslado), los bytes y, si el texto era ajeno, quién lo pidió (askedBy). Nunca el texto. Si falla, no
// se elimina.
type PurgeRecord func(ctx context.Context, q store.Querier, c store.ConvComment, ids []uuid.UUID, bytes int64, askedBy string) error

// Purge es PurgeBy sin nadie que lo pida (el barrido) y sin anotar.
func (s *Service) Purge(ctx context.Context, project, comment uuid.UUID) (int64, bool, error) {
	return s.PurgeBy(ctx, project, comment, uuid.Nil, nil)
}

// PurgeDetail es el detalle de auditoría de una eliminación: identificadores, fechas y motivo, nunca el texto.
func PurgeDetail(c store.ConvComment, ids []uuid.UUID, bytes int64, reason string) map[string]any {
	all := make([]string, len(ids))
	for i, id := range ids {
		all[i] = id.String()
	}
	return map[string]any{"comentario": c.ID.String(), "sujeto": c.SubjectKind + ":" + c.SubjectKey, "filas": all,
		"comentarios": 1, "bytes": bytes, "borrado": c.DeletedAt.Time.UTC().Format(time.RFC3339), "motivo": reason}
}

// PurgeBy elimina de verdad un comentario borrado y los originales que dejó un traslado: texto, versiones, reacciones y
// copias, y devuelve lo que aún contaba en la cuota. La fila queda vacía (borrarla arrastraría las respuestas del hilo).
// Repetirlo no hace nada: done dice si hizo algo. Con un reporte abierto no elimina, lo pida quien lo pida (ErrReported), y
// by no elimina lo suyo, ni aquello en lo que escribió, que esté guardado (ErrKept). Si el texto es ajeno (quien llama ya
// comprobó que by modera) hace falta una segunda persona: sin ella anota la petición y devuelve *PurgePending. Con by
// uuid.Nil solo se elimina lo que borró quien lo escribió.
func (s *Service) PurgeBy(ctx context.Context, project, comment, by uuid.UUID, record PurgeRecord) (bytes int64, done bool, err error) {
	return s.purge(ctx, project, comment, by, record, time.Time{}, nil)
}

// purge es PurgeBy; con since, que es como llama el barrido, además deja lo que la moderación guarda desde entonces (ErrKept).
// sent son los avisos ya mandados en esta vuelta (EmptyTrash).
func (s *Service) purge(ctx context.Context, project, comment, by uuid.UUID, record PurgeRecord, since time.Time, sent map[string]bool) (bytes int64, done bool, err error) {
	if !s.PurgeEnabled && by == uuid.Nil {
		return 0, false, ErrPurgeOff
	}
	writer := uuid.Nil
	var who Purger
	var approvers Approvers
	if by != uuid.Nil {
		// Quién escribió se averigua antes de abrir la transacción (ver Wrote).
		seen, err := s.q.GetComment(ctx, comment)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		if err != nil {
			return 0, false, err
		}
		if !s.PurgesByHand(seen.SubjectKind) {
			return 0, false, ErrPurgeOff
		}
		wrote, _, err := s.writerOf(ctx, seen, by)
		if err != nil {
			return 0, false, err
		}
		if wrote {
			writer = by
		} else if seen.DeletedAt.Valid && !seen.PurgedAt.Valid {
			u, err := s.q.GetUser(ctx, by)
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, false, ErrNotAllowed
			}
			if err != nil {
				return 0, false, err
			}
			who = Purger{UserID: by, Name: u.Handle, Moderator: true}
			if approvers, err = s.ApproversOf(ctx, seen, by); err != nil {
				return 0, false, err
			}
		}
	}
	var ask PurgeAsk
	var pending *PurgePending
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		bytes, done, pending = 0, false, nil
		chain, c, err := lockChain(ctx, q, comment)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if c.ProjectID != project {
			return ErrNotFound
		}
		if !c.DeletedAt.Valid || c.PurgedAt.Valid {
			return nil
		}
		if err := s.refusal(ctx, q, chain, c, by, writer, since); err != nil {
			return err
		}
		// Sin nadie que lo pida (el barrido) solo se va lo que borró su autor; el original de un traslado se va con su copia.
		if by == uuid.Nil && (c.MovedTo != nil || c.DeletedByAuthor == nil || !*c.DeletedByAuthor) {
			return ErrKept
		}
		var askedBy string
		if by != uuid.Nil && writer == uuid.Nil {
			h, err := s.holdingOf(ctx, q, chain, c.ID, uuid.Nil)
			if err != nil {
				return err
			}
			ask = PurgeAsk{Target: CommentTarget(c.ID), Text: c, Approvers: approvers}
			if askedBy, pending, err = s.SecondPerson(ctx, q, ask, who, PurgeFacts{Moderator: true, Held: h.held(), Reported: h.reported}); err != nil || pending != nil {
				return err // con la petición pendiente no se elimina, pero queda guardada
			}
		}
		var ids []uuid.UUID
		var gone []purgados.Entry
		for _, x := range append([]store.ConvComment{c}, origins(chain, c.ID)...) {
			if !x.DeletedAt.Valid || x.PurgedAt.Valid {
				continue
			}
			n, ok, err := s.purgeRow(ctx, q, x)
			if err != nil {
				return err
			}
			if ok {
				ids = append(ids, x.ID)
				gone = append(gone, purgados.NewRow(purgados.Comment, x.ProjectID, x.ID))
				// Lo que quedara pedido sobre sus versiones ya no tiene objeto.
				if err := q.CloseCommentPurgeRequests(ctx, x.ID); err != nil {
					return err
				}
			}
			if x.ID == c.ID {
				bytes, done = n, ok
			}
		}
		if done && record != nil {
			if err := record(ctx, q, c, ids, bytes, askedBy); err != nil {
				return err
			}
		}
		return s.Purged.Record(ctx, q, gone...) // lo último antes de confirmar
	})
	if err == nil && pending != nil {
		if pending.New {
			s.notifyPurge(ctx, ask, who, sent)
		}
		return 0, false, pending
	}
	return bytes, done, err
}

// PurgeRefusal dice por qué PurgeBy no le dejaría a by eliminar la fila borrada c, mirando también sus traslados: ErrKept,
// ErrReported o nil. Es para no ofrecerlo: quien elimina lo vuelve a mirar con todo bloqueado.
func (s *Service) PurgeRefusal(ctx context.Context, c store.ConvComment, by uuid.UUID) error {
	wrote, _, err := s.writerOf(ctx, c, by)
	if err != nil {
		return err
	}
	writer := uuid.Nil
	if wrote {
		writer = by
	}
	chain, err := s.q.CommentChain(ctx, c.ID)
	if err != nil {
		return err
	}
	return s.refusal(ctx, s.q, chain, c, by, writer, time.Time{})
}

// refusal es lo que impide eliminar la fila c: by es quien lo pide (uuid.Nil: nadie) y writer, by si escribió el texto. Quien
// llama ya comprobó que by modera. since es el plazo del barrido.
func (s *Service) refusal(ctx context.Context, q store.Querier, chain []store.ConvComment, c store.ConvComment, by, writer uuid.UUID, since time.Time) error {
	h, err := s.holdingOf(ctx, q, chain, c.ID, writer)
	if err != nil {
		return err
	}
	if writer != uuid.Nil && h.any() {
		return ErrKept
	}
	if by != uuid.Nil && writer == uuid.Nil && h.held() {
		_, in, err := s.wroteInto(ctx, q, chain, c, by)
		if err != nil {
			return err
		}
		if MayPurge(PurgeFacts{Moderator: true, Wrote: in, Held: true}) == PurgeNever {
			return ErrKept
		}
	}
	if h.reported {
		return ErrReported
	}
	if !since.IsZero() && h.againstSweep(since) {
		return ErrKept
	}
	return nil
}

// purgeRow vacía una fila borrada y todo lo que guarda de su texto.
func (s *Service) purgeRow(ctx context.Context, q *store.Queries, c store.ConvComment) (int64, bool, error) {
	n, err := heldBytes(ctx, q, c)
	if err != nil {
		return 0, false, err
	}
	if err := q.DeleteRevisionsOfComment(ctx, c.ID); err != nil {
		return 0, false, err
	}
	if err := q.DeleteReactionsOfComment(ctx, c.ID); err != nil {
		return 0, false, err
	}
	if err := q.DeleteImagesOfComment(ctx, c.ID); err != nil {
		return 0, false, err
	}
	if err := scrubCopies(ctx, q, c.ProjectID, c.ID); err != nil {
		return 0, false, err
	}
	rows, err := q.PurgeComment(ctx, c.ID)
	if err != nil || rows != 1 {
		return 0, false, err
	}
	if c.HeldBytes != nil && *c.HeldBytes > 0 {
		var by uuid.UUID // la cuenta ya no existe: se resta del total del proyecto
		if c.AuthorID != nil {
			by = *c.AuthorID
		}
		if err := s.ReleaseIn(ctx, q, c.ProjectID, by, int(*c.HeldBytes)); err != nil {
			return 0, false, err
		}
	}
	return int64(n), true, nil
}

// TrashItem es un comentario borrado que todavía no se ha eliminado. No lleva el texto.
type TrashItem struct {
	ID          uuid.UUID
	SubjectKind string
	SubjectKey  string
	Description bool
	Author      string
	DeletedBy   string
	DeletedAt   time.Time
	Bytes       int64
	// PurgeAt es desde cuándo lo elimina el barrido; nil si la instalación no elimina nada.
	PurgeAt *time.Time
	// Reported: tiene un reporte abierto y no se elimina hasta que se resuelva.
	Reported bool
	// Hidden: está oculto y el barrido no lo elimina.
	Hidden   bool
	AuthorID *uuid.UUID
}

// MaxTrash es cuántos se listan (y se vacían de una vez).
const MaxTrash = 500

// Trash es lo borrado de un proyecto que sigue guardado, de lo más antiguo a lo más nuevo (hasta MaxTrash).
func (s *Service) Trash(ctx context.Context, project uuid.UUID) ([]TrashItem, error) {
	rows, err := s.q.ListTrash(ctx, store.ListTrashParams{ProjectID: project, MaxFilas: MaxTrash})
	if err != nil {
		return nil, err
	}
	out := make([]TrashItem, 0, len(rows))
	for _, r := range rows {
		it := TrashItem{ID: r.ID, SubjectKind: r.SubjectKind, SubjectKey: r.SubjectKey, Description: r.Role == "description",
			Author: r.AuthorName, DeletedBy: deref(r.DeletedBy), DeletedAt: r.DeletedAt.Time, Bytes: r.Bytes, Reported: r.Reported,
			Hidden: r.Hidden, AuthorID: r.AuthorID}
		// Solo tiene plazo lo que borró su autor: lo demás no lo elimina el barrido.
		if s.PurgeEnabled && !r.Hidden && !r.Moved && r.DeletedByAuthor != nil && *r.DeletedByAuthor {
			at := r.DeletedAt.Time.Add(PurgeAfter)
			it.PurgeAt = &at
		}
		out = append(out, it)
	}
	return out, nil
}

// Emptied es lo que hizo un vaciado: cuántos eliminó y sus bytes, cuántos dejó por tener un reporte abierto y cuántos (Kept)
// porque son de quien vacía, o escribió en ellos, y están guardados. Pending: ajenos que quedan pedidos hasta que haya una
// segunda persona.
type Emptied struct {
	Comments, Reported, Kept, Pending int
	Bytes                             int64
}

// EmptyTrash elimina ya lo borrado de un proyecto (hasta MaxTrash de una vez), sin esperar el plazo, salvo lo que tenga un
// reporte abierto y lo guardado que sea de by o en lo que escribiera; lo ajeno queda pedido o, si otra persona ya lo pidió, se
// confirma (D111). Quien llama ya comprobó que by es una persona con project.settings.
func (s *Service) EmptyTrash(ctx context.Context, project, by uuid.UUID, record PurgeRecord) (out Emptied, err error) {
	if !s.PurgeEnabled {
		return out, ErrPurgeOff
	}
	items, err := s.Trash(ctx, project)
	if err != nil {
		return out, err
	}
	sent := map[string]bool{}
	for _, it := range items {
		b, done, err := s.purge(ctx, project, it.ID, by, record, time.Time{}, sent)
		if errors.Is(err, ErrNeedsSecond) {
			out.Pending++
			continue
		}
		if errors.Is(err, ErrReported) {
			out.Reported++
			continue
		}
		if errors.Is(err, ErrKept) {
			out.Kept++
			continue
		}
		if err != nil {
			return out, err
		}
		if done {
			out.Comments, out.Bytes = out.Comments+1, out.Bytes+b
		}
	}
	return out, nil
}

// SweepProject es lo que un barrido eliminó de un proyecto.
type SweepProject struct {
	OrgID, ProjectID uuid.UUID
	Comments         int
	Bytes            int64
}

// SweepReport es el resultado de un barrido. Con Enabled apagado dice lo que eliminaría.
type SweepReport struct {
	Enabled  bool
	Comments int
	// Bytes es lo que ocupa; Quota, lo que volvería (o volvió) a las cuotas.
	Bytes, Quota int64
	Failed       int
	Projects     []SweepProject
}

const sweepBatch = 200

// PurgeExpired recorre lo borrado hace más de PurgeAfter, en todas las organizaciones que vea ctx, y lo elimina; cada fila
// con la organización de su proyecto. Solo lo que borró su autor (ListExpiredTrash): lo que borró otra persona pide dos (D111).
// Deja además lo que la moderación guarda (holding.againstSweep). Sin PurgeEnabled solo cuenta.
func (s *Service) PurgeExpired(ctx context.Context, now time.Time, record PurgeRecord) (SweepReport, error) {
	rep := SweepReport{Enabled: s.PurgeEnabled}
	at := map[uuid.UUID]int{}
	cursor := pgtype.Timestamptz{Time: time.Unix(0, 0), Valid: true}
	var last uuid.UUID
	for {
		rows, err := s.q.ListExpiredTrash(ctx, store.ListExpiredTrashParams{
			Before: pgtype.Timestamptz{Time: now.Add(-PurgeAfter), Valid: true}, AfterAt: cursor, AfterID: last, MaxFilas: sweepBatch,
		})
		if err != nil {
			return rep, err
		}
		for _, r := range rows {
			cursor, last = r.DeletedAt, r.ID
			since := now.Add(-PurgeAfter)
			held, err := s.heldFromSweep(rls.WithOrg(ctx, r.OrgID), r.ID, since)
			if err != nil {
				return rep, err
			}
			if held {
				continue
			}
			if s.PurgeEnabled {
				_, done, err := s.purge(rls.WithOrg(ctx, r.OrgID), r.ProjectID, r.ID, uuid.Nil, record, since, nil)
				if errors.Is(err, ErrReported) || errors.Is(err, ErrKept) {
					continue // se reportó, ocultó o moderó después de mirar
				}
				if err != nil {
					if ctx.Err() != nil {
						return rep, ctx.Err()
					}
					rep.Failed++
					slog.ErrorContext(ctx, "no se pudo eliminar lo borrado vencido", "comentario", r.ID, "proyecto", r.ProjectID, "error", err)
					continue
				}
				if !done {
					continue
				}
			}
			i, seen := at[r.ProjectID]
			if !seen {
				i = len(rep.Projects)
				at[r.ProjectID] = i
				rep.Projects = append(rep.Projects, SweepProject{OrgID: r.OrgID, ProjectID: r.ProjectID})
			}
			rep.Projects[i].Comments++
			rep.Projects[i].Bytes += r.Bytes
			rep.Comments++
			rep.Bytes += r.Bytes
			rep.Quota += r.Held
		}
		if len(rows) < sweepBatch {
			return rep, nil
		}
	}
}

// CopySeparator va, en la descripción de un issue convertido, entre el texto de la discusión y la nota de su origen.
const CopySeparator = "\n\n---\n\n"

// purgedCopy queda donde estaba el texto copiado.
const purgedCopy = "*(texto eliminado)*"

// isCopy dice si text es la copia de body que dejó convertir la discusión, con su nota o sin ella.
func isCopy(text, body string) bool {
	return text == body || strings.HasPrefix(text, body+CopySeparator)
}

// purgeConvertedCopy quita de lo que nació al convertir el sujeto de c (el issue de una discusión, o la discusión de un issue)
// la copia del texto body que se acaba de eliminar: las versiones de
// su descripción que empiezan por él y, si la vigente todavía empieza por él, lo sustituye. Solo reconoce la copia entera: lo
// que alguien reescribió en el destino se elimina desde su historial. Devuelve el número del destino si quitó algo. Con un reporte
// abierto sobre la copia, o con la copia oculta si elimina quien lo escribió, no se elimina nada (tampoco en la discusión).
// own, si quien elimina escribió el texto, deja en paz lo que la moderación guardó en el issue. De una versión a la que se le
// añadió texto solo se quita la copia.
func (s *Service) purgeConvertedCopy(ctx context.Context, q *store.Queries, c store.ConvComment, body string, own *Owners, who Purger, gone *[]purgados.Entry) (int32, error) {
	body = strings.TrimSpace(body)
	number, err := strconv.ParseInt(c.SubjectKey, 10, 32)
	if body == "" || c.Role != "description" || err != nil {
		return 0, nil
	}
	var target store.DescriptionIDParams
	var to int32
	switch c.SubjectKind {
	case "discussion":
		d, err := q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: c.ProjectID, Number: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && d.ConvertedIssue == nil {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		to = *d.ConvertedIssue
		target = store.DescriptionIDParams{ProjectID: c.ProjectID, SubjectKind: "issue", SubjectKey: strconv.Itoa(int(to))}
	case "issue":
		became, _, err := IssueDiscussions(ctx, q, c.ProjectID, int32(number))
		if err != nil || became == nil {
			return 0, err
		}
		to = became.Number
		target = store.DescriptionIDParams{ProjectID: became.ProjectID, SubjectKind: "discussion", SubjectKey: strconv.Itoa(int(to))}
	default:
		return 0, nil
	}
	id, err := q.DescriptionID(ctx, target)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// Con sus traslados: el issue puede haberse ido a otro proyecto.
	chain, _, err := lockChain(ctx, q, id)
	if err != nil {
		return 0, err
	}
	var found int32
	for _, x := range chain {
		versions, err := q.ListRevisions(ctx, x.ID)
		if err != nil {
			return 0, err
		}
		current := isCopy(x.Body, body)
		if !current && !slices.ContainsFunc(versions, func(v store.ConvRevision) bool { return isCopy(v.Body, body) }) {
			continue
		}
		reported, err := hasOpenReport(ctx, q, x)
		if err != nil {
			return 0, err
		}
		if reported {
			return 0, ErrReported
		}
		if own != nil {
			hidden, err := isHidden(ctx, q, x)
			if err != nil {
				return 0, err
			}
			if hidden {
				return 0, ErrKept
			}
		}
		var kept int64
		if own != nil {
			if _, kept, _, err = moderations(ctx, versions, *own); err != nil {
				return 0, err
			}
		}
		// Devuelve a la cuota lo que deja de ocupar la versión r; lo retenido de un borrado se va gastando.
		release := func(r store.ConvRevision) error {
			n := len(r.Body)
			if r.Action == "delete" {
				n = len(x.Body)
			}
			if err := s.releaseVersion(ctx, q, x, r); err != nil {
				return err
			}
			if x.DeletedAt.Valid && x.HeldBytes != nil {
				left := *x.HeldBytes - min(int32(n), *x.HeldBytes)
				x.HeldBytes = &left
			}
			return nil
		}
		// Lo que gana el proyecto al cambiar la copia por la marca.
		saved := store.ConvRevision{Action: "edit", Body: body[:max(0, len(body)-len(purgedCopy))]}
		for _, v := range versions {
			if v.ID <= kept || v.PurgedAt.Valid || !isCopy(v.Body, body) {
				continue
			}
			if added := v.Body[len(body):]; added != "" {
				if err := q.ReplaceCopiedRevision(ctx, store.ReplaceCopiedRevisionParams{ID: v.ID, CommentID: x.ID, Body: purgedCopy + added}); err != nil {
					return 0, err
				}
				line := versionEntry(x, versions, v.ID)
				line.Copy = int64(len(body)) // al volver a aplicar, lo añadido se queda
				*gone = append(*gone, line)
				if v.Action != "delete" { // la copia que guarda un borrado no sumó nada
					if err := release(saved); err != nil {
						return 0, err
					}
				}
				continue
			}
			n, err := q.PurgeRevision(ctx, store.PurgeRevisionParams{ID: v.ID, CommentID: x.ID, PurgedBy: who.Name, PurgedByID: &who.UserID})
			if err != nil {
				return 0, err
			}
			if n == 1 {
				*gone = append(*gone, versionEntry(x, versions, v.ID))
				if err := release(v); err != nil {
					return 0, err
				}
			}
		}
		if current {
			line := currentEntry(x, versions)
			line.Copy = int64(len(body))
			*gone = append(*gone, line)
			if err := q.ReplaceCopiedBody(ctx, store.ReplaceCopiedBodyParams{ID: x.ID, Body: purgedCopy + x.Body[len(body):]}); err != nil {
				return 0, err
			}
			if err := release(saved); err != nil {
				return 0, err
			}
		}
		if err := scrubCopies(ctx, q, x.ProjectID, x.ID); err != nil {
			return 0, err
		}
		found = to
	}
	return found, nil
}

// setAt es desde cuándo es vigente el texto que dejan las versiones before: la última que lo cambió o la creación.
func setAt(c store.ConvComment, before []store.ConvRevision) time.Time {
	for i := len(before) - 1; i >= 0; i-- {
		if before[i].Action != "delete" {
			return before[i].At.Time
		}
	}
	return c.CreatedAt.Time
}

// versionEntry es la línea de la lista de lo eliminado para la versión revision de c, con sus versiones versions.
func versionEntry(c store.ConvComment, versions []store.ConvRevision, revision int64) purgados.Entry {
	i := slices.IndexFunc(versions, func(v store.ConvRevision) bool { return v.ID == revision })
	return purgados.NewVersion(c.ProjectID, c.ID, setAt(c, versions[:i]), versions[i].At.Time)
}

// currentEntry es la del texto vigente de c.
func currentEntry(c store.ConvComment, versions []store.ConvRevision) purgados.Entry {
	return purgados.NewVersion(c.ProjectID, c.ID, setAt(c, versions), purgados.StillCurrent())
}
