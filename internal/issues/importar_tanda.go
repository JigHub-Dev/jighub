package issues

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Lo de Import, para muchos issues que aún no están: una transacción y una sentencia por tabla. Cada fila pasa por los mismos
// disparadores, restricciones y políticas que escrita de una en una; lo que aquí se decide de otra forma, Import lo decide igual.

// errImportText es un texto que no puede ir en una tanda: en JSON cambiaría sin avisar.
var errImportText = errors.New("texto no válido en una tanda de importación") // idioma: no: la tanda se repite uno a uno

// Las filas de cada sentencia (internal/store/queries/importar.sql).
type (
	tandaIssue struct {
		Number      int32      `json:"number"`
		Title       string     `json:"title"`
		Kind        string     `json:"kind"`
		State       string     `json:"state"`
		CloseReason *string    `json:"close_reason"`
		AuthorName  string     `json:"author_name"`
		MilestoneID *uuid.UUID `json:"milestone_id"`
		CreatedAt   time.Time  `json:"created_at"`
		UpdatedAt   time.Time  `json:"updated_at"`
		LastComment *time.Time `json:"last_comment"`
		ClosedAt    *time.Time `json:"closed_at"`
		ClosedBy    *string    `json:"closed_by"`
		Status      string     `json:"status"`
		Locked      bool       `json:"locked"`
		LockReason  string     `json:"lock_reason"`
		TypeID      *uuid.UUID `json:"type_id"`
		Estimate    *int32     `json:"estimate"`
		DueOn       *string    `json:"due_on"`
		DueQuiet    *string    `json:"due_quiet"`
	}
	tandaDescription struct {
		ID         uuid.UUID `json:"id"`
		Body       string    `json:"body"`
		AuthorName string    `json:"author_name"`
		CreatedAt  time.Time `json:"created_at"`
	}
	tandaImport struct {
		SourceNumber    int32     `json:"source_number"`
		IssueNumber     int32     `json:"issue_number"`
		SourceUpdatedAt time.Time `json:"source_updated_at"`
		ImportedBy      string    `json:"imported_by"`
		Pending         bool      `json:"pending"`
	}
	tandaEvent struct {
		SubjectKey string          `json:"subject_key"`
		Kind       string          `json:"kind"`
		ActorName  string          `json:"actor_name"`
		Data       json.RawMessage `json:"data"`
		CreatedAt  time.Time       `json:"created_at"`
	}
	tandaLabel struct {
		LabelID    uuid.UUID `json:"label_id"`
		SubjectKey string    `json:"subject_key"`
		AppliedBy  string    `json:"applied_by"`
	}
	tandaAssignee struct {
		IssueID    uuid.UUID `json:"issue_id"`
		Name       string    `json:"name"`
		Kind       string    `json:"kind"`
		UserID     uuid.UUID `json:"user_id"`
		AssignedBy string    `json:"assigned_by"`
	}
	tandaComment struct {
		ID         uuid.UUID `json:"id"`
		SubjectKey string    `json:"subject_key"`
		AuthorName string    `json:"author_name"`
		Body       string    `json:"body"`
		CreatedAt  time.Time `json:"created_at"`
	}
	tandaCommentImport struct {
		SourceNumber    int32     `json:"source_number"`
		SourceCommentID int64     `json:"source_comment_id"`
		CommentID       uuid.UUID `json:"comment_id"`
	}
)

// toMicros es t como lo guarda la base: en microsegundos.
func toMicros(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func dateText(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(time.DateOnly)
	return &s
}

// jsonOK dice si los textos de in llegan a la base tal cual yendo en JSON.
func jsonOK(in ImportInput) bool {
	ok := utf8.ValidString(in.Source) && utf8.ValidString(in.Title) && utf8.ValidString(in.Body) && utf8.ValidString(in.Author) &&
		utf8.ValidString(in.ClosedBy) && utf8.ValidString(in.By)
	for _, c := range in.Comments {
		ok = ok && utf8.ValidString(c.Author) && utf8.ValidString(c.Body)
	}
	return ok
}

// readyImport es un issue de la tanda con lo que se resuelve antes de escribir.
type readyImport struct {
	at        int // posición en la entrada
	in        ImportInput
	title     string
	labels    []uuid.UUID
	milestone *uuid.UUID
	typeID    *uuid.UUID
}

// ImportNewBatch guarda de una vez issues de origen que aún no están, con lo mismo que Import deja uno a uno. res y errs van en
// el orden de in: errs[i] dice que ese no entró por algo suyo (sin título, una etiqueta que no se pudo crear). err dice que la
// tanda no entró entera —un texto que la base no admite, un tope, otra importación a la vez— y entonces no se guardó ningún
// issue: quien llama los pasa de uno en uno a Import, que dice cuál es.
func (s *Service) ImportNewBatch(ctx context.Context, p conv.Project, in []ImportInput) (res []ImportResult, errs []error, err error) {
	res, errs = make([]ImportResult, len(in)), make([]error, len(in))
	var ready []readyImport
	var labelNames map[string]uuid.UUID
	var types []Type
	typesRead := false
	milestones := map[string]*uuid.UUID{}
	for i, one := range in {
		if !jsonOK(one) {
			return nil, nil, errImportText
		}
		r := readyImport{at: i, in: one}
		if r.title, errs[i] = tidyImport(&r.in); errs[i] != nil {
			continue
		}
		if len(one.Labels) > 0 {
			if labelNames == nil {
				if labelNames, err = s.labels.IDs(ctx, p); err != nil {
					return nil, nil, err
				}
			}
			if r.labels, errs[i] = s.importLabelsNamed(ctx, p, one.Labels, labelNames); errs[i] != nil {
				continue
			}
		}
		if m := one.Milestone; m != nil {
			id, seen := milestones[m.Title]
			if !seen {
				if id, errs[i] = s.importMilestoneID(ctx, p, m, one.By); errs[i] != nil {
					continue
				}
				milestones[m.Title] = id
			}
			r.milestone = id
		}
		if said := CleanTypeName(one.Type); said != "" {
			if !typesRead {
				if types, err = s.Types(ctx, p.OrgID); err != nil {
					return nil, nil, err
				}
				typesRead = true
			}
			if t, ok := MatchType(types, said); ok {
				r.typeID = &t.ID
			} else {
				res[i].UnknownType = said
			}
		}
		ready = append(ready, r)
	}
	if len(ready) == 0 {
		return res, errs, nil
	}

	// Cada nombre asignado se busca una vez por tanda.
	users := map[string]*store.User{}
	for _, r := range ready {
		for _, h := range r.in.Assignees {
			if _, seen := users[h]; seen {
				continue
			}
			u, err := s.q.AssigneeUser(ctx, h)
			switch {
			case err == nil:
				users[h] = &u
			case errors.Is(err, pgx.ErrNoRows):
				users[h] = nil
			default:
				return nil, nil, err
			}
		}
	}

	numbers := make([]int, len(ready))
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		return s.writeBatch(ctx, q, p, ready, users, numbers)
	})
	if err != nil {
		return nil, nil, err
	}
	for k, r := range ready {
		out := &res[r.at]
		out.Number, out.Created, out.Changed = numbers[k], true, true
		for _, c := range r.in.Comments {
			if strings.TrimSpace(c.Body) != "" {
				out.NewComments++
			}
		}
	}
	return res, errs, nil
}

// writeBatch escribe la tanda y deja en numbers el número de cada issue.
func (s *Service) writeBatch(ctx context.Context, q *store.Queries, p conv.Project, ready []readyImport, users map[string]*store.User, numbers []int) error {
	last, err := q.NextProjectNumbers(ctx, store.NextProjectNumbersParams{ProjectID: p.ID, Count: int32(len(ready))})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrImporting
	} else if err != nil {
		return err
	}
	source := ready[0].in.Source
	now := time.Now()
	var (
		issues       []tandaIssue
		keys         []string
		imports      []tandaImport
		events       []tandaEvent
		applied      []tandaLabel
		comments     []tandaComment
		fromSource   []tandaCommentImport
		descriptions []tandaDescription
		stored       int // lo importado suma al texto del proyecto
	)
	for k, r := range ready {
		in := r.in
		if in.Source != source {
			return errors.New("una tanda es de un solo origen") // idioma: no: fallo de programación
		}
		n := int(last) - len(ready) + 1 + k
		numbers[k] = n
		key := Subject(p, n).Key
		keys = append(keys, key)
		sh := shapeImport(in)
		row := tandaIssue{Number: int32(n), Title: r.title, Kind: sh.kind, State: "open", AuthorName: in.Author, MilestoneID: r.milestone,
			CreatedAt: toMicros(in.CreatedAt), UpdatedAt: toMicros(sh.updated), Status: sh.column, TypeID: r.typeID}
		if !in.Open {
			at := toMicros(sh.closedAt)
			row.State, row.CloseReason, row.ClosedAt, row.ClosedBy = "closed", &sh.reason, &at, &sh.closedBy
			data, err := json.Marshal(map[string]any{"reason": in.Reason})
			if err != nil {
				return err
			}
			events = append(events, tandaEvent{SubjectKey: key, Kind: "closed", ActorName: sh.closedBy, Data: data, CreatedAt: at})
		}
		if in.Locked {
			row.Locked = true
			if has(LockReasons, in.LockReason) {
				row.LockReason = in.LockReason
			}
		}
		if e := in.Estimate; e != nil && *e >= 0 && *e <= MaxEstimate {
			row.Estimate = e
		}
		if due, err := ParseDue(in.Due); err == nil && due.Valid {
			row.DueOn, row.DueQuiet = dateText(due), dateText(QuietDue(due, now))
		}
		stored += len(r.title) + len(in.Body)
		for _, c := range in.Comments {
			if strings.TrimSpace(c.Body) == "" {
				continue
			}
			at := toMicros(c.CreatedAt)
			if row.LastComment == nil || at.After(*row.LastComment) {
				row.LastComment = &at
			}
			id := uuid.New()
			comments = append(comments, tandaComment{ID: id, SubjectKey: key, AuthorName: c.Author, Body: c.Body, CreatedAt: at})
			fromSource = append(fromSource, tandaCommentImport{SourceNumber: int32(in.SourceNumber), SourceCommentID: c.SourceID, CommentID: id})
			stored += len(c.Body)
		}
		issues = append(issues, row)
		imports = append(imports, tandaImport{SourceNumber: int32(in.SourceNumber), IssueNumber: int32(n), SourceUpdatedAt: toMicros(in.SourceUpdated), ImportedBy: in.By, Pending: in.Pending})
		for _, id := range r.labels {
			applied = append(applied, tandaLabel{LabelID: id, SubjectKey: key, AppliedBy: in.Author})
		}
	}

	rows, err := json.Marshal(issues)
	if err != nil {
		return err
	}
	// El texto de búsqueda se llena una vez al final, en esta misma transacción.
	if err := q.DeferIssueSearch(ctx); err != nil {
		return err
	}
	saved, err := q.InsertImportedIssues(ctx, store.InsertImportedIssuesParams{ProjectID: p.ID, Rows: rows})
	if err != nil {
		return err
	}
	ids := make(map[int]uuid.UUID, len(saved))
	for _, r := range saved {
		ids[int(r.Number)] = r.ID
	}
	if err := ensureScanState(ctx, q, p.ID); err != nil {
		return err
	}
	// La descripción se crea vacía y luego se escribe, como una a una: hay disparadores que miran ese cambio.
	made, err := q.EnsureIssueDescriptions(ctx, store.EnsureIssueDescriptionsParams{ProjectID: p.ID, Keys: keys})
	if err != nil {
		return err
	}
	byKey := make(map[string]uuid.UUID, len(made))
	for _, d := range made {
		byKey[d.SubjectKey] = d.ID
	}
	for k, r := range ready {
		descriptions = append(descriptions, tandaDescription{ID: byKey[strconv.Itoa(numbers[k])], Body: trimImported(r.in.Body), AuthorName: r.in.Author, CreatedAt: toMicros(r.in.CreatedAt)})
	}
	var assigned []tandaAssignee
	for k, r := range ready {
		for _, h := range r.in.Assignees {
			u := users[h]
			if u == nil {
				continue
			}
			kind := "person"
			if u.Kind == "agent" {
				kind = "agent"
			}
			assigned = append(assigned, tandaAssignee{IssueID: ids[numbers[k]], Name: u.Handle, Kind: kind, UserID: u.ID, AssignedBy: r.in.Author})
		}
	}
	if err := eachRows(descriptions, func(rows []byte) error { return q.SetImportedDescriptions(ctx, rows) }); err != nil {
		return err
	}
	if err := eachRows(imports, func(rows []byte) error {
		return q.InsertIssueImports(ctx, store.InsertIssueImportsParams{ProjectID: p.ID, Source: source, Rows: rows})
	}); err != nil {
		return err
	}
	if err := eachRows(events, func(rows []byte) error {
		return q.InsertImportedEvents(ctx, store.InsertImportedEventsParams{ProjectID: p.ID, Rows: rows})
	}); err != nil {
		return err
	}
	if err := eachRows(applied, func(rows []byte) error {
		return q.ApplyImportedLabels(ctx, store.ApplyImportedLabelsParams{ProjectID: p.ID, Rows: rows})
	}); err != nil {
		return err
	}
	if err := eachRows(assigned, func(rows []byte) error { return q.AssignImportedIssues(ctx, rows) }); err != nil {
		return err
	}
	if err := eachRows(comments, func(rows []byte) error {
		return q.InsertImportedComments(ctx, store.InsertImportedCommentsParams{ProjectID: p.ID, Rows: rows})
	}); err != nil {
		return err
	}
	if err := eachRows(fromSource, func(rows []byte) error {
		return q.InsertIssueImportComments(ctx, store.InsertIssueImportCommentsParams{ProjectID: p.ID, Source: source, Rows: rows})
	}); err != nil {
		return err
	}
	if err := q.FillIssueSearch(ctx, slices.Collect(maps.Values(ids))); err != nil {
		return err
	}
	return s.conv.StoredIn(ctx, q, p.ID, stored)
}

// eachRows escribe list en JSON; sin filas no hay sentencia.
func eachRows[T any](list []T, write func(rows []byte) error) error {
	if len(list) == 0 {
		return nil
	}
	rows, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return write(rows)
}

func int32s(in []int) []int32 {
	out := make([]int32, len(in))
	for i, n := range in {
		out[i] = int32(n)
	}
	return out
}

// KnownImports dice cuáles de esos números de origen ya se importaron.
func (s *Service) KnownImports(ctx context.Context, p conv.Project, source string, numbers []int) (map[int]bool, error) {
	got, err := s.q.ListKnownImports(ctx, store.ListKnownImportsParams{ProjectID: p.ID, Source: source, Numbers: int32s(numbers)})
	if err != nil {
		return nil, err
	}
	out := make(map[int]bool, len(got))
	for _, n := range got {
		out[int(n)] = true
	}
	return out, nil
}

// ImportedHere da, por número de origen, el número de aquí de los que se importaron y siguen en el proyecto.
func (s *Service) ImportedHere(ctx context.Context, p conv.Project, source string, numbers []int) (map[int]int, error) {
	out := map[int]int{}
	if len(numbers) == 0 {
		return out, nil
	}
	got, err := s.q.ListImportedHere(ctx, store.ListImportedHereParams{ProjectID: p.ID, Source: source, Numbers: int32s(numbers)})
	if err != nil {
		return nil, err
	}
	for _, r := range got {
		out[int(r.SourceNumber)] = int(r.IssueNumber)
	}
	return out, nil
}

// ImportedComment es un comentario importado: su id aquí y el número de su issue en el origen.
type ImportedComment struct {
	ID           uuid.UUID
	SourceNumber int
}

// ImportedComments da, por su id en el origen, los comentarios importados que se piden.
func (s *Service) ImportedComments(ctx context.Context, p conv.Project, source string, ids []int64) (map[int64]ImportedComment, error) {
	out := map[int64]ImportedComment{}
	if len(ids) == 0 {
		return out, nil
	}
	got, err := s.q.ListImportedCommentRefs(ctx, store.ListImportedCommentRefsParams{ProjectID: p.ID, Source: source, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, r := range got {
		out[r.SourceCommentID] = ImportedComment{ID: r.CommentID, SourceNumber: int(r.SourceNumber)}
	}
	return out, nil
}

// SettleImports es SettleImport para varios de un origen.
func (s *Service) SettleImports(ctx context.Context, p conv.Project, source string, numbers []int) error {
	if len(numbers) == 0 {
		return nil
	}
	return s.q.SettleIssueImports(ctx, store.SettleIssueImportsParams{ProjectID: p.ID, Source: source, Numbers: int32s(numbers)})
}
