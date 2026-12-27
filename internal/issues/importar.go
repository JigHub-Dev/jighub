package issues

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Importar issues de otro sistema (GitHub y GitLab, por internal/issueimport). El servicio recibe el texto ya preparado y lo
// guarda con las fechas de origen, sin eventos ni avisos de lo que en el origen ya pasó. Reimportar no duplica: cada issue
// y cada comentario se reconocen por su número o id de origen (tablas issue_imports e issue_import_comments).

// ImportLabel es una etiqueta de origen.
type ImportLabel struct{ Name, Color, Description string }

// ImportMilestone es un hito de origen.
type ImportMilestone struct {
	Title, Description string
	Due                *time.Time
	Closed             bool
	// CreatedAt y ClosedAt son las fechas del origen; vacías, quedan las del momento de crearlo.
	CreatedAt time.Time
	ClosedAt  *time.Time
}

// ImportComment es un comentario de origen. Body ya lleva su nota de procedencia; Author es el nombre con que se muestra.
type ImportComment struct {
	SourceID  int64
	Author    string
	Body      string
	CreatedAt time.Time
}

// ImportInput es un issue de origen listo para guardar.
type ImportInput struct {
	Source        string // por ejemplo github.com/dueño/repo
	SourceNumber  int
	SourceUpdated time.Time
	Title         string
	Body          string // markdown ya neutralizado y con su nota al pie
	Author        string // nombre con que se muestra quien lo abrió en el origen
	Open          bool
	Reason        string // resolved | not_planned (si está cerrado)
	ClosedBy      string
	CreatedAt     time.Time
	ClosedAt      *time.Time
	Labels        []ImportLabel
	Milestone     *ImportMilestone
	Type          string   // nombre del tipo en el origen; se pone solo si la organización tiene uno que corresponda
	Assignees     []string // handles de jighub ya comprobados con MatchAssignees
	Estimate      *int32   // en puntos (0 a MaxEstimate); como el tipo, solo se pone si el issue no tiene una
	Due           string   // fecha límite AAAA-MM-DD; como el tipo, solo se pone si el issue no tiene una
	// Locked bloquea la conversación al abrirlo (LockReason, uno de LockReasons; otro queda sin motivo). En uno que ya
	// estaba no se toca: aquí pudieron abrirla.
	Locked     bool
	LockReason string
	// Kind (issue, pregunta o idea) y Column (todo, doing o review) solo valen al abrirlo; vacíos, issue y todo.
	Kind, Column string
	Comments     []ImportComment
	By           string // quién importó (handle), para el registro
	// Pending deja anotado que al issue le falta algo que se hace después de guardarlo (SettleImport lo quita).
	Pending bool
}

// ImportResult dice qué pasó con un issue.
type ImportResult struct {
	Number      int  // número en el proyecto
	Created     bool // se abrió un issue nuevo
	Changed     bool // ya existía y cambió algo (estado, comentarios, etiquetas…)
	NewComments int
	// UnknownType es el tipo que traía del origen y aquí no existe: el issue quedó sin tipo.
	UnknownType string
}

// ImportState es lo que ya se sabe de un issue de origen.
type ImportState struct {
	Known         bool
	Number        int
	SourceUpdated time.Time
	Comments      int
	// Moved: el issue se transfirió a otro proyecto; volver a importar aquí no toca el original (lo reabriría).
	Moved bool
	// Pending: una importación anterior lo guardó y no llegó a completarlo.
	Pending bool
}

// ImportStateOf dice si el issue de origen ya se importó, hasta qué cambio y con cuántos comentarios.
func (s *Service) ImportStateOf(ctx context.Context, p conv.Project, source string, number int) (ImportState, error) {
	r, err := s.q.GetIssueImport(ctx, store.GetIssueImportParams{ProjectID: p.ID, Source: source, SourceNumber: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportState{}, nil
	} else if err != nil {
		return ImportState{}, err
	}
	ids, err := s.q.ListImportedCommentIDs(ctx, store.ListImportedCommentIDsParams{ProjectID: p.ID, Source: source, SourceNumber: int32(number)})
	if err != nil {
		return ImportState{}, err
	}
	_, moved, err := s.MovedTo(ctx, p.ID, int(r.IssueNumber))
	if err != nil {
		return ImportState{}, err
	}
	return ImportState{Known: true, Number: int(r.IssueNumber), SourceUpdated: r.SourceUpdatedAt.Time, Comments: len(ids), Moved: moved, Pending: r.Pending}, nil
}

// SettleImport anota que al issue de origen ya no le falta nada por traer.
func (s *Service) SettleImport(ctx context.Context, p conv.Project, source string, number int) error {
	return s.q.SettleIssueImport(ctx, store.SettleIssueImportParams{ProjectID: p.ID, Source: source, SourceNumber: int32(number)})
}

// MatchAssignees separa a los asignados de origen: los que son un handle de jighub que participa en el proyecto o tiene
// acceso (se asignan) y los demás (quedan anotados en el texto). Un agente con cuenta también cuenta; no se asigna a nadie por
// parecido.
func (s *Service) MatchAssignees(ctx context.Context, p conv.Project, logins []string) (matched, unmatched []string, err error) {
	for _, l := range logins {
		u, err := s.q.AssigneeUser(ctx, l)
		switch {
		case err == nil:
			ok, err := s.involved(ctx, p, u)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				matched = append(matched, u.Handle)
			} else {
				unmatched = append(unmatched, l)
			}
		case errors.Is(err, pgx.ErrNoRows):
			unmatched = append(unmatched, l)
		default:
			return nil, nil, err
		}
	}
	return matched, unmatched, nil
}

// MemberHandle dice si name es el handle de un miembro que puede leer el proyecto, y cómo se escribe. Es lo que se exige
// para asignar al importar un archivo, donde los nombres los escribe cualquiera: más estricto que MatchAssignees (haber
// escrito en el proyecto no basta). «No hay esa cuenta» y «no es miembro» responden igual, y por correo no se busca.
func (s *Service) MemberHandle(ctx context.Context, p conv.Project, name string) (string, bool, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if name == "" {
		return "", false, nil
	}
	u, err := s.q.AssigneeUser(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	if s.conv.Member == nil || s.conv.Member(ctx, u.ID, p.ID) {
		return u.Handle, true, nil
	}
	// Como en involved: Member niega a un colaborador cuando su organización exige SSO y se pregunta sin su sesión.
	roles, err := s.q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: p.ID, UserID: &u.ID})
	if err != nil || len(roles) == 0 {
		return "", false, err
	}
	return u.Handle, true, nil
}

var (
	// ErrImportTitle: el issue de origen no trae título.
	ErrImportTitle = errors.New("el título del issue de origen está vacío")
	colorHex       = regexp.MustCompile(`^[0-9a-f]{6}$`)
)

// CleanLabelName deja un nombre de etiqueta de origen según las reglas de internal/labels: sin comillas, comas ni saltos
// de línea, y de hasta 50 caracteres.
func CleanLabelName(n string) string {
	n = strings.Map(func(r rune) rune {
		if strings.ContainsRune("\",\r\n\t", r) {
			return ' '
		}
		return r
	}, n)
	n = strings.Join(strings.Fields(n), " ")
	if utf8.RuneCountInString(n) > 50 {
		n = strings.TrimSpace(string([]rune(n)[:50]))
	}
	return n
}

// cleanMilestoneTitle aplica las reglas del título de un hito (1 a 80 caracteres, sin comillas ni comas).
func cleanMilestoneTitle(t string) string {
	t = CleanLabelName(t)
	if utf8.RuneCountInString(t) > 80 {
		t = strings.TrimSpace(string([]rune(t)[:80]))
	}
	return t
}

// importLabelIDs devuelve el id de cada etiqueta, creándola en el proyecto (con su color) si no existe. El nombre se
// compara sin distinguir mayúsculas contra las del proyecto y las heredadas de la organización.
func (s *Service) importLabelIDs(ctx context.Context, p conv.Project, in []ImportLabel) ([]uuid.UUID, error) {
	if len(in) == 0 {
		return nil, nil
	}
	byName, err := s.labels.IDs(ctx, p) // corre una vez por issue o por tanda: sin el recuento de usos de Effective
	if err != nil {
		return nil, err
	}
	return s.importLabelsNamed(ctx, p, in, byName)
}

// importLabelsNamed es importLabelIDs con los nombres que ya hay; las que crea quedan en byName.
func (s *Service) importLabelsNamed(ctx context.Context, p conv.Project, in []ImportLabel, byName map[string]uuid.UUID) ([]uuid.UUID, error) {
	var out []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, l := range in {
		name := CleanLabelName(l.Name)
		if name == "" {
			continue
		}
		id, ok := byName[strings.ToLower(name)]
		if !ok {
			color := strings.ToLower(strings.TrimPrefix(l.Color, "#"))
			if !colorHex.MatchString(color) {
				color = "6b7280"
			}
			desc := strings.TrimSpace(l.Description)
			if utf8.RuneCountInString(desc) > 200 {
				desc = string([]rune(desc)[:200])
			}
			created, err := s.labels.Create(ctx, p, false, labels.Input{Name: name, Color: color, Description: desc})
			if err != nil {
				return nil, err
			}
			id = created.ID
			byName[strings.ToLower(name)] = id
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// importMilestoneID devuelve el hito con ese título, creándolo con su fecha y su estado si no existe.
func (s *Service) importMilestoneID(ctx context.Context, p conv.Project, m *ImportMilestone, by string) (*uuid.UUID, error) {
	if m == nil {
		return nil, nil
	}
	title := cleanMilestoneTitle(m.Title)
	if title == "" {
		return nil, nil
	}
	if ex, err := s.q.GetMilestoneByTitle(ctx, store.GetMilestoneByTitleParams{ProjectID: p.ID, Lower: title}); err == nil {
		return &ex.ID, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var due pgtype.Date
	if m.Due != nil {
		y, mo, d := m.Due.UTC().Date()
		due = pgtype.Date{Time: time.Date(y, mo, d, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	desc := strings.TrimSpace(m.Description)
	created, err := s.q.InsertMilestone(ctx, store.InsertMilestoneParams{ProjectID: p.ID, Title: title, Description: desc, DueOn: due, CreatedBy: by})
	if isUnique(err) {
		ex, err := s.q.GetMilestoneByTitle(ctx, store.GetMilestoneByTitleParams{ProjectID: p.ID, Lower: title})
		if err != nil {
			return nil, err
		}
		return &ex.ID, nil
	} else if err != nil {
		return nil, err
	}
	if m.Closed {
		if err := s.q.SetMilestoneState(ctx, store.SetMilestoneStateParams{ProjectID: p.ID, ID: created.ID, State: "closed"}); err != nil {
			return nil, err
		}
	}
	dates := store.SetImportedMilestoneDatesParams{ProjectID: p.ID, ID: created.ID}
	if !m.CreatedAt.IsZero() {
		dates.CreatedAt = tstz(m.CreatedAt)
	}
	if m.ClosedAt != nil {
		dates.ClosedAt = tstz(*m.ClosedAt)
	}
	if dates.CreatedAt.Valid || dates.ClosedAt.Valid {
		if err := s.q.SetImportedMilestoneDates(ctx, dates); err != nil {
			return nil, err
		}
	}
	return &created.ID, nil
}

func tstz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// ensureScanState arranca el escaneo de lands en la punta actual cuando se crea el primer issue del proyecto (igual que Create).
func ensureScanState(ctx context.Context, q *store.Queries, projectID uuid.UUID) error {
	if _, err := q.GetIssueScanState(ctx, projectID); err == nil {
		return nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	tip, err := q.TrunkTip(ctx, projectID)
	if err != nil {
		return err
	}
	return q.SetIssueScanState(ctx, store.SetIssueScanStateParams{ProjectID: projectID, ScannedTx: tip})
}

// tidyImport deja el título, el autor y el motivo de cierre como se guardan.
func tidyImport(in *ImportInput) (title string, err error) {
	title = strings.Join(strings.Fields(in.Title), " ")
	if title == "" {
		return "", ErrImportTitle
	}
	if r := []rune(title); len(r) > 200 {
		title = strings.TrimSpace(string(r[:200]))
	}
	if in.Author == "" {
		in.Author = "GitHub"
	}
	if !in.Open && in.Reason != Resolved && in.Reason != NotPlanned {
		in.Reason = Resolved
	}
	return title, nil
}

// Import guarda un issue de origen: lo abre si es nuevo, o pone al día el que ya se importó (estado y comentarios nuevos,
// etiquetas y asignados que faltaban). Nada de lo que ya hay se borra ni se pisa: el texto y el título importados no se
// vuelven a escribir, porque en jighub alguien pudo editarlos.
func (s *Service) Import(ctx context.Context, p conv.Project, in ImportInput) (ImportResult, error) {
	title, err := tidyImport(&in)
	if err != nil {
		return ImportResult{}, err
	}
	labelIDs, err := s.importLabelIDs(ctx, p, in.Labels)
	if err != nil {
		return ImportResult{}, err
	}
	milestoneID, err := s.importMilestoneID(ctx, p, in.Milestone, in.By)
	if err != nil {
		return ImportResult{}, err
	}
	typeID, unknownType, err := s.importType(ctx, p, in.Type)
	if err != nil {
		return ImportResult{}, err
	}
	var res ImportResult
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		res = ImportResult{}
		prev, err := q.GetIssueImport(ctx, store.GetIssueImportParams{ProjectID: p.ID, Source: in.Source, SourceNumber: int32(in.SourceNumber)})
		known := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var iss store.Issue
		if known {
			// Transferido: el original quedó cerrado y redirige al nuevo, no se vuelve a escribir en él.
			if _, err := q.GetIssueTransferFrom(ctx, store.GetIssueTransferFromParams{FromProjectID: p.ID, FromNumber: prev.IssueNumber}); err == nil {
				res.Number = int(prev.IssueNumber)
				return nil
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if iss, err = q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: p.ID, Number: prev.IssueNumber}); err != nil {
				return err
			}
			res.Number = int(iss.Number)
		} else {
			if iss, err = s.importNew(ctx, q, p, in, title, milestoneID); err != nil {
				return err
			}
			res.Number = int(iss.Number)
			res.Created, res.Changed = true, true
			if in.Locked {
				reason := in.LockReason
				if !has(LockReasons, reason) {
					reason = ""
				}
				if err := q.SetIssueLock(ctx, store.SetIssueLockParams{ProjectID: p.ID, Number: iss.Number, Locked: true, LockReason: reason}); err != nil {
					return err
				}
			}
			if err := q.InsertIssueImport(ctx, store.InsertIssueImportParams{ProjectID: p.ID, Source: in.Source, SourceNumber: int32(in.SourceNumber), IssueNumber: iss.Number, SourceUpdatedAt: tstz(in.SourceUpdated), ImportedBy: in.By, Pending: in.Pending}); err != nil {
				return err
			}
		}
		sub := Subject(p, int(iss.Number))
		// El tipo, como el hito: solo se pone si el issue no tiene uno.
		if iss.TypeID == nil {
			res.UnknownType = unknownType
			if typeID != nil {
				n, err := q.SetImportedIssueType(ctx, store.SetImportedIssueTypeParams{ProjectID: p.ID, Number: iss.Number, TypeID: *typeID})
				if err != nil {
					return err
				}
				if n > 0 && known {
					res.Changed = true
				}
			}
		}
		if in.Estimate != nil && iss.Estimate == nil && *in.Estimate >= 0 && *in.Estimate <= MaxEstimate {
			n, err := q.SetIssueEstimate(ctx, store.SetIssueEstimateParams{ProjectID: p.ID, Number: iss.Number, Estimate: in.Estimate})
			if err != nil {
				return err
			}
			if n > 0 && known {
				res.Changed = true
			}
		}
		if due, err := ParseDue(in.Due); err == nil && due.Valid && !iss.DueOn.Valid {
			n, err := q.SetImportedIssueDue(ctx, store.SetImportedIssueDueParams{ProjectID: p.ID, Number: iss.Number, DueOn: due, DueQuiet: QuietDue(due, time.Now())})
			if err != nil {
				return err
			}
			if n > 0 && known {
				res.Changed = true
			}
		}
		if known {
			changed, err := s.importState(ctx, q, p, sub, iss, in)
			if err != nil {
				return err
			}
			res.Changed = res.Changed || changed
			if iss.MilestoneID == nil && milestoneID != nil {
				if err := q.SetIssueMilestone(ctx, store.SetIssueMilestoneParams{ProjectID: p.ID, Number: iss.Number, MilestoneID: milestoneID}); err != nil {
					return err
				}
				res.Changed = true
			}
		}
		for _, id := range labelIDs {
			n, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: id, ProjectID: p.ID, SubjectKind: "issue", SubjectKey: sub.Key, AppliedBy: in.Author})
			if err != nil {
				return err
			}
			if n > 0 && known {
				res.Changed = true
			}
		}
		for _, h := range in.Assignees {
			u, err := q.AssigneeUser(ctx, h)
			if err != nil {
				continue
			}
			kind := "person"
			if u.Kind == "agent" {
				kind = "agent"
			}
			id := u.ID
			n, err := q.AssignIssue(ctx, store.AssignIssueParams{IssueID: iss.ID, Name: u.Handle, Kind: kind, UserID: &id, AssignedBy: in.Author})
			if err != nil {
				return err
			}
			if n > 0 && known {
				res.Changed = true
			}
		}
		done := map[int64]bool{}
		if known {
			ids, err := q.ListImportedCommentIDs(ctx, store.ListImportedCommentIDsParams{ProjectID: p.ID, Source: in.Source, SourceNumber: int32(in.SourceNumber)})
			if err != nil {
				return err
			}
			for _, id := range ids {
				done[id] = true
			}
		}
		for _, c := range in.Comments {
			if done[c.SourceID] {
				continue
			}
			if strings.TrimSpace(c.Body) == "" {
				continue
			}
			row, err := q.InsertImportedComment(ctx, store.InsertImportedCommentParams{ProjectID: p.ID, SubjectKey: sub.Key, AuthorName: c.Author, Body: c.Body, CreatedAt: tstz(c.CreatedAt)})
			if err != nil {
				return err
			}
			if err := q.InsertIssueImportComment(ctx, store.InsertIssueImportCommentParams{ProjectID: p.ID, Source: in.Source, SourceNumber: int32(in.SourceNumber), SourceCommentID: c.SourceID, CommentID: row.ID}); err != nil {
				return err
			}
			if err := q.TouchIssueUpTo(ctx, store.TouchIssueUpToParams{ProjectID: p.ID, Number: iss.Number, UpdatedAt: tstz(c.CreatedAt)}); err != nil {
				return err
			}
			res.NewComments++
			res.Changed = true
		}
		if !known && (in.Locked || in.Estimate != nil) {
			at := shapeImport(in).updated
			for _, c := range in.Comments {
				if strings.TrimSpace(c.Body) != "" && c.CreatedAt.After(at) {
					at = c.CreatedAt
				}
			}
			if err := q.SetImportedUpdatedAt(ctx, store.SetImportedUpdatedAtParams{ProjectID: p.ID, Number: iss.Number, UpdatedAt: tstz(at)}); err != nil {
				return err
			}
		}
		var stored int // lo importado suma al texto del proyecto
		if !known {
			stored = len(title) + len(in.Body)
		}
		for _, c := range in.Comments {
			if !done[c.SourceID] && strings.TrimSpace(c.Body) != "" {
				stored += len(c.Body)
			}
		}
		if err := s.conv.StoredIn(ctx, q, p.ID, stored); err != nil {
			return err
		}
		if known {
			return q.TouchIssueImport(ctx, store.TouchIssueImportParams{ProjectID: p.ID, Source: in.Source, SourceNumber: int32(in.SourceNumber), SourceUpdatedAt: tstz(in.SourceUpdated), ImportedBy: in.By, Pending: in.Pending})
		}
		return nil
	})
	return res, err
}

// importShape es cómo entra un issue nuevo: su clase, su columna, sus horas y, si venía cerrado, por qué y quién.
type importShape struct {
	kind, column     string
	updated          time.Time
	reason, closedBy string
	closedAt         time.Time
}

func shapeImport(in ImportInput) importShape {
	out := importShape{kind: "issue", column: "todo", updated: in.SourceUpdated}
	if out.updated.IsZero() || out.updated.Before(in.CreatedAt) {
		out.updated = in.CreatedAt
	}
	if in.Kind == "pregunta" || in.Kind == "idea" {
		out.kind = in.Kind
	}
	// La columna solo dice algo de un issue abierto.
	if in.Open && (in.Column == "doing" || in.Column == "review") {
		out.column = in.Column
	}
	if !in.Open {
		out.reason, out.closedBy, out.closedAt = in.Reason, in.ClosedBy, out.updated
		if out.closedBy == "" {
			out.closedBy = "GitHub"
		}
		if in.ClosedAt != nil {
			out.closedAt = *in.ClosedAt
		}
	}
	return out
}

// importNew abre el issue con las fechas de origen, su descripción y, si venía cerrado, el evento de cierre con su fecha.
func (s *Service) importNew(ctx context.Context, q *store.Queries, p conv.Project, in ImportInput, title string, milestoneID *uuid.UUID) (store.Issue, error) {
	n, err := NextNumber(ctx, q, p.ID)
	if err != nil {
		return store.Issue{}, err
	}
	sh := shapeImport(in)
	params := store.InsertIssueImportedParams{
		ProjectID: p.ID, Number: int32(n), Title: title, Kind: sh.kind, Status: sh.column, State: "open", AuthorName: in.Author, MilestoneID: milestoneID,
		CreatedAt: tstz(in.CreatedAt), UpdatedAt: tstz(sh.updated),
	}
	if !in.Open {
		params.State, params.CloseReason, params.ClosedAt, params.ClosedBy = "closed", &sh.reason, tstz(sh.closedAt), &sh.closedBy
	}
	iss, err := q.InsertIssueImported(ctx, params)
	if err != nil {
		return store.Issue{}, err
	}
	if err := ensureScanState(ctx, q, p.ID); err != nil {
		return store.Issue{}, err
	}
	sub := Subject(p, n)
	d, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return store.Issue{}, err
	}
	if err := q.SetImportedDescription(ctx, store.SetImportedDescriptionParams{ID: d.ID, Body: trimImported(in.Body), AuthorName: in.Author, CreatedAt: tstz(in.CreatedAt)}); err != nil {
		return store.Issue{}, err
	}
	if !in.Open {
		if err := s.importEvent(ctx, q, p, sub, "closed", *params.ClosedBy, map[string]any{"reason": in.Reason}, params.ClosedAt.Time); err != nil {
			return store.Issue{}, err
		}
	}
	return iss, nil
}

// importState lleva el estado del issue al que tiene en el origen, solo si cambió allí desde la última importación.
func (s *Service) importState(ctx context.Context, q *store.Queries, p conv.Project, sub conv.Subject, iss store.Issue, in ImportInput) (bool, error) {
	prev, err := q.GetIssueImport(ctx, store.GetIssueImportParams{ProjectID: p.ID, Source: in.Source, SourceNumber: int32(in.SourceNumber)})
	if err != nil {
		return false, err
	}
	if !in.SourceUpdated.After(prev.SourceUpdatedAt.Time) {
		return false, nil
	}
	wantOpen := in.Open
	if wantOpen == (iss.State == "open") {
		return false, nil
	}
	updated := in.SourceUpdated
	if wantOpen {
		if _, err := q.SetIssueImportedState(ctx, store.SetIssueImportedStateParams{ProjectID: p.ID, Number: iss.Number, State: "open", UpdatedAt: tstz(updated)}); err != nil {
			return false, err
		}
		return true, s.importEvent(ctx, q, p, sub, "reopened", in.Author, nil, updated)
	}
	reason, by := in.Reason, in.ClosedBy
	if by == "" {
		by = "GitHub"
	}
	closedAt := in.ClosedAt
	if closedAt == nil {
		closedAt = &updated
	}
	if _, err := q.SetIssueImportedState(ctx, store.SetIssueImportedStateParams{ProjectID: p.ID, Number: iss.Number, State: "closed", CloseReason: &reason, ClosedAt: tstz(*closedAt), ClosedBy: &by, UpdatedAt: tstz(updated)}); err != nil {
		return false, err
	}
	return true, s.importEvent(ctx, q, p, sub, "closed", by, map[string]any{"reason": reason}, *closedAt)
}

func (s *Service) importEvent(ctx context.Context, q *store.Queries, p conv.Project, sub conv.Subject, kind, actor string, data map[string]any, at time.Time) error {
	if data == nil {
		data = map[string]any{}
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return q.InsertEventAt(ctx, store.InsertEventAtParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Kind: kind, ActorName: actor, Data: b, CreatedAt: tstz(at)})
}

func trimImported(b string) string {
	b = strings.TrimSpace(strings.ReplaceAll(b, "\r\n", "\n"))
	if len(b) > conv.MaxBody {
		b = b[:conv.MaxBody]
		for !utf8.ValidString(b) {
			b = b[:len(b)-1]
		}
	}
	return b
}

// TrimBody recorta un texto de origen al máximo que admite la conversación, sin partir un carácter.
func TrimBody(b string) string { return trimImported(b) }
