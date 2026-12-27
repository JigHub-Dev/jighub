package proposals

// Eliminar un título anterior de una propuesta, para una clave escrita en el título por error. Es el mecanismo de los issues
// (issues/purga.go, DECISIONES D28): las mismas personas, el título vigente no se elimina (primero se cambia), lo que la
// moderación guarda, se guarda, y el de otra persona pide una segunda (D111). Como en los issues, está siempre disponible:
// JIGHUB_PURGA solo apaga el borrado automático (D25).
//
// No alcanza a jig, que no se reescribe. jighub ya no copia allí el título (el propósito del tronco, los motivos y las notas solo
// nombran «propuesta #n»), pero lo que escribió antes lo sigue llevando: el propósito del tronco `propuesta/N` y el motivo y las
// notas de sus @N. La página lo dice antes de eliminar (TitleInJig).

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/purgados"
	"jighub/internal/store"
)

// ErrCurrentTitle: ese es el título que tiene ahora la propuesta.
var ErrCurrentTitle = issues.ErrCurrentTitle

// OldTitle es un título anterior que sigue guardado, como el de un issue.
type OldTitle = issues.OldTitle

var titleFields = [...]string{"from", "to"}

// OldTitles son los títulos anteriores distintos de una propuesta, en el orden en que aparecen. Quien llama ya comprobó que
// quien mira puede eliminarlos (CanPurgeTitles).
func (s *Service) OldTitles(ctx context.Context, p store.Project, number int) ([]OldTitle, error) {
	row, err := s.titleRow(ctx, p, number)
	if err != nil {
		return nil, err
	}
	sub := Subject(conv.Project{ID: p.ID}, number)
	events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{"": true, row.Title: true}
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

// CanPurgeTitles dice si who puede eliminar títulos anteriores: quien modera o quien abrió la propuesta (de un agente, quien
// responde hoy por él y puede leer el proyecto, conv.Wrote). Lo que guarda la moderación es de cada título (keptTitles).
func (s *Service) CanPurgeTitles(ctx context.Context, p store.Project, number int, who conv.Purger) (bool, error) {
	own, _, err := s.titleWriter(ctx, p, number, who.UserID)
	if err != nil {
		return false, err
	}
	return conv.MayPurge(conv.PurgeFacts{Moderator: who.Moderator, Own: own}) != conv.PurgeNever, nil
}

// OpenedBy dice si userID cuenta como quien abrió la propuesta (conv.Wrote).
func (s *Service) OpenedBy(ctx context.Context, p store.Project, number int, userID uuid.UUID) (bool, error) {
	own, _, err := s.titleWriter(ctx, p, number, userID)
	return own, err
}

// KeptTitles son los títulos anteriores que quien mira no puede eliminar, con las reglas de un issue (issues.KeptTitles).
func (s *Service) KeptTitles(ctx context.Context, p store.Project, number int, who conv.Purger) (map[string]bool, error) {
	own, _, err := s.titleWriter(ctx, p, number, who.UserID)
	if err != nil {
		return nil, err
	}
	sub := Subject(conv.Project{ID: p.ID}, number)
	// Fuera de la transacción, como pide conv.TitleHoldOf.
	if _, err := s.conv.EnsureDescriptionID(ctx, sub); err != nil {
		return nil, err
	}
	var out map[string]bool
	err = s.inTx(ctx, func(ctx context.Context, q store.Querier) error {
		row, events, err := lockTitles(ctx, q, p, number)
		if err != nil {
			return err
		}
		out, _, err = s.keptTitles(ctx, q, row, events, who, own)
		return err
	})
	return out, err
}

// lockTitles bloquea, hasta que acabe la transacción de q, la propuesta y sus cambios de título: con la fila bloqueada no entra
// otro cambio de título entre mirar lo guardado y eliminar.
func lockTitles(ctx context.Context, q store.Querier, p store.Project, number int) (store.Proposal, []store.ConvEvent, error) {
	row, err := q.GetProposalForUpdate(ctx, store.GetProposalForUpdateParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, nil, conv.ErrNotFound
	}
	if err != nil {
		return row, nil, err
	}
	sub := Subject(conv.Project{ID: p.ID}, number)
	events, err := q.LockRenamedEvents(ctx, store.LockRenamedEventsParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	return row, events, err
}

// keptTitles es KeptTitles dentro de la transacción q, con lo que dio lockTitles; own dice si who abrió la propuesta. Devuelve
// además lo que la moderación guarda de la descripción.
func (s *Service) keptTitles(ctx context.Context, q store.Querier, row store.Proposal, events []store.ConvEvent, who conv.Purger, own bool) (map[string]bool, conv.TitleHold, error) {
	sub := Subject(conv.Project{ID: row.ProjectID}, int(row.Number))
	hold, err := s.conv.TitleHoldOf(ctx, q.(*store.Queries), sub, events, who.UserID) // inTx entrega *store.Queries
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
	owners, err := conv.NewOwners(ctx, q, row.AuthorID, row.AuthorName, who.UserID)
	if err != nil {
		return nil, hold, err
	}
	return out, hold, issues.KeepBeforeModeration(ctx, out, events, owners)
}

// InJig es dónde puede seguir en jig un título de la propuesta, que eliminarlo en jighub no quita: el @N de la unión, el propósito
// y los cambios de su tronco o una unión que espera aprobación. Solo lo lleva lo escrito cuando jighub aún copiaba los títulos.
type InJig struct {
	Merged  uint64
	Trunk   string
	Waiting bool
}

// TitleInJig dice qué hay en jig de la propuesta, para avisarlo antes de eliminar un título. No distingue lo que lleva el título de
// lo escrito sin él: el aviso lo dice como posibilidad.
func (s *Service) TitleInJig(ctx context.Context, p store.Project, number int) (InJig, error) {
	var out InJig
	row, err := s.titleRow(ctx, p, number)
	if err != nil {
		return out, err
	}
	if row.MergedTx != nil {
		out.Merged = uint64(*row.MergedTx)
		return out, nil
	}
	trunk, found, err := s.trunkRowOf(ctx, row.ID)
	if err != nil {
		return out, err
	}
	if found {
		out.Trunk = trunk.Name
	}
	out.Waiting = row.PendingApproval != nil
	return out, nil
}

func (s *Service) titleRow(ctx context.Context, p store.Project, number int) (store.Proposal, error) {
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Proposal{}, conv.ErrNotFound
	}
	return row, err
}

// titleWriter dice si userID cuenta como quien abrió la propuesta y, si la abrió un agente, su nombre. Se pregunta fuera de
// toda transacción (ver conv.Wrote).
func (s *Service) titleWriter(ctx context.Context, p store.Project, number int, userID uuid.UUID) (bool, string, error) {
	row, err := s.titleRow(ctx, p, number)
	if err != nil {
		return false, "", err
	}
	name := ""
	if row.AuthorKind == "agent" {
		name = row.AuthorName
	}
	agent, err := s.conv.AgentOf(ctx, row.AuthorID)
	if err != nil {
		return false, "", err
	}
	if agent != nil {
		name = agent.Handle
	}
	wrote, err := s.conv.Wrote(ctx, p.ID, userID, row.AuthorID, agent)
	return wrote, name, err
}

// PurgeTitle elimina el título anterior que aparece en el campo field del cambio event: de los «renamed» que lo repiten, de los
// avisos y eventos de la propuesta, de la marca de «propuesta unida», de las entregas de webhook guardadas y de las copias que
// jighub guardó del motivo de sus @N (también en los resúmenes de versiones) y de sus reversiones. Devuelve a la cuota de quien
// pagó cada cambio lo que se le cobró (si esa cuenta ya no está, a nadie). PurgedVersion.Rev es el número del cambio. Si la
// propuesta es de otra persona hace falta una segunda (conv.MayPurge): sin ella anota la petición y devuelve *conv.PurgePending.
func (s *Service) PurgeTitle(ctx context.Context, p store.Project, number int, event int64, field string, who conv.Purger) (conv.PurgedVersion, error) {
	var out conv.PurgedVersion
	if field != "from" && field != "to" {
		return out, conv.ErrNotFound
	}
	// Quién abrió la propuesta se averigua antes de abrir la transacción (conv.Wrote).
	own, agent, err := s.titleWriter(ctx, p, number, who.UserID)
	if err != nil {
		return out, err
	}
	if conv.MayPurge(conv.PurgeFacts{Moderator: who.Moderator, Own: own}) == conv.PurgeNever {
		return out, conv.ErrNotAllowed
	}
	described, err := s.conv.EnsureDescriptionID(ctx, Subject(conv.Project{ID: p.ID}, number))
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
	err = s.inTx(ctx, func(ctx context.Context, q store.Querier) error {
		pending = nil
		row, events, err := lockTitles(ctx, q, p, number)
		if err != nil {
			return err
		}
		renamed := make([]map[string]any, len(events))
		title, found := "", false
		for i, e := range events {
			if err := json.Unmarshal(e.Data, &renamed[i]); err != nil {
				return err
			}
			if e.ID != event {
				continue
			}
			if done, _ := renamed[i][field+"_purged"].(bool); done {
				return conv.ErrPurged
			}
			title, _ = renamed[i][field].(string)
			found = title != ""
		}
		if !found {
			return conv.ErrNotFound
		}
		if title == row.Title {
			return ErrCurrentTitle
		}
		kept, hold, err := s.keptTitles(ctx, q, row, events, who, own)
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
		first, at, err := issues.FirstTitle(events, title)
		if err != nil {
			return err
		}
		ask.Target = conv.TitleTarget("proposal", number, first, at)
		var askedBy string
		if !own {
			facts := conv.PurgeFacts{Moderator: who.Moderator, Held: hold.Held, Reported: hold.Reported}
			askedBy, pending, err = s.conv.SecondPerson(ctx, q.(*store.Queries), ask, who, facts) // inTx entrega *store.Queries
			if err != nil || pending != nil {
				return err // con la petición pendiente no se elimina, pero queda guardada
			}
		} else if err := q.CloseTargetPurgeRequests(ctx, store.CloseTargetPurgeRequestsParams{ProjectID: p.ID, Target: ask.Target}); err != nil {
			return err
		}
		// Cuándo estuvo puesto, para la lista de lo eliminado: antes de quitarlo de los eventos.
		gone, err := purgados.TitleEntries(purgados.ProposalTitle, p.ID, number, row.CreatedAt.Time, row.Title, events, title)
		if err != nil {
			return err
		}
		paid, err := dropTitle(ctx, q, events, title)
		if err != nil {
			return err
		}
		if err := scrubTitleCopies(ctx, q, p.ID, number, title); err != nil {
			return err
		}
		out = conv.PurgedVersion{Rev: int(event), Bytes: len(title), Agent: agent, AskedBy: askedBy}
		for _, by := range paid {
			payer, err := q.GetUser(ctx, by)
			if err != nil {
				return err
			}
			if payer.DeletedAt.Valid {
				continue
			}
			if err := s.conv.ReleaseIn(ctx, q.(*store.Queries), p.ID, by, len(title)); err != nil { // inTx entrega *store.Queries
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

// noticePattern casa con un aviso de la propuesta n que termina en title, en el hueco donde avisos.go y stale.go lo ponen:
// «@quien propone: título» («proposes», en inglés) o «… #n título». «La propuesta #n …» no lleva título. \1 es lo que va delante.
func noticePattern(n, title string) string {
	return `^(?!La propuesta #)(@[^#]* (?:propone|proposes): |(?!@[^#]* (?:propone|proposes): )[^#]*#` + n + ` )` + regexp.QuoteMeta(title) + `$`
}

// motivePattern casa con title dentro del motivo que merge.go y troncos.go escriben: al principio (o tras el «@N » de un
// aviso de land), seguido de la marca de jighub y de «(propuesta #n». \1 es lo que va delante y \2 lo que sigue.
func motivePattern(n, title string) string {
	return `^(@[0-9]+ )?` + regexp.QuoteMeta(title) + `( (?:\[jh-[0-9a-f]+\])? *\(propuesta #` + n + `(?: de @|, versión ))`
}

// scrubTitleCopies quita title de lo que se guardó al avisar de la propuesta y de sus @N. Lo ya enviado (correos, webhooks)
// no se recoge.
func scrubTitleCopies(ctx context.Context, q store.Querier, project uuid.UUID, number int, title string) error {
	n := strconv.Itoa(number)
	subject, notice := subjectOf(int32(number)), noticePattern(n, title)
	if err := q.ScrubProposalTitleNotices(ctx, store.ScrubProposalTitleNoticesParams{ProjectID: project, Subject: subject, Pattern: notice}); err != nil {
		return err
	}
	if err := q.ScrubProposalTitleEvents(ctx, store.ScrubProposalTitleEventsParams{ProjectID: project, Subject: subject, Pattern: notice}); err != nil {
		return err
	}
	if err := q.ScrubProposalTitleMarks(ctx, store.ScrubProposalTitleMarksParams{ProjectID: project, Ref: "#" + n, Title: title}); err != nil {
		return err
	}
	if err := q.ScrubProposalTitleBatches(ctx, store.ScrubProposalTitleBatchesParams{ProjectID: project, Number: int32(number), Title: title}); err != nil {
		return err
	}
	if err := q.ScrubProposalTitleDeliveries(ctx, store.ScrubProposalTitleDeliveriesParams{ProjectID: project, Number: n, Title: title}); err != nil {
		return err
	}
	if err := q.ScrubProposalSubjectTitleDeliveries(ctx, store.ScrubProposalSubjectTitleDeliveriesParams{ProjectID: project, Number: n, Title: title}); err != nil {
		return err
	}
	// Una propuesta unida o retenida por una zona entró en jig con el título en el motivo.
	motive := motivePattern(n, title)
	lands, err := q.ListProposalMotives(ctx, store.ListProposalMotivesParams{ProjectID: project, Pattern: motive})
	if err != nil {
		return err
	}
	if err := q.ScrubProposalMotiveIndex(ctx, store.ScrubProposalMotiveIndexParams{ProjectID: project, Pattern: motive}); err != nil {
		return err
	}
	if err := q.ScrubProposalMotiveEvents(ctx, store.ScrubProposalMotiveEventsParams{ProjectID: project, Pattern: motive}); err != nil {
		return err
	}
	if err := q.ScrubProposalMotiveNotices(ctx, store.ScrubProposalMotiveNoticesParams{ProjectID: project, Pattern: motive}); err != nil {
		return err
	}
	if err := q.ScrubProposalMotiveReleases(ctx, store.ScrubProposalMotiveReleasesParams{ProjectID: project, Pattern: motive}); err != nil {
		return err
	}
	for _, field := range []string{"motive", "summary"} { // land y aprobación; reversión
		if err := q.ScrubProposalMotiveDeliveries(ctx, store.ScrubProposalMotiveDeliveriesParams{ProjectID: project, Field: field, Pattern: motive}); err != nil {
			return err
		}
	}
	for _, land := range lands {
		if err := scrubReversions(ctx, q, project, land.Tx, land.Motive, title); err != nil {
			return err
		}
	}
	return nil
}

// revertedMotiveBytes es a lo que jig recorta el motivo del @N revertido en el aviso de su reversión (jig-server
// verify/notices.rs, MOTIVE_BYTES).
const revertedMotiveBytes = 200

// jigClip recorta como jig (verify/state.rs, clip): hasta max bytes, sin partir un carácter, y «…».
func jigClip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max] + "…"
}

// withoutTitle es head, un principio de un motivo que empieza por title, sin el título o el trozo que quede de él.
func withoutTitle(head, title string) string {
	return "(título eliminado)" + head[min(len(head), len(title)):] // idioma: no (se guarda en la base)
}

// scrubReversions quita title de lo que dejaron las reversiones del @tx, que entró con motive. Donde el motivo va entero ya lo
// quita motivePattern; recortado puede no quedar «(propuesta #n» y un título largo ni siquiera entero, así que se reconoce por
// el @N revertido y por ser un principio de su motivo: no alcanza a otra propuesta cuyo título empiece igual.
func scrubReversions(ctx context.Context, q store.Querier, project uuid.UUID, tx int64, motive, title string) error {
	if !strings.HasPrefix(motive, title+" ") {
		return nil
	}
	num := strconv.FormatInt(tx, 10)
	// El aviso, su evento y sus entregas empiezan con el motivo recortado.
	if cut := jigClip(motive, revertedMotiveBytes); cut != motive {
		subject, clean := "@"+num, withoutTitle(strings.TrimSuffix(cut, "…"), title)+"…"
		if err := q.ScrubRevertedNotices(ctx, store.ScrubRevertedNoticesParams{ProjectID: project, Subject: subject, Cut: cut, Clean: clean}); err != nil {
			return err
		}
		if err := q.ScrubRevertedEvents(ctx, store.ScrubRevertedEventsParams{ProjectID: project, Subject: subject, Cut: cut, Clean: clean}); err != nil {
			return err
		}
		if err := q.ScrubRevertedDeliveries(ctx, store.ScrubRevertedDeliveriesParams{ProjectID: project, Tx: num, Cut: cut, Clean: clean}); err != nil {
			return err
		}
	}
	// El motivo de la reversión del verificador, «revertido: … (@N: motivo)», recortado entero a 300 bytes (verify/runner.rs).
	reverts, err := q.ListRevertMotives(ctx, store.ListRevertMotivesParams{ProjectID: project, OfTx: tx})
	if err != nil {
		return err
	}
	for _, r := range reverts {
		marker := "(@" + num + ": "
		before, rest, found := strings.Cut(r.Motive, marker)
		if !found {
			continue
		}
		head, cut := strings.CutSuffix(rest, "…")
		if !cut {
			head = strings.TrimSuffix(rest, ")")
		}
		if head == "" || !strings.HasPrefix(motive, head) {
			continue
		}
		clean := before + marker + withoutTitle(head, title) + rest[len(head):]
		if err := q.SetTrunkMotive(ctx, store.SetTrunkMotiveParams{ProjectID: project, Tx: r.Tx, Motive: clean}); err != nil {
			return err
		}
	}
	return nil
}

// dropTitle quita title de los «renamed» events y devuelve a quién se le cobró cada vez que se puso sin subir una versión
// (Rewrite).
func dropTitle(ctx context.Context, q store.Querier, events []store.ConvEvent, title string) ([]uuid.UUID, error) {
	var paid []uuid.UUID
	for _, e := range events {
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return nil, err
		}
		changed := false
		if t, _ := data["to"].(string); t == title && e.ChargedTo != nil {
			paid = append(paid, *e.ChargedTo)
		}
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
			return nil, err
		}
		if err := q.SetEventData(ctx, store.SetEventDataParams{ID: e.ID, Data: b}); err != nil {
			return nil, err
		}
	}
	return paid, nil
}

// ReapplyTitle vuelve a eliminar, en una base restaurada, el título que dice la línea e de la lista de lo eliminado
// (issues.ReapplyTitle). Solo lo llama el arranque.
func (s *Service) ReapplyTitle(ctx context.Context, p store.Project, e purgados.Entry) error {
	return s.inTx(ctx, func(ctx context.Context, q store.Querier) error {
		number := int(e.Number)
		row, events, err := lockTitles(ctx, q, p, number)
		if errors.Is(err, conv.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		title, err := purgados.TitleOf(e, row.CreatedAt.Time, row.Title, events)
		if err != nil || title == "" {
			return err
		}
		if title == row.Title {
			if err := q.ReapplyProposalTitle(ctx, store.ReapplyProposalTitleParams{ProjectID: p.ID, Number: row.Number, Title: purgados.TitlePlaceholder}); err != nil {
				return err
			}
		}
		if _, err := dropTitle(ctx, q, events, title); err != nil {
			return err
		}
		return scrubTitleCopies(ctx, q, p.ID, number, title)
	})
}

// ReapplyContent es lo mismo para el contenido de una versión que se borró en Ajustes → Espacio. Como al borrarlo, la
// propuesta no queda abierta.
func (s *Service) ReapplyContent(ctx context.Context, e purgados.Entry) error {
	return s.inTx(ctx, func(ctx context.Context, q store.Querier) error {
		if err := q.ReapplyCloseEmptied(ctx, store.ReapplyCloseEmptiedParams{ClosedBy: "restauración", RevisionID: e.ID}); err != nil { // idioma: no (se guarda en la base)
			return err
		}
		if err := q.ReapplyCloseEmptiedTrunk(ctx, e.ID); err != nil {
			return err
		}
		if e.Kind == purgados.Entered {
			_, err := q.PurgeEnteredContent(ctx, e.ID)
			return err
		}
		if _, err := q.DeleteProposalContent(ctx, []uuid.UUID{e.ID}); err != nil {
			return err
		}
		return q.EmptyProposalRevisions(ctx, []uuid.UUID{e.ID})
	})
}
