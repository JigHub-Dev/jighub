package conv

// Eliminar para siempre un texto ajeno pide una segunda persona (DECISIONES D111). Aquí está lo que MayPurge entiende por
// «segunda persona»: la petición, quién puede confirmarla, la espera de quien está solo, el rastro y los avisos. Todas las
// vías que eliminan (PurgeVersion, PurgeBy, EmptyTrash y los títulos de issues) pasan por SecondPerson.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// PurgeWait es cuánto espera quien es la única persona con permiso, con quien escribió el texto avisado.
const PurgeWait = 7 * 24 * time.Hour

// Los avisos de la conversación (conv_notices.kind) de una eliminación pedida. No llevan extracto.
const (
	NoticePurgeRequest = "purge_request" // a quien escribió el texto
	NoticePurgeConfirm = "purge_confirm" // a quien puede confirmarla
)

// ErrNeedsSecond: el texto es ajeno y todavía no se puede eliminar; la petición quedó anotada (PurgePending).
var ErrNeedsSecond = idioma.NuevoError(textos.IssuesDConvFaltaOtra)

// PurgePending es la petición que aún no se puede cumplir. Es el error que devuelven las eliminaciones: la petición ya está
// guardada.
type PurgePending struct {
	New bool // se acaba de anotar, o quien la pidió acaba de quedarse sola: se avisa (otra vez)
	At  time.Time
	// AloneFrom: nadie más del proyecto puede confirmarla y desde esta fecha la elimina quien la pidió. Cero: la tiene que
	// confirmar otra persona.
	AloneFrom time.Time
}

func (p *PurgePending) Error() string {
	return p.Mensaje(idioma.Con(context.Background(), string(idioma.ES)))
}

// Mensaje es la petición anotada en el idioma de ctx.
func (p *PurgePending) Mensaje(ctx context.Context) string {
	if p.AloneFrom.IsZero() {
		return textos.IssuesDConvPedidoOtra.T(ctx)
	}
	return textos.IssuesDConvPedidoSola.T(ctx, p.AloneFrom.UTC().Format("2006-01-02 15:04"))
}

// Is hace que errors.Is(err, ErrNeedsSecond) valga.
func (p *PurgePending) Is(target error) bool { return target == ErrNeedsSecond }

// Approvers son, para un texto, quienes pueden confirmar su eliminación. Se pide fuera de toda transacción (ApproversOf).
type Approvers struct {
	Known bool        // el servicio sabe quién tiene el permiso (Moderators); sin ello nadie cuenta como «único»
	All   []uuid.UUID // las personas con project.settings
	// Others son las de All que no son quien pide ni quien escribió el texto.
	Others []uuid.UUID
	// Local son las de Others que tienen el permiso por el proyecto o su organización. Quien lo tiene solo por administrar la
	// instalación confirma, pero no cuenta para saber si quien pide está sola: no tiene por qué ver la petición.
	Local []uuid.UUID
}

// ApproversOf son las personas que podrían confirmar que who elimine c (para un título, su descripción).
func (s *Service) ApproversOf(ctx context.Context, c store.ConvComment, who uuid.UUID) (Approvers, error) {
	return s.ApproversFor(ctx, PurgeAsk{Text: c}, who)
}

// ApproversFor es ApproversOf para un texto que puede no ser de quien escribió el comentario (ask.Writer).
func (s *Service) ApproversFor(ctx context.Context, ask PurgeAsk, who uuid.UUID) (Approvers, error) {
	var out Approvers
	c := ask.Text
	if s.Moderators == nil {
		return out, nil
	}
	all, err := s.Moderators(ctx, c.ProjectID)
	if err != nil {
		return out, err
	}
	out.Known, out.All = true, all
	local := all // sin LocalModerators cuentan todas
	if s.LocalModerators != nil {
		if local, err = s.LocalModerators(ctx, c.ProjectID); err != nil {
			return out, err
		}
	}
	for _, id := range all {
		if id == who {
			continue
		}
		wrote, err := s.Writes(ctx, ask, id)
		if err != nil {
			return out, err
		}
		if wrote {
			continue
		}
		out.Others = append(out.Others, id)
		if slices.Contains(local, id) {
			out.Local = append(out.Local, id)
		}
	}
	return out, nil
}

// PurgeAsk es el texto ajeno que se quiere eliminar.
type PurgeAsk struct {
	Target    string            // VersionTarget, CommentTarget o TitleTarget
	Text      store.ConvComment // el comentario o, para un título, la descripción: ahí se reporta y a su autor se avisa
	Approvers Approvers         // de ApproversOf(Text, quien pide)
	// Writer es quien escribió el texto cuando no es un comentario (una revisión, purga_resenas.go): Text es entonces la
	// descripción del cambio, que solo sirve de sitio donde reportar.
	Writer *Writer
}

// Los objetivos de una petición. No llevan texto.
const (
	targetVersion = "version"
	targetComment = "comment"
	targetTitle   = "title"
	// targetReview y targetSummary, en purga_resenas.go.
)

// VersionTarget es el objetivo de eliminar una versión anterior.
func VersionTarget(comment uuid.UUID, revision int64) string {
	return targetVersion + ":" + comment.String() + ":" + strconv.FormatInt(revision, 10)
}

// CommentTarget es el objetivo de eliminar un comentario borrado.
func CommentTarget(comment uuid.UUID) string { return targetComment + ":" + comment.String() }

// TitleTarget es el objetivo de eliminar un título anterior de un issue o de una propuesta (kind): event y field, los del
// primer cambio donde aparece ese título.
func TitleTarget(kind string, number int, event int64, field string) string {
	return targetTitle + ":" + kind + ":" + strconv.Itoa(number) + ":" + strconv.FormatInt(event, 10) + ":" + field
}

// Target es un objetivo leído: Kind «version», «comment», «title», «review» o «summary».
type Target struct {
	Kind     string
	Comment  uuid.UUID // versión o comentario
	Revision int64
	Subject  string // título: «issue» o «proposal»
	Number   int    // título: del issue o la propuesta; resumen por lotes: el @N
	Event    int64
	Field    string // título: «from» o «to»; revisión: ReviewBody o ReviewResolution
	Review   uuid.UUID
}

// ParseTarget lee un objetivo guardado.
func ParseTarget(t string) (Target, bool) {
	p := strings.Split(t, ":")
	out := Target{Kind: p[0]}
	var err error
	switch {
	case p[0] == targetComment && len(p) == 2:
		out.Comment, err = uuid.Parse(p[1])
	case p[0] == targetVersion && len(p) == 3:
		if out.Comment, err = uuid.Parse(p[1]); err == nil {
			out.Revision, err = strconv.ParseInt(p[2], 10, 64)
		}
	case p[0] == targetTitle && len(p) == 5:
		out.Subject, out.Field = p[1], p[4]
		if out.Number, err = strconv.Atoi(p[2]); err == nil {
			out.Event, err = strconv.ParseInt(p[3], 10, 64)
		}
	case p[0] == targetReview && len(p) == 3:
		out.Field = p[2]
		out.Review, err = uuid.Parse(p[1])
	case p[0] == targetSummary && len(p) == 3:
		if out.Number, err = strconv.Atoi(p[1]); err == nil {
			out.Event, err = strconv.ParseInt(p[2], 10, 64)
		}
	default:
		return out, false
	}
	return out, err == nil
}

// SecondPerson decide, en la transacción q que va a eliminar un texto ajeno (ya bloqueado), si ya se puede. f son los hechos
// de MayPurge sin Second, que pone aquí: otra persona lo pidió antes (quien llama ahora lo confirma) o quien lo pide es la
// única del proyecto con permiso, pasó PurgeWait (aloneFrom) y nada de quien escribió lo retiene.
//
// Si se puede, deja la petición cerrada como eliminada y devuelve quién la pidió. Si no, devuelve la petición pendiente y
// quien llama no elimina nada pero CONFIRMA la transacción: la petición tiene que quedar. Solo personas: ni agentes ni las
// cuentas de agente de quien pidió.
func (s *Service) SecondPerson(ctx context.Context, q *store.Queries, ask PurgeAsk, who Purger, f PurgeFacts) (askedBy string, pending *PurgePending, err error) {
	u, err := q.GetUser(ctx, who.UserID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.Kind == "agent" {
		return "", nil, ErrNotAllowed
	}
	if err != nil {
		return "", nil, err
	}
	project := ask.Text.ProjectID
	others := ask.Approvers.Others
	if f.Held && len(others) > 0 {
		// Con el texto retenido tampoco confirma quien escribió algo dentro.
		chain, err := q.CommentChain(ctx, ask.Text.ID)
		if err != nil {
			return "", nil, err
		}
		var able []uuid.UUID
		for _, id := range others {
			_, in, err := s.wroteInto(ctx, q, chain, ask.Text, id)
			if err != nil {
				return "", nil, err
			}
			if !in {
				able = append(able, id)
			}
		}
		others = able
	}
	// Sola: nadie del proyecto puede confirmar. Un administrador de la instalación puede, pero no quita la vía de la espera.
	nobody := ask.Approvers.Known && !slices.ContainsFunc(others, func(id uuid.UUID) bool { return slices.Contains(ask.Approvers.Local, id) })
	row, err := q.OpenPurgeRequest(ctx, store.OpenPurgeRequestParams{ProjectID: project, Target: ask.Target})
	open := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	// Una petición de quien ya no tiene el permiso no vale: se sustituye por la de ahora.
	valid := open && row.RequestedBy != nil && (!ask.Approvers.Known || slices.Contains(ask.Approvers.All, *row.RequestedBy))
	mine := valid && *row.RequestedBy == who.UserID
	f.Second = valid && !mine
	started := false // quien la pidió acaba de quedarse sola
	if mine {
		// La espera cuenta desde que se quedó sola, no desde que lo pidió: pedir con más gente y quitarla después no la salta.
		started = nobody && !row.AloneSince.Valid
		if row, err = q.SetPurgeRequestAlone(ctx, store.SetPurgeRequestAloneParams{ID: row.ID, Alone: nobody}); err != nil {
			return "", nil, err
		}
		if nobody {
			from, err := s.aloneFrom(ctx, q, row, ask)
			if err != nil {
				return "", nil, err
			}
			f.Second = !from.IsZero() && !time.Now().Before(from)
		}
	}
	switch MayPurge(f) {
	case PurgeNever:
		return "", nil, ErrNotAllowed
	case PurgeNow:
		done := store.CompletePurgeRequestParams{ID: row.ID}
		if !mine {
			done.ConfirmedBy, done.ConfirmedByName = &who.UserID, who.Name
		}
		if err := q.CompletePurgeRequest(ctx, done); err != nil {
			return "", nil, err
		}
		return row.RequestedByName, nil, nil
	}
	pending = &PurgePending{New: started}
	if !mine {
		if open {
			if _, err := q.CancelPurgeRequest(ctx, store.CancelPurgeRequestParams{ID: row.ID, ProjectID: project, CancelledByName: "quien la pidió ya no tiene permiso"}); err != nil {
				return "", nil, err
			}
		}
		if row, err = q.CreatePurgeRequest(ctx, store.CreatePurgeRequestParams{ProjectID: project, Target: ask.Target,
			CommentID: ask.Text.ID, RequestedBy: &who.UserID, RequestedByName: who.Name}); err != nil {
			return "", nil, err
		}
		pending.New = true
		if nobody {
			if row, err = q.SetPurgeRequestAlone(ctx, store.SetPurgeRequestAloneParams{ID: row.ID, Alone: true}); err != nil {
				return "", nil, err
			}
		}
	}
	pending.At = row.RequestedAt.Time
	if nobody {
		if pending.AloneFrom, err = s.aloneFrom(ctx, q, row, ask); err != nil {
			return "", nil, err
		}
	}
	return "", pending, nil
}

// aloneFrom es desde cuándo puede cumplir estando sola quien pidió row; cero si la espera no ha empezado. Es PurgeWait desde
// que se quedó sola o, si después cerró un reporte de quien escribió c, desde ese cierre: quien escribió vuelve a tener el
// plazo entero para reportar, y quien está sola no se queda sin poder eliminar nunca.
func (s *Service) aloneFrom(ctx context.Context, q store.Querier, row store.PurgeRequest, ask PurgeAsk) (time.Time, error) {
	if !row.AloneSince.Valid || row.RequestedBy == nil {
		return time.Time{}, nil
	}
	closed, err := s.dismissedByRequester(ctx, q, ask, *row.RequestedBy)
	if err != nil {
		return time.Time{}, err
	}
	since := row.AloneSince.Time
	if closed.After(since) {
		since = closed
	}
	return since.Add(PurgeWait), nil
}

// AloneFrom es aloneFrom fuera de una transacción, para pintar una petición.
func (s *Service) AloneFrom(ctx context.Context, row store.PurgeRequest, ask PurgeAsk) (time.Time, error) {
	return s.aloneFrom(ctx, s.q, row, ask)
}

// dismissedByRequester es cuándo cerró by el último reporte que quien escribió el texto de ask hizo de él (cero: ninguno).
// Estando sola, by no se quita de en medio el reporte de la víctima: la espera empieza otra vez.
func (s *Service) dismissedByRequester(ctx context.Context, q store.Querier, ask PurgeAsk, by uuid.UUID) (time.Time, error) {
	var last time.Time
	chain, err := q.CommentChain(ctx, ask.Text.ID)
	if err != nil {
		return last, err
	}
	for _, x := range chain {
		own, err := s.ownersOf(ctx, q, x, uuid.Nil)
		if ask.Writer != nil {
			own, err = NewOwners(ctx, q, ask.Writer.UserID, ask.Writer.Name, uuid.Nil)
		}
		if err != nil {
			return last, err
		}
		for _, t := range reportTargets(x) {
			rows, err := q.ClosedReportsOn(ctx, store.ClosedReportsOnParams{TargetKind: t.TargetKind, TargetID: t.TargetID})
			if err != nil {
				return last, err
			}
			for _, r := range rows {
				if r.ResolvedBy == nil || *r.ResolvedBy != by || r.ReporterID == nil || !r.ResolvedAt.Valid || !r.ResolvedAt.Time.After(last) {
					continue
				}
				theirs, err := own.Has(ctx, r.ReporterID, "")
				if err != nil {
					return last, err
				}
				if theirs {
					last = r.ResolvedAt.Time
				}
			}
		}
	}
	return last, nil
}

// writerPerson es la persona a quien se avisa de lo que pasa con un texto de w; nil si no consta su cuenta.
func (s *Service) writerPerson(ctx context.Context, w Writer) *uuid.UUID {
	if w.UserID == nil {
		return nil
	}
	u, err := s.q.GetUser(ctx, *w.UserID)
	if err != nil {
		return nil
	}
	if u.Kind == "agent" {
		return u.ResponsibleUserID
	}
	return &u.ID
}

// authorPerson es la persona a quien se avisa de lo que pasa con c: quien lo escribió o, de un agente, quien responde por él.
func (s *Service) authorPerson(ctx context.Context, c store.ConvComment) *uuid.UUID {
	id := c.AuthorID
	if c.Role == "description" {
		id = s.creator(ctx, c.ProjectID, c.SubjectKind, c.SubjectKey)
	}
	var u store.User
	var err error
	switch {
	case id != nil:
		u, err = s.q.GetUser(ctx, *id)
	case c.AuthorKind == "agent": // un agente comenta por su nombre de jig: se busca su cuenta
		u, err = antes.User(ctx, s.q, c.AuthorName)
	default:
		return nil
	}
	if err != nil {
		return nil
	}
	if u.Kind == "agent" {
		return u.ResponsibleUserID
	}
	return &u.ID
}

// NotifyPurge avisa de una petición recién anotada: a quien escribió el texto (podrá reportarlo, y el reporte lo retiene) y a
// quienes pueden confirmarla. Se llama después de confirmar la transacción. Un aviso que falla no deshace la petición: la
// espera y la segunda persona siguen valiendo.
func (s *Service) NotifyPurge(ctx context.Context, ask PurgeAsk, who Purger) {
	s.notifyPurge(ctx, ask, who, nil)
}

// notifyPurge no repite lo que ya está en sent (un vaciado pide muchas de una vez): a quien confirma, un aviso; a cada autor,
// uno por conversación.
func (s *Service) notifyPurge(ctx context.Context, ask PurgeAsk, who Purger, sent map[string]bool) {
	if sent == nil {
		sent = map[string]bool{}
	}
	sub := subjectOf(ask.Text)
	from := User(who.UserID, who.Name)
	send := func(to uuid.UUID, kind string) {
		key := kind + ":" + to.String()
		if kind == NoticePurgeRequest {
			key += ":" + sub.Kind + ":" + sub.Key
		}
		if to == who.UserID || sent[key] {
			return
		}
		sent[key] = true
		if err := s.Notify(ctx, sub, &to, "", kind, from, ""); err != nil {
			slog.ErrorContext(ctx, "no se pudo avisar de una eliminación pedida", "comentario", ask.Text.ID, "error", err)
		}
	}
	var author *uuid.UUID
	if ask.Writer != nil {
		author = s.writerPerson(ctx, *ask.Writer)
	} else {
		author = s.authorPerson(ctx, ask.Text)
	}
	if author != nil {
		send(*author, NoticePurgeRequest)
	}
	// Primero la gente del proyecto: el tope no la deja fuera por los administradores de la instalación.
	confirmers := slices.Clone(ask.Approvers.Local)
	for _, id := range ask.Approvers.Others {
		if !slices.Contains(ask.Approvers.Local, id) {
			confirmers = append(confirmers, id)
		}
	}
	for i, id := range confirmers {
		if i == maxConfirmNotices {
			break
		}
		if author == nil || *author != id {
			send(id, NoticePurgeConfirm)
		}
	}
}

const maxConfirmNotices = 20

// MaxPurgeRequests es cuántas peticiones se listan.
const MaxPurgeRequests = 200

// PurgeRequests son las peticiones de un proyecto, las abiertas primero.
func (s *Service) PurgeRequests(ctx context.Context, project uuid.UUID) ([]store.PurgeRequest, error) {
	return s.q.ListPurgeRequests(ctx, store.ListPurgeRequestsParams{ProjectID: project, MaxFilas: MaxPurgeRequests})
}

// CancelPurgeRequest descarta una petición abierta. Quien llama ya comprobó que by modera.
func (s *Service) CancelPurgeRequest(ctx context.Context, project, id uuid.UUID, by Purger) (bool, error) {
	n, err := s.q.CancelPurgeRequest(ctx, store.CancelPurgeRequestParams{ID: id, ProjectID: project, CancelledBy: &by.UserID, CancelledByName: by.Name})
	return n == 1, err
}

// TouchedByOthers dice si a c, o a su traslado, le hizo algo otra persona que no es quien lo escribió: lo editó, lo ocultó,
// lo borró, cambió el título (en una descripción) o pidió eliminar algo suyo. Es lo que quien lo escribió puede reportar.
func (s *Service) TouchedByOthers(ctx context.Context, c store.ConvComment) (bool, error) {
	if RemovedByModeration(c) {
		return true, nil
	}
	chain, err := s.q.CommentChain(ctx, c.ID)
	if err != nil {
		return false, err
	}
	for _, x := range chain {
		own, err := s.ownersOf(ctx, s.q, x, uuid.Nil)
		if err != nil {
			return false, err
		}
		if asked, err := s.q.HasOpenPurgeRequestOn(ctx, x.ID); err != nil || asked {
			return asked, err
		}
		h, err := s.q.GetConvHidden(ctx, &x.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if err == nil {
			mine, err := own.Has(ctx, h.ByID, h.ByName)
			if err != nil || !mine {
				return err == nil, err
			}
		} else if hidden, err := isHidden(ctx, s.q, x); err != nil || hidden {
			return hidden, err
		}
		versions, err := s.q.ListRevisions(ctx, x.ID)
		if err != nil {
			return false, err
		}
		if _, last, _, err := moderations(ctx, versions, own); err != nil || last != 0 {
			return last != 0, err
		}
		if x.Role != "description" {
			continue
		}
		events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: x.ProjectID, SubjectKind: x.SubjectKind, SubjectKey: x.SubjectKey})
		if err != nil {
			return false, err
		}
		for _, e := range events {
			if e.Kind != "renamed" {
				continue
			}
			if mine, err := own.Has(ctx, nil, e.ActorName); err != nil || !mine {
				return !mine, err
			}
		}
	}
	return false, nil
}

// Reported dice si c, o algo de su traslado, tiene un reporte abierto.
func (s *Service) Reported(ctx context.Context, c store.ConvComment) (bool, error) {
	chain, err := s.q.CommentChain(ctx, c.ID)
	if err != nil {
		return false, err
	}
	for _, x := range chain {
		if open, err := hasOpenReport(ctx, s.q, x); err != nil || open {
			return open, err
		}
	}
	return false, nil
}

// ---------- restaurar lo oculto ----------

// ErrOwnRestore: lo ocultó otra persona; quien escribió en ello no lo restaura (y por tanto no lo elimina después).
var ErrOwnRestore = idioma.NuevoError(textos.IssuesDConvOcultoOtra)

// restorable devuelve ErrOwnRestore si by escribió c (o algo dentro) y alguna de las ocultaciones es de quien no lo escribió.
func (s *Service) restorable(ctx context.Context, id, by uuid.UUID) error {
	c, err := s.q.GetComment(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	chain, err := s.q.CommentChain(ctx, id)
	if err != nil {
		return err
	}
	wrote, _, err := s.writerOf(ctx, c, by)
	if err != nil {
		return err
	}
	if !wrote {
		if _, wrote, err = s.wroteInto(ctx, s.q, chain, c, by); err != nil || !wrote {
			return err
		}
	}
	for _, x := range chain {
		h, err := s.q.GetConvHidden(ctx, &x.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if h.ByID != nil && *h.ByID == by {
			continue
		}
		theirs := false
		if h.ByID != nil {
			if theirs, _, err = s.writerOf(ctx, x, *h.ByID); err != nil {
				return err
			}
		}
		if !theirs {
			return ErrOwnRestore
		}
	}
	return nil
}

// WroteIn dice si userID escribió algún texto de sub (o responde por el agente que lo escribió). No lee los comentarios:
// pregunta si hay alguno suyo y, si no, por cada agente que escribió y por la descripción.
func (s *Service) WroteIn(ctx context.Context, sub Subject, userID uuid.UUID) (bool, error) {
	pid, kind, key := sub.Project.ID, sub.Kind, sub.Key
	own, err := s.q.HasCommentBy(ctx, store.HasCommentByParams{ProjectID: pid, SubjectKind: kind, SubjectKey: key, UserID: userID})
	if err != nil || own {
		return own, err
	}
	agents, err := s.q.AgentCommenters(ctx, store.AgentCommentersParams{ProjectID: pid, SubjectKind: kind, SubjectKey: key})
	if err != nil {
		return false, err
	}
	for i := range agents {
		if wrote, err := s.Wrote(ctx, pid, userID, &agents[i].ID, &agents[i]); err != nil || wrote {
			return wrote, err
		}
	}
	desc, err := s.q.GetDescription(ctx, store.GetDescriptionParams{ProjectID: pid, SubjectKind: kind, SubjectKey: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	wrote, _, err := s.writerOf(ctx, desc, userID)
	return wrote, err
}
