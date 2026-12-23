package issueexport

// Lo que entra en el archivo. Todo se lee en una sola transacción REPEATABLE READ (una foto) y por páginas: en memoria solo
// quedan una página y los números de los issues.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issuefile"
	"jighub/internal/store"
)

const (
	issuesPage   = 200
	commentsPage = 200
	eventsPage   = 500
	marksPage    = 5000
)

// omitted es lo que el manifiesto dice que no va.
var omitted = []string{
	"propuestas y sus conversaciones",
	"tableros",
	"discusiones",
	"adjuntos",
	"suscripciones y avisos",
	"versiones anteriores de los textos",
	"lo borrado y los borradores sin enviar",
	"referencias entrantes y enlaces a otros proyectos que quien exporta no lee",
}

// eventData deja de los datos de un evento las claves de su clase. ok es false si la clase no sale.
func eventData(kind string, raw []byte) (data map[string]any, ok bool) {
	keys, ok := issuefile.EventKeys[kind]
	if !ok {
		return nil, false
	}
	all := map[string]any{}
	_ = json.Unmarshal(raw, &all) // unos datos ilegibles salen vacíos
	data = map[string]any{}
	for _, k := range keys {
		if v, has := all[k]; has {
			data[k] = v
		}
	}
	return data, true
}

type built struct {
	counts issuefile.Counts
	refs   []uuid.UUID // los otros proyectos que el archivo puede nombrar
	left   int         // las imágenes de los textos que no van
}

type reading struct {
	s       *Service
	q       *store.Queries
	w       *issuefile.Writer
	max     issuefile.Limits
	p       store.Project
	cp      conv.Project
	counts  issuefile.Counts
	numbers []int32
	// described son las descripciones escritas.
	described int
	tally     issuefile.Tally
	// away son los issues transferidos a otro proyecto.
	away      map[int32]uuid.UUID
	moderator bool // ve lo oculto por moderación
	oldTitles bool // ve los títulos anteriores
	// images son las de los textos que salen; van en el zip después de los JSONL. wanted e imageBytes cuentan también las que
	// pasan del tope, para decir cuántas hay; left, las que no van (pedido «sin imágenes», o pesan más de lo que se admite).
	images     []picture
	wanted     int
	imageBytes int64
	without    bool
	left       int
	// docs son los adjuntos, con las mismas cuentas que las imágenes. Van aunque la instalación no admita subir imágenes.
	docs       []picture
	docsWanted int
	docBytes   int64
}

// picture es una imagen que sale: la publicó comment y su texto, que va en el archivo, la nombra.
type picture struct{ comment, id uuid.UUID }

// build escribe en out el archivo de p tal como lo ve u; con without, sin imágenes.
func (s *Service) build(ctx context.Context, out io.Writer, p store.Project, u store.User, without bool) (built, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return built{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	in, end := db.WithTx(ctx, tx) // las consultas de authz, conv e issues van por la misma conexión
	defer end()

	org, err := s.Q.OrgByID(in, p.OrgID)
	if err != nil {
		return built{}, err
	}
	actor := authz.ActorOf(u)
	known := map[uuid.UUID]bool{}
	in = conv.WithReadable(in, func(ctx context.Context, id uuid.UUID) bool {
		ok, seen := known[id]
		if !seen {
			if other, err := s.Q.ProjectByID(ctx, id); err == nil {
				ok = s.Authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(other))
			}
			known[id] = ok
		}
		return ok
	})
	hasRole, err := s.Authz.HasRole(in, actor, authz.ProjectRes(p))
	if err != nil {
		return built{}, err
	}
	lim := s.max()
	r := &reading{s: s, q: store.New(tx), w: issuefile.NewWriter(out, lim), max: lim, p: p,
		cp:        conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug},
		away:      map[int32]uuid.UUID{},
		moderator: u.Kind != "agent" && s.Authz.Can(in, actor, authz.ProjectSettings, authz.ProjectRes(p)),
		oldTitles: hasRole,
		without:   without,
	}
	transfers, err := r.q.ExportTransfersFrom(in, p.ID)
	if err != nil {
		return built{}, err
	}
	for _, t := range transfers {
		r.away[t.FromNumber] = t.ToProjectID
	}
	last, err := r.q.ExportLastNumber(in, p.ID)
	if err != nil {
		return built{}, err
	}
	for _, step := range []func(context.Context) error{r.labels, r.milestones, r.issues, r.comments, r.events, r.changes, r.pictures} {
		if err := step(in); err != nil {
			return built{}, err
		}
	}
	if n := len(r.numbers); n > 0 {
		last = max(last, r.numbers[n-1])
	}
	// Lo que no va se dice en `omitido`, que también lee una instalación anterior: ningún campo nuevo.
	missing := omitted
	switch {
	case r.left > 0:
		missing = append(slices.Clone(omitted), fmt.Sprintf("imágenes y archivos de los textos que no van: %d", r.left))
	case !s.Images:
		missing = append(slices.Clone(omitted), "imágenes de los issues")
	}
	err = r.w.Close(issuefile.Manifest{
		Format: issuefile.Format, Version: issuefile.Version, CreatedAt: s.now().UTC(),
		Source:     issuefile.Source{URL: s.BaseURL, Org: org.Slug, Project: p.Slug},
		ExportedBy: u.Handle, LastNumber: int(last), Counts: r.counts, Omitted: missing,
	})
	if err != nil {
		return built{}, r.noRoom(err) // el tope del zip puede saltar al cerrarlo
	}
	res := built{counts: r.counts, refs: []uuid.UUID{}, left: r.left}
	for id, ok := range known {
		if ok && id != p.ID {
			res.refs = append(res.refs, id)
		}
	}
	return res, nil
}

// line escribe v y lo cuenta contra su tope.
func (r *reading) line(v any, count *int, limit int, what string) error {
	if *count++; *count > limit {
		return issuefile.TooBig("hay más de %d %s", limit, what)
	}
	return r.w.Line(v)
}

func when(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func text(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (r *reading) labels(ctx context.Context) error {
	if err := r.w.Entry(issuefile.LabelsName); err != nil {
		return err
	}
	// El doble del tope: una del proyecto y una de la organización con el mismo nombre salen como una.
	rows, err := r.q.ExportLabels(ctx, store.ExportLabelsParams{ProjectID: r.p.ID, MaxRows: int32(2*r.max.Labels + 1)})
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, l := range rows {
		if seen[strings.ToLower(l.Name)] {
			continue
		}
		seen[strings.ToLower(l.Name)] = true
		if err := r.line(issuefile.Label{Name: l.Name, Color: l.Color, Description: l.Description}, &r.counts.Labels, r.max.Labels, "etiquetas"); err != nil {
			return err
		}
	}
	return nil
}

func (r *reading) milestones(ctx context.Context) error {
	if err := r.w.Entry(issuefile.MilestonesName); err != nil {
		return err
	}
	rows, err := r.q.ExportMilestones(ctx, store.ExportMilestonesParams{ProjectID: r.p.ID, MaxRows: int32(r.max.Milestones + 1)})
	if err != nil {
		return err
	}
	for _, m := range rows {
		out := issuefile.Milestone{Title: m.Title, Description: m.Description, State: m.State, CreatedBy: m.CreatedBy,
			CreatedAt: m.CreatedAt.Time.UTC(), ClosedAt: when(m.ClosedAt)}
		if m.DueOn.Valid {
			out.DueOn = m.DueOn.Time.Format(time.DateOnly)
		}
		if err := r.line(out, &r.counts.Milestones, r.max.Milestones, "hitos"); err != nil {
			return err
		}
	}
	return nil
}

func (r *reading) issues(ctx context.Context) error {
	if err := r.w.Entry(issuefile.IssuesName); err != nil {
		return err
	}
	after := int32(0)
	for {
		rows, err := r.q.ExportIssuesPage(ctx, store.ExportIssuesPageParams{ProjectID: r.p.ID, AfterNumber: after, MaxRows: issuesPage})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		ids := make([]uuid.UUID, len(rows))
		numbers := make([]int32, len(rows))
		keys := make([]string, len(rows))
		for i, row := range rows {
			ids[i], numbers[i], keys[i] = row.ID, row.Number, strconv.Itoa(int(row.Number))
		}
		labels := map[string][]string{}
		lr, err := r.q.ExportIssueLabels(ctx, store.ExportIssueLabelsParams{ProjectID: r.p.ID, Keys: keys})
		if err != nil {
			return err
		}
		for _, l := range lr {
			labels[l.SubjectKey] = append(labels[l.SubjectKey], l.Name)
		}
		assignees := map[uuid.UUID][]issuefile.Actor{}
		ar, err := r.q.ExportAssignees(ctx, ids)
		if err != nil {
			return err
		}
		for _, a := range ar {
			kind := "user"
			if a.Kind == "agent" {
				kind = "agent"
			}
			assignees[a.IssueID] = append(assignees[a.IssueID], issuefile.Actor{Name: a.Name, Kind: kind})
		}
		parents, places := map[uuid.UUID]int{}, map[uuid.UUID]int{}
		pr, err := r.q.ExportParents(ctx, ids)
		if err != nil {
			return err
		}
		for _, x := range pr {
			parents[x.ChildID], places[x.ChildID] = int(x.ParentNumber), int(x.Position)
		}
		blockers := map[uuid.UUID][]int{}
		br, err := r.q.ExportBlockers(ctx, ids)
		if err != nil {
			return err
		}
		for _, x := range br {
			blockers[x.BlockedID] = append(blockers[x.BlockedID], int(x.BlockerNumber))
		}
		links := map[int32][]issuefile.Link{}
		cr, err := r.q.ExportLandLinks(ctx, store.ExportLandLinksParams{ProjectID: r.p.ID, Numbers: numbers})
		if err != nil {
			return err
		}
		for _, x := range cr {
			links[x.IssueNumber] = append(links[x.IssueNumber], issuefile.Link{Tx: x.Tx, Rel: x.Rel, State: x.State})
		}
		for _, row := range rows {
			out := issuefile.Issue{
				Number: int(row.Number), Title: row.Title, Kind: row.Kind, Type: row.TypeName, State: row.State, CloseReason: text(row.CloseReason),
				Status: row.Status, Accepted: row.Accepted, Author: issuefile.Actor{Name: row.AuthorName, Kind: row.AuthorKind},
				Milestone: row.MilestoneTitle, Estimate: row.Estimate, Labels: labels[strconv.Itoa(int(row.Number))], Assignees: assignees[row.ID],
				Locked: row.Locked, LockReason: row.LockReason, PinnedAt: when(row.PinnedAt), CreatedAt: row.CreatedAt.Time.UTC(),
				UpdatedAt: row.UpdatedAt.Time.UTC(), ClosedAt: when(row.ClosedAt), ClosedBy: text(row.ClosedBy), Parent: parents[row.ID], Position: places[row.ID],
				BlockedBy: blockers[row.ID], Changes: links[row.Number],
			}
			if row.DuplicateOf != nil {
				out.DuplicateOf = int(*row.DuplicateOf)
			}
			// El @N de otro proyecto no dice nada fuera de él.
			if row.ClosedByTx != nil && (row.ClosedByProjectID == nil || *row.ClosedByProjectID == r.p.ID) {
				out.ClosedByTx = *row.ClosedByTx
			}
			if row.DueOn.Valid {
				out.DueOn = row.DueOn.Time.Format(time.DateOnly)
			}
			_, out.Moved = r.away[row.Number]
			if over := r.tally.Add(out, r.max); over != "" {
				return issuefile.TooBig("hay más de %d %s", r.max.Relations, over)
			}
			if err := r.line(out, &r.counts.Issues, r.max.Issues, "issues"); err != nil {
				return err
			}
			r.numbers = append(r.numbers, row.Number)
		}
		after = rows[len(rows)-1].Number
	}
}

func (r *reading) comments(ctx context.Context) error {
	if err := r.w.Entry(issuefile.CommentsName); err != nil {
		return err
	}
	for _, n := range r.numbers {
		at := pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}
		var last uuid.UUID
		for {
			rows, err := r.q.ExportCommentsPage(ctx, store.ExportCommentsPageParams{ProjectID: r.p.ID, SubjectKey: strconv.Itoa(int(n)),
				AfterAt: at, AfterID: last, MaxRows: commentsPage})
			if err != nil {
				return err
			}
			if err := r.writeComments(ctx, int(n), rows); err != nil {
				return err
			}
			if len(rows) < commentsPage {
				break
			}
			at, last = rows[len(rows)-1].CreatedAt, rows[len(rows)-1].ID
		}
	}
	if r.counts.Comments+r.counts.Issues-r.described > r.max.Comments {
		return issuefile.TooBig("hay más de %d comentarios, contando la descripción de cada issue", r.max.Comments)
	}
	return nil
}

// visible dice si de c sale el texto: lo borrado no, y lo oculto por moderación solo para quien modera.
func (r *reading) visible(c store.ExportCommentsPageRow) bool {
	return !c.DeletedAt.Valid && (!c.Hidden || r.moderator)
}

func (r *reading) writeComments(ctx context.Context, issue int, rows []store.ExportCommentsPageRow) error {
	var ids []uuid.UUID
	for _, c := range rows {
		if r.visible(c) {
			ids = append(ids, c.ID)
		}
	}
	reactions := map[uuid.UUID][]issuefile.Reaction{}
	if len(ids) > 0 {
		rr, err := r.q.ExportReactions(ctx, store.ExportReactionsParams{CommentIds: ids, MaxNames: issuefile.MaxReactionNames})
		if err != nil {
			return err
		}
		for _, x := range rr {
			l := reactions[x.CommentID]
			if len(l) == 0 || l[len(l)-1].Emoji != x.Emoji {
				l = append(l, issuefile.Reaction{Emoji: x.Emoji, Count: int(x.Total)})
			}
			l[len(l)-1].Who = append(l[len(l)-1].Who, x.Handle)
			reactions[x.CommentID] = l
		}
	}
	if err := r.named(ctx, rows); err != nil {
		return err
	}
	for _, c := range rows {
		out := issuefile.Comment{ID: c.ID.String(), Issue: issue, Role: c.Role, CreatedAt: c.CreatedAt.Time.UTC()}
		if c.ThreadID != nil {
			out.Thread = c.ThreadID.String()
		}
		if !r.visible(c) {
			// Solo el hueco del que cuelgan las respuestas: ni autor ni texto. Una descripción no tiene respuestas.
			if c.Role == "description" || c.ThreadID != nil {
				continue
			}
			out.Deleted = true
		} else {
			if c.Role == "description" && c.Body == "" {
				continue
			}
			out.Author = &issuefile.Actor{Name: c.AuthorName, Kind: c.AuthorKind}
			out.Body, out.EditedAt, out.Reactions = c.Body, when(c.EditedAt), reactions[c.ID]
			if c.ResolvedAt.Valid {
				out.Resolved, out.ResolvedBy = true, text(c.ResolvedBy)
			}
			if c.Hidden {
				out.Hidden = &issuefile.Hidden{Reason: c.HiddenReason}
			}
		}
		if err := r.line(out, &r.counts.Comments, r.max.Comments, "comentarios"); err != nil {
			return err
		}
		if c.Role == "description" {
			r.described++
		}
	}
	return nil
}

// named apunta las imágenes de los textos de rows que salen: solo las que publicó ese comentario y su texto sigue nombrando.
// Una que pese más de lo que se admite al importar no sale.
func (r *reading) named(ctx context.Context, rows []store.ExportCommentsPageRow) error {
	named, docs := map[uuid.UUID][]uuid.UUID{}, map[uuid.UUID][]uuid.UUID{} // por comentario
	var ids []uuid.UUID
	for _, c := range rows {
		if !r.visible(c) {
			continue
		}
		var images []uuid.UUID
		if r.s.Images {
			images = conv.ImageRefs(c.Body)
		}
		files := conv.FileRefs(c.Body)
		if len(images)+len(files) > 0 {
			named[c.ID], docs[c.ID] = images, files
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	found, err := r.q.ExportIssueImages(ctx, store.ExportIssueImagesParams{ProjectID: r.p.ID, CommentIds: ids})
	if err != nil {
		return err
	}
	for _, x := range found {
		if slices.Contains(docs[x.CommentID], x.ID) {
			if r.without || x.Size > r.max.FileBytes {
				r.left++
				continue
			}
			r.docsWanted++
			r.docBytes += x.Size
			if r.docsWanted <= r.max.Files && r.docBytes <= r.max.FilesBytes {
				r.docs = append(r.docs, picture{comment: x.CommentID, id: x.ID})
			}
			continue
		}
		if !slices.Contains(named[x.CommentID], x.ID) {
			continue
		}
		if r.without || x.Size > r.max.ImageBytes {
			r.left++
			continue
		}
		r.wanted++
		r.imageBytes += x.Size
		// Pasado el tope no se apunta más, pero se sigue contando: el error dice cuántas hay.
		if r.wanted <= r.max.Images && r.imageBytes <= r.max.ImagesBytes {
			r.images = append(r.images, picture{comment: x.CommentID, id: x.ID})
		}
	}
	return nil
}

// noRoom cambia el rechazo por tamaño de un archivo con imágenes por uno que dice cuántas hay y cómo salir sin ellas.
func (r *reading) noRoom(err error) error {
	if r.wanted+r.docsWanted == 0 || !errors.Is(err, issuefile.ErrTooBig) {
		return err
	}
	return issuefile.TooBig("hay %d imágenes (%d MiB) y %d archivos adjuntos (%d MiB); un archivo de exportación admite como mucho %d imágenes y %d MiB, y %d adjuntos y %d MiB, contando lo demás. Pide la exportación «sin imágenes», que tampoco lleva adjuntos",
		r.wanted, (r.imageBytes+1<<20-1)>>20, r.docsWanted, (r.docBytes+1<<20-1)>>20, r.max.Images, r.max.ImagesBytes>>20, r.max.Files, r.max.FilesBytes>>20)
}

func (r *reading) pictures(ctx context.Context) error {
	if r.wanted > r.max.Images || r.imageBytes > r.max.ImagesBytes || r.docsWanted > r.max.Files || r.docBytes > r.max.FilesBytes {
		return r.noRoom(issuefile.ErrTooBig)
	}
	for _, p := range r.images {
		img, err := r.q.GetIssueImage(ctx, store.GetIssueImageParams{ProjectID: r.p.ID, ID: p.id})
		if err != nil {
			return err
		}
		if img.FileName != nil { // un archivo nombrado como imagen: aquí tampoco se ve
			continue
		}
		if err := r.w.Image(p.comment, p.id, img.Data); err != nil {
			return r.noRoom(err)
		}
		r.counts.Images++
	}
	for _, p := range r.docs {
		f, err := r.q.GetIssueImage(ctx, store.GetIssueImageParams{ProjectID: r.p.ID, ID: p.id})
		if err != nil {
			return err
		}
		if f.FileName == nil {
			continue
		}
		if err := r.w.File(p.comment, p.id, *f.FileName, f.Data); err != nil {
			return r.noRoom(err)
		}
		r.counts.Files++
	}
	return nil
}

// elsewhere dice si el issue n se transfirió a un proyecto que quien exporta no lee: entonces no salen sus títulos anteriores,
// como en la línea de tiempo (issues.Service.Redact).
func (r *reading) elsewhere(ctx context.Context, n int32) bool {
	to, moved := r.away[n]
	return moved && !conv.CanRead(ctx, r.p.ID, to)
}

func (r *reading) events(ctx context.Context) error {
	if err := r.w.Entry(issuefile.EventsName); err != nil {
		return err
	}
	for _, n := range r.numbers {
		hideTitles := r.elsewhere(ctx, n)
		after := int64(0)
		for {
			rows, err := r.q.ExportEventsPage(ctx, store.ExportEventsPageParams{ProjectID: r.p.ID, SubjectKey: strconv.Itoa(int(n)), AfterID: after, MaxRows: eventsPage})
			if err != nil {
				return err
			}
			var entries []conv.Entry
			var actors []issuefile.Actor
			for _, row := range rows {
				data, ok := eventData(row.Kind, row.Data)
				if !ok {
					continue
				}
				entries = append(entries, conv.Entry{Event: &conv.Event{Kind: row.Kind, At: row.CreatedAt.Time.UTC(), Data: data}})
				actors = append(actors, issuefile.Actor{Name: row.ActorName, Kind: row.ActorKind})
			}
			// Las referencias a otros proyectos: la misma regla que la página del issue.
			r.s.Issues.Redact(ctx, r.cp, entries)
			for i, e := range entries {
				ev := e.Event
				switch {
				case ev.Kind == "linked" || ev.Kind == "unlinked":
					r.s.Conv.RedactLinked(ctx, r.cp, ev.Data)
				case ev.Kind == "renamed" && (hideTitles || (!r.oldTitles && !r.moderator)):
					conv.ForgetTitles(ev.Data)
				}
				out := issuefile.Event{Issue: int(n), Kind: ev.Kind, Actor: actors[i], At: ev.At, Data: ev.Data}
				if err := r.line(out, &r.counts.Events, r.max.Events, "entradas en la línea de tiempo"); err != nil {
					return err
				}
			}
			if len(rows) < eventsPage {
				break
			}
			after = rows[len(rows)-1].ID
		}
	}
	return nil
}

func (r *reading) changes(ctx context.Context) error {
	if err := r.w.Entry(issuefile.ChangesName); err != nil {
		return err
	}
	after := int64(-1)
	for {
		rows, err := r.q.ExportTrunkMarks(ctx, store.ExportTrunkMarksParams{ProjectID: r.p.ID, AfterTx: after, MaxRows: marksPage})
		if err != nil || len(rows) == 0 {
			return err
		}
		for _, row := range rows {
			out := issuefile.Change{Tx: row.Tx, Mark: issuefile.ChangeMark(row.Tx, row.Kind, row.Agent, row.LandedAt.Time)}
			if err := r.line(out, &r.counts.Changes, r.max.Changes, "cambios en el tronco"); err != nil {
				return err
			}
		}
		after = rows[len(rows)-1].Tx
	}
}
