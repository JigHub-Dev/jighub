package proposals

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Qué se puede escribir en una propuesta (D61). Quien no tiene triaje (project.land):
//   - con la conversación bloqueada, no comenta ni edita lo suyo, no cambia título ni descripción y no la reabre;
//   - si la cerró quien puede unir, comenta y su autor sigue cambiando título y descripción, pero no la reabre (reabrir.go);
//   - ya unida, o esperando la aprobación de una zona protegida, el título y la descripción son el registro de lo que entra: su
//     autor no los cambia.
// Borrar sus comentarios puede siempre. Cada cambio de título o descripción deja la versión anterior en el historial.
//
// El título se enseña junto al @N de la unión, así que «Unir» no entra uno que quien une no vio (titleSeen, merge.go).
//
// La regla está solo aquí. La conversación la pregunta por conv.Kind.Guard (web, API y /mcp escriben por ella), y AddRevision,
// Rewrite y Reopening la aplican.

const (
	lockedMessage  = "Quien mantiene el proyecto bloqueó la conversación de esta propuesta: no puedes comentar en ella, cambiar su título o descripción ni reabrirla. Sí puedes borrar tus comentarios."
	mergedMessage  = "La propuesta ya está unida: su título y su descripción son el registro de lo que entró, y solo quien puede unir en este proyecto los cambia."
	pendingMessage = "La propuesta espera la aprobación de una zona protegida: hasta que jig la decida, solo quien puede unir en este proyecto cambia su título o descripción."
)

type moderated struct{ msg string }

func (m moderated) Error() string      { return m.msg }
func (moderated) Is(target error) bool { return target == conv.ErrLocked }
func (m moderated) Unwrap() error      { return &Error{Msg: m.msg} }

// Los rechazos. Todos son también conv.ErrLocked y errores de la persona (IsUserError).
var (
	ErrModerated     error = moderated{lockedMessage}  // conversación bloqueada
	ErrMergedRecord  error = moderated{mergedMessage}  // título o descripción de una propuesta unida
	ErrPendingRecord error = moderated{pendingMessage} // título o descripción con la aprobación de zona pendiente
)

// Moderated dice si actor no puede escribir en la propuesta; rewrite es cambiar su título o descripción y no solo comentar.
// nil si puede.
func (s *Service) Moderated(ctx context.Context, sub conv.Subject, actor authz.Actor, rewrite bool) error {
	lock, err := s.conv.LockOf(ctx, sub)
	if err != nil {
		return err
	}
	why := ErrModerated
	if lock == nil {
		if !rewrite {
			return nil
		}
		if why, err = s.recorded(ctx, sub); err != nil || why == nil {
			return err
		}
	}
	if s.access != nil {
		p, err := s.q.GetProjectByID(ctx, sub.Project.ID)
		if err != nil {
			return err
		}
		if s.access.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
			return nil
		}
	}
	return why
}

// recorded dice por qué el título y la descripción ya son un registro; nil si todavía no.
func (s *Service) recorded(ctx context.Context, sub conv.Subject) (why, err error) {
	n, ok := number(sub.Key)
	if !ok {
		return nil, nil
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: sub.Project.ID, Number: n})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case row.State == StateMerged:
		return ErrMergedRecord, nil
	case row.PendingApproval != nil:
		return ErrPendingRecord, nil
	}
	return nil, nil
}

// canLand: la cuenta puede unir en el proyecto (quien tiene triaje).
func (s *Service) canLand(ctx context.Context, p store.Project, u store.User) bool {
	return s.access != nil && s.access.Can(ctx, actorFor(ctx, u), authz.ProjectLand, authz.ProjectRes(p))
}

// actorFor es la cuenta con los límites de la petición (un token), si es la suya.
func actorFor(ctx context.Context, u store.User) authz.Actor {
	if req, ok := authz.ActorFrom(ctx); ok && req.ID == u.ID {
		return req
	}
	return authz.ActorOf(u)
}

// Rewrite cambia el título o la descripción (nil: se queda) sin subir una versión: vale también en una propuesta cerrada. Lo
type seenTitleKey struct{}

// WithSeenTitle ata a Rewrite y a AddRevision el título que la persona tenía delante: si ya es otro, devuelve conv.ErrStale y no toca nada. El
// texto se ata con conv.WithSeenText.
func WithSeenTitle(ctx context.Context, title string) context.Context {
	return context.WithValue(ctx, seenTitleKey{}, title)
}

// hace quien la propuso o quien puede unir, mientras Moderated lo deje.
func (s *Service) Rewrite(ctx context.Context, p store.Project, u store.User, number int, title, body *string) (Proposal, error) {
	cur, err := s.Get(ctx, p, number)
	if err != nil {
		return Proposal{}, err
	}
	land := s.canLand(ctx, p, u)
	if cur.Author.ID != u.ID && !land {
		return Proposal{}, fail("Solo quien la propuso o quien puede unir en este proyecto cambia su título y descripción.")
	}
	// Con el cerrojo de versión: «Unir» no lee un título que está cambiando, ni entra a la vez una versión.
	ver := s.versionLock(cur.ID)
	if !ver.LockWithin(2 * time.Second) {
		return Proposal{}, fail("La propuesta se está subiendo o uniendo ahora mismo. Espera unos segundos y prueba otra vez.")
	}
	defer ver.Unlock()
	if cur, err = s.Get(ctx, p, number); err != nil {
		return Proposal{}, err
	}
	// Mandar el título que ya tiene (un doble clic) no es un choque.
	if seen, ok := ctx.Value(seenTitleKey{}).(string); ok && cur.Title != seen && (title == nil || cleanTitle(*title) != cur.Title) {
		return Proposal{}, conv.ErrStale
	}
	sub, actor := Subject(s.cp(ctx, p), number), convActor(u)
	if err := s.guard(ctx, sub, actor, true); err != nil {
		return Proposal{}, err
	}
	t := cur.Title
	if title != nil {
		switch t = cleanTitle(*title); {
		case t == "":
			return Proposal{}, badField(campoerr.Dato{Field: "title", Min: 1, Max: MaxTitle}, "El título no puede quedar vacío.")
		case len([]rune(t)) > MaxTitle:
			return Proposal{}, badField(campoerr.Dato{Field: "title", Min: 1, Max: MaxTitle}, "El título admite hasta %d caracteres.", MaxTitle)
		}
	}
	if err := s.mayEdit(ctx, p, u, cur, t, body); err != nil {
		return Proposal{}, err
	}
	if t != cur.Title { // el cupo del título antes de guardar nada: con un 429 no queda media edición
		if err := s.conv.Charge(ctx, actor, p.ID, len(t)); err != nil {
			return Proposal{}, err
		}
	}
	if body != nil { // si no entra (largo, cupo), tampoco cambia el título
		if err := s.conv.SetDescription(ctx, sub, actor, *body); err != nil {
			return Proposal{}, err
		}
	}
	if t != cur.Title {
		// El título y su registro, los dos o ninguno: sin él, «Unir» metería en el @N un título que nadie vio.
		var retitled func(context.Context)
		err := s.inTx(ctx, func(ctx context.Context, q store.Querier) error {
			if err := q.SetProposalTitle(ctx, store.SetProposalTitleParams{ProjectID: p.ID, Number: int32(number), Title: t}); err != nil {
				return err
			}
			var err error
			retitled, err = s.renamed(ctx, q, sub, actor, cur.Title, t, !land, 0)
			return err
		})
		if err != nil {
			return Proposal{}, err
		}
		retitled(ctx)
	}
	return s.Get(ctx, p, number)
}

// cleanTitle deja el título en una línea: va tal cual al mensaje del @N.
func cleanTitle(t string) string { return strings.Join(strings.Fields(t), " ") }

// mayEdit aplica a un cambio de título o descripción (body nil: la que ya tiene) las puertas de escribir: como comentar (límites
// e interruptor del proyecto: el texto menciona y avisa) y «exige issue aceptada».
func (s *Service) mayEdit(ctx context.Context, p store.Project, u store.User, cur Proposal, title string, body *string) error {
	if s.community == nil {
		return nil
	}
	sub := Subject(conv.Project{ID: p.ID}, cur.Number)
	desc, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	changed := title != cur.Title
	if body != nil && sameText(*body) != sameText(desc) {
		changed, desc = true, *body
	}
	if !changed {
		return nil
	}
	if err = s.community.Gate(ctx, p, u, community.ActComment); err == nil {
		err = s.community.CheckProposalIssue(ctx, p, u, title+"\n"+desc)
	}
	if err != nil && community.IsUser(err) {
		return fail("%s", err.Error())
	}
	return err
}

// sameText es un texto sin lo que no cuenta como cambio al guardarlo.
func sameText(b string) string { return strings.TrimSpace(strings.ReplaceAll(b, "\r\n", "\n")) }

// renamed deja el título anterior en el historial, como en un issue. untriaged: lo cambió alguien que no puede unir; rev: la
// versión con la que llegó (0: sin versión). Las dos las lee titleSeen. Va en la transacción q del cambio: si falla, el título
// no cambia. Sin versión, el título lo pagó actor a su cuota de texto (Rewrite) y queda anotado. notify, después de confirmar.
func (s *Service) renamed(ctx context.Context, q store.Querier, sub conv.Subject, actor conv.Actor, from, to string, untriaged bool, rev int) (notify func(context.Context), err error) {
	data := map[string]any{"from": from, "to": to}
	if untriaged {
		data["untriaged"] = true
	}
	paid := actor.UserID
	if rev > 0 {
		data["rev"], paid = rev, nil
	}
	return s.conv.RecordPaidEventIn(ctx, q, sub, actor, "renamed", data, paid)
}

// guard es conv.Kind.Guard de las propuestas. El actor con sus límites (un token) es el de la petición; sin ella, la cuenta.
func (s *Service) guard(ctx context.Context, sub conv.Subject, actor conv.Actor, rewrite bool) error {
	if actor.Kind == "system" {
		return nil
	}
	var who authz.Actor
	if actor.UserID != nil {
		if req, ok := authz.ActorFrom(ctx); ok && req.ID == *actor.UserID {
			who = req
		} else {
			u, err := s.q.GetUser(ctx, *actor.UserID)
			if err != nil {
				return err
			}
			who = authz.ActorOf(u)
		}
	}
	return s.Moderated(ctx, sub, who, rewrite)
}

// rewrites dice si una versión nueva trae otro título u otra descripción.
func (s *Service) rewrites(ctx context.Context, p store.Project, cur Proposal, in Input) (bool, error) {
	if t := strings.TrimSpace(in.Title); t != "" && t != cur.Title {
		return true, nil
	}
	if sameText(in.Body) == "" {
		return false, nil
	}
	sub := Subject(conv.Project{ID: p.ID}, cur.Number)
	old, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	return sameText(in.Body) != sameText(old), nil
}

// mayRewrite frena una versión que además reescribe lo que la moderación dejó fijo.
func (s *Service) mayRewrite(ctx context.Context, p store.Project, u store.User, cur Proposal, in Input) error {
	changes, err := s.rewrites(ctx, p, cur, in)
	if err != nil || !changes {
		return err
	}
	return s.guard(ctx, Subject(conv.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}, cur.Number), convActor(u), true)
}
