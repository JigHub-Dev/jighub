package issues

// Eliminar un título anterior (DECISIONES D28): para una contraseña o una clave escrita en el título por error. El título
// vigente no se elimina: primero se cambia.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrCurrentTitle: ese es el título que tiene ahora el issue.
var ErrCurrentTitle = idioma.NuevoError(textos.IssuesETituloActual)

// OldTitle es un título anterior que sigue guardado. Event y Field («from» o «to») dicen en qué cambio aparece.
type OldTitle struct {
	Event int64
	Field string
	Title string
	By    string
	At    time.Time
}

var titleFields = [...]string{"from", "to"}

// OldTitles son los títulos anteriores distintos de un issue, en el orden en que aparecen. Quien llama ya comprobó que quien
// mira puede eliminarlos (CanPurgeTitles).
func (s *Service) OldTitles(ctx context.Context, p conv.Project, number int) ([]OldTitle, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return nil, err
	}
	sub := Subject(p, number)
	events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{"": true, i.Title: true}
	var out []OldTitle
	for _, e := range events {
		if e.Kind != "renamed" {
			continue
		}
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			continue
		}
		for _, f := range titleFields {
			t, _ := data[f].(string)
			if seen[t] {
				continue
			}
			seen[t] = true
			out = append(out, OldTitle{Event: e.ID, Field: f, Title: t, By: e.ActorName, At: e.CreatedAt.Time})
		}
	}
	return out, nil
}

// CanPurgeTitles dice si who puede eliminar títulos anteriores: quien modera o quien abrió el issue (de un agente, quien
// responde hoy por él y puede leer el proyecto, conv.Wrote).
func (s *Service) CanPurgeTitles(ctx context.Context, p conv.Project, number int, who conv.Purger) (bool, error) {
	ok, _, err := s.titleRight(ctx, p, number, who)
	return ok, err
}

// KeptTitles son los títulos anteriores que quien mira no puede eliminar. Quien abrió el issue, aun moderando: los de antes de
// que otra persona lo cambiara (aquí o en el issue del que vino) y, con la descripción reportada u oculta, ninguno. Quien
// modera, con la descripción así: aquellos en los que metió mano (conv.TitleHold).
func (s *Service) KeptTitles(ctx context.Context, p conv.Project, number int, who conv.Purger) (map[string]bool, error) {
	own, _, err := s.titleWriter(ctx, p, number, who.UserID)
	if err != nil {
		return nil, err
	}
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return nil, err
	}
	if _, err := s.conv.EnsureDescriptionID(ctx, Subject(p, number)); err != nil {
		return nil, err
	}
	var out map[string]bool
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		chain, _, err := lockTitles(ctx, q, p, number)
		if err != nil {
			return err
		}
		out, _, err = s.keptTitles(ctx, q, p, i, chain, who, own)
		return err
	})
	return out, err
}

// titleLink son los cambios de título de uno de los issues por los que pasó.
type titleLink struct {
	project uuid.UUID
	number  int
	events  []store.ConvEvent
}

// lockTitles bloquea, hasta que acabe la transacción de q, el issue y aquellos de los que vino, con sus cambios de título: un
// cambio de título a la vez (SetTitleAs) se guarda con su evento o espera. Devuelve también la fila del issue pedido.
func lockTitles(ctx context.Context, q *store.Queries, p conv.Project, number int) ([]titleLink, store.Issue, error) {
	var out []titleLink
	var first store.Issue
	project, num := p.ID, number
	for {
		row, err := q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: project, Number: int32(num)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, first, ErrNotFound
		}
		if err != nil {
			return nil, first, err
		}
		if len(out) == 0 {
			first = row
		}
		events, err := q.LockRenamedEvents(ctx, store.LockRenamedEventsParams{ProjectID: project, SubjectKind: "issue", SubjectKey: strconv.Itoa(num)})
		if err != nil {
			return nil, first, err
		}
		out = append(out, titleLink{project: project, number: num, events: events})
		from, err := q.GetIssueTransferTo(ctx, store.GetIssueTransferToParams{ToProjectID: project, ToNumber: int32(num)})
		if errors.Is(err, pgx.ErrNoRows) {
			return out, first, nil
		}
		if err != nil {
			return nil, first, err
		}
		project, num = from.FromProjectID, int(from.FromNumber)
	}
}

// keptTitles es KeptTitles dentro de la transacción q, con chain de lockTitles; own dice si who abrió el issue. Devuelve además
// lo que la moderación guarda de la descripción.
func (s *Service) keptTitles(ctx context.Context, q *store.Queries, p conv.Project, i Issue, chain []titleLink, who conv.Purger, own bool) (map[string]bool, conv.TitleHold, error) {
	var events []store.ConvEvent
	for _, l := range chain {
		events = append(events, l.events...)
	}
	hold, err := s.conv.TitleHoldOf(ctx, q, Subject(p, i.Number), events, who.UserID)
	if err != nil {
		return nil, hold, err
	}
	out := map[string]bool{}
	for _, e := range events {
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return nil, hold, err
		}
		for _, f := range titleFields {
			t, _ := data[f].(string)
			facts := conv.PurgeFacts{Moderator: who.Moderator, Own: own, Wrote: hold.Wrote[t], Held: hold.Held, Reported: hold.Reported}
			if t != "" && conv.MayPurge(facts) == conv.PurgeNever {
				out[t] = true
			}
		}
	}
	if !own {
		return out, hold, nil
	}
	owners, err := conv.NewOwners(ctx, q, i.AuthorID, i.Author.Name, who.UserID)
	if err != nil {
		return nil, hold, err
	}
	for _, l := range chain {
		if err := keepBeforeModeration(ctx, out, l.events, owners); err != nil {
			return nil, hold, err
		}
	}
	return out, hold, nil
}

// keepBeforeModeration marca en kept los títulos que había antes del último cambio de título hecho por otra persona.
func keepBeforeModeration(ctx context.Context, kept map[string]bool, events []store.ConvEvent, own conv.Owners) error {
	var renamed []map[string]any
	last := -1
	for _, e := range events {
		if e.Kind != "renamed" {
			continue
		}
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		mine, err := own.Has(ctx, nil, e.ActorName)
		if err != nil {
			return err
		}
		if !mine {
			last = len(renamed)
		}
		renamed = append(renamed, data)
	}
	for i := 0; i <= last; i++ {
		for _, f := range titleFields {
			if t, _ := renamed[i][f].(string); t != "" && (i < last || f == "from") {
				kept[t] = true
			}
		}
	}
	return nil
}

// titleRight es CanPurgeTitles sin mirar qué guarda la moderación (eso es de cada título, keptTitles).
func (s *Service) titleRight(ctx context.Context, p conv.Project, number int, who conv.Purger) (bool, string, error) {
	own, name, err := s.titleWriter(ctx, p, number, who.UserID)
	if err != nil {
		return false, "", err
	}
	return conv.MayPurge(conv.PurgeFacts{Moderator: who.Moderator, Own: own}) != conv.PurgeNever, name, nil
}

// Opened dice si userID cuenta como quien abrió el issue (conv.Wrote).
func (s *Service) Opened(ctx context.Context, p conv.Project, number int, userID uuid.UUID) (bool, error) {
	wrote, _, err := s.titleWriter(ctx, p, number, userID)
	return wrote, err
}

func (s *Service) titleWriter(ctx context.Context, p conv.Project, number int, userID uuid.UUID) (bool, string, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return false, "", err
	}
	name := ""
	if i.Author.Kind == "agent" {
		name = i.Author.Name
	}
	agent, err := s.conv.AgentOf(ctx, i.AuthorID)
	if err != nil {
		return false, "", err
	}
	if agent != nil {
		name = agent.Handle
	}
	wrote, err := s.conv.Wrote(ctx, p.ID, userID, i.AuthorID, agent)
	return wrote, name, err
}

// PurgeTitle elimina de todas partes el título anterior que aparece en el campo field del cambio event: de los «renamed» que
// lo repiten, de los extractos de avisos del issue y de las entregas de webhook guardadas. Devuelve a la cuota de quien pagó
// cada vez que se puso (titlePayments; si esa cuenta ya no está, a nadie). PurgedVersion.Rev es el número del cambio. Si el issue
// es de otra persona hace falta una segunda (conv.MayPurge): sin ella anota la petición y devuelve *conv.PurgePending.
func (s *Service) PurgeTitle(ctx context.Context, p conv.Project, number int, event int64, field string, who conv.Purger) (conv.PurgedVersion, error) {
	var out conv.PurgedVersion
	if field != "from" && field != "to" {
		return out, ErrNotFound
	}
	// Quién abrió el issue se averigua antes de abrir la transacción (conv.Wrote).
	own, agent, err := s.titleWriter(ctx, p, number, who.UserID)
	if err != nil {
		return out, err
	}
	if conv.MayPurge(conv.PurgeFacts{Moderator: who.Moderator, Own: own}) == conv.PurgeNever {
		return out, conv.ErrNotAllowed
	}
	issue, err := s.Get(ctx, p, number)
	if err != nil {
		return out, err
	}
	described, err := s.conv.EnsureDescriptionID(ctx, Subject(p, number))
	if err != nil {
		return out, err
	}
	// La descripción es donde se reporta y a quien la escribió se le avisa. Quién puede confirmar se mira fuera de la transacción.
	ask := conv.PurgeAsk{}
	if !own {
		if ask.Text, err = s.conv.Comment(ctx, described); err != nil {
			return out, err
		}
		if ask.Approvers, err = s.conv.ApproversOf(ctx, ask.Text, who.UserID); err != nil {
			return out, err
		}
	}
	var pending *conv.PurgePending
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		pending = nil
		chain, row, err := lockTitles(ctx, q, p, number)
		if err != nil {
			return err
		}
		title, found := "", false
		for _, e := range chain[0].events {
			if e.ID != event {
				continue
			}
			data := map[string]any{}
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return err
			}
			title, _ = data[field].(string)
			if done, _ := data[field+"_purged"].(bool); done {
				return conv.ErrPurged
			}
			found = title != ""
		}
		if !found {
			return ErrNotFound
		}
		if title == row.Title {
			return ErrCurrentTitle
		}
		kept, hold, err := s.keptTitles(ctx, q, p, issue, chain, who, own)
		if err != nil {
			return err
		}
		if !own && hold.Reported {
			return conv.ErrReported
		}
		if kept[title] {
			return conv.ErrKept
		}
		// La petición es del título, venga por el cambio que venga: se anota con el primero donde aparece.
		first, at, err := firstSeen(chain[0].events, title)
		if err != nil {
			return err
		}
		ask.Target = conv.TitleTarget("issue", number, first, at)
		var askedBy string
		if !own {
			askedBy, pending, err = s.conv.SecondPerson(ctx, q, ask, who, conv.PurgeFacts{Moderator: who.Moderator, Held: hold.Held, Reported: hold.Reported})
			if err != nil || pending != nil {
				return err // con la petición pendiente no se elimina, pero queda guardada
			}
		} else if err := q.CloseTargetPurgeRequests(ctx, store.CloseTargetPurgeRequestsParams{ProjectID: p.ID, Target: ask.Target}); err != nil {
			return err
		}
		// A quién devolverle la cuota se mira antes de quitar el título de los eventos.
		payments, err := titlePayments(chain, p.ID, row.AuthorID, title)
		if err != nil {
			return err
		}
		// Cuándo estuvo puesto, para la lista de lo eliminado: antes de quitarlo de los eventos.
		var gone []purgados.Entry
		for _, l := range chain {
			link, err := q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: l.project, Number: int32(l.number)})
			if err != nil {
				return err
			}
			found, err := purgados.TitleEntries(purgados.IssueTitle, l.project, l.number, link.CreatedAt.Time, link.Title, l.events, title)
			if err != nil {
				return err
			}
			gone = append(gone, found...)
		}
		// Un issue que llegó por un traslado dejó el título también en la historia del de origen.
		for _, l := range chain {
			if err := scrubTitle(ctx, q, l.project, l.number, title); err != nil {
				return err
			}
		}
		out = conv.PurgedVersion{Rev: int(event), Bytes: len(title), Agent: agent, AskedBy: askedBy}
		for _, pay := range payments {
			payer, err := q.GetUser(ctx, pay.by)
			if err != nil {
				return err
			}
			if payer.DeletedAt.Valid {
				continue // la cuenta ya no está: a nadie
			}
			if err := s.conv.ReleaseIn(ctx, q, pay.project, pay.by, len(title)); err != nil {
				return err
			}
		}
		return s.conv.Purged.Record(ctx, q, gone...) // lo último antes de confirmar
	})
	if err == nil && pending != nil {
		if pending.New {
			s.conv.NotifyPurge(ctx, ask, who)
		}
		return conv.PurgedVersion{}, pending
	}
	return out, err
}

// titlePayment es una vez que se cobró un título: a qué cuenta y en qué proyecto.
type titlePayment struct{ project, by uuid.UUID }

// titlePayments son las veces que se cobró title: la de apertura, a quien abrió el issue (opener), y cada cambio que lo puso, a
// quien lo pagó (charged_to; de los anteriores a esa columna no se sabe y no se devuelven). chain va del issue pedido a su
// origen, que es donde está el título de apertura.
func titlePayments(chain []titleLink, project uuid.UUID, opener *uuid.UUID, title string) ([]titlePayment, error) {
	var out []titlePayment
	opening := true
	for i := len(chain) - 1; i >= 0; i-- {
		for _, e := range chain[i].events {
			data := map[string]any{}
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return nil, err
			}
			if opening && data["from"] == title && opener != nil {
				out = append(out, titlePayment{project: project, by: *opener})
			}
			opening = false
			if data["to"] == title && e.ChargedTo != nil {
				out = append(out, titlePayment{project: chain[i].project, by: *e.ChargedTo})
			}
		}
	}
	return out, nil
}

// firstSeen es el primer cambio y campo donde aparece title.
func firstSeen(events []store.ConvEvent, title string) (int64, string, error) {
	for _, e := range events {
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return 0, "", err
		}
		for _, f := range titleFields {
			if t, _ := data[f].(string); t == title {
				return e.ID, f, nil
			}
		}
	}
	return 0, "", ErrNotFound
}

// scrubTitle quita title de los cambios, avisos y entregas guardadas de un issue.
func scrubTitle(ctx context.Context, q *store.Queries, project uuid.UUID, number int, title string) error {
	// El de un issue convertido en discusión se copió al de la discusión.
	if err := q.ScrubDiscussionIssueTitle(ctx, store.ScrubDiscussionIssueTitleParams{ProjectID: project, Issue: int32(number), Title: title, Placeholder: purgados.TitlePlaceholder}); err != nil {
		return err
	}
	if err := q.ScrubTransferredDiscussionIssueTitle(ctx, store.ScrubTransferredDiscussionIssueTitleParams{ProjectID: project, Issue: int32(number), Title: title, Placeholder: purgados.TitlePlaceholder}); err != nil {
		return err
	}
	n := strconv.Itoa(number)
	events, err := q.LockRenamedEvents(ctx, store.LockRenamedEventsParams{ProjectID: project, SubjectKind: "issue", SubjectKey: n})
	if err != nil {
		return err
	}
	for _, e := range events {
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		changed := false
		for _, f := range titleFields {
			if t, _ := data[f].(string); t == title {
				delete(data, f)
				data[f+"_purged"] = true
				changed = true
			}
		}
		if !changed {
			continue
		}
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		if err := q.SetEventData(ctx, store.SetEventDataParams{ID: e.ID, Data: b}); err != nil {
			return err
		}
	}
	// Los avisos de asignado, cerrado o desbloqueado llevan el título como extracto.
	if err := q.ClearIssueNoticeExcerpts(ctx, store.ClearIssueNoticeExcerptsParams{ProjectID: project, SubjectKey: n}); err != nil {
		return err
	}
	if err := q.ScrubIssueTitleDeliveries(ctx, store.ScrubIssueTitleDeliveriesParams{ProjectID: project, Number: n, Title: title}); err != nil {
		return err
	}
	return q.ScrubSubjectTitleDeliveries(ctx, store.ScrubSubjectTitleDeliveriesParams{ProjectID: project, Number: n, Title: title})
}

// ReapplyTitle vuelve a eliminar, en una base restaurada, el título que dice la línea e de la lista de lo eliminado
// (internal/purgados), sin pedir la segunda persona: la firmó quien lo eliminó. Si allí todavía era el vigente queda
// «(título eliminado)». Lo que devolvió a la cuota no se vuelve a devolver: son bytes de un título. Solo lo llama el arranque.
func (s *Service) ReapplyTitle(ctx context.Context, p conv.Project, e purgados.Entry) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		number := int(e.Number)
		row, err := q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: p.ID, Number: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		sub := Subject(p, number)
		events, err := q.LockRenamedEvents(ctx, store.LockRenamedEventsParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		title, err := purgados.TitleOf(e, row.CreatedAt.Time, row.Title, events)
		if err != nil || title == "" {
			return err
		}
		if title == row.Title {
			if err := q.ReapplyIssueTitle(ctx, store.ReapplyIssueTitleParams{ProjectID: p.ID, Number: row.Number, Title: purgados.TitlePlaceholder}); err != nil {
				return err
			}
		}
		return scrubTitle(ctx, q, p.ID, number, title)
	})
}
