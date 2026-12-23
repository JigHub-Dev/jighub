package projectexport

// Discusiones y tableros del archivo. Las discusiones ocultas no salen; de los tableros de la organización salen solo las
// tarjetas de este proyecto, y solo de los tableros que quien exporta puede ver.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

const discussionsPage = 100

type pollDoc struct {
	Option string `json:"opcion"`
	Votes  int32  `json:"votos"`
}

type discussionDoc struct {
	Number       int32     `json:"numero"`
	Title        string    `json:"titulo"`
	Category     string    `json:"categoria"`
	State        string    `json:"estado"`
	Reason       string    `json:"motivo_de_cierre,omitempty"`
	DuplicateOf  *int32    `json:"duplicada_de,omitempty"`
	Author       string    `json:"autor"`
	Locked       bool      `json:"bloqueada,omitempty"`
	Pinned       bool      `json:"fijada,omitempty"`
	Answer       string    `json:"respuesta,omitempty"` // el id de ese comentario en comentarios.jsonl
	Votes        int32     `json:"votos,omitempty"`
	Labels       []string  `json:"etiquetas,omitempty"`
	Issue        *int32    `json:"convertida_en_issue,omitempty"`
	CreatedAt    time.Time `json:"creada"`
	ActiveAt     time.Time `json:"ultima_actividad"`
	Poll         []pollDoc `json:"encuesta,omitempty"`
	PollClosed   bool      `json:"encuesta_cerrada,omitempty"`
	PollCloses   time.Time `json:"encuesta_cierra,omitzero"`
	PollMultiple bool      `json:"encuesta_varias_respuestas,omitempty"`
	PollVoters   int32     `json:"encuesta_votantes,omitempty"` // personas, en una de varias respuestas
}

type categoryDoc struct {
	Slug        string `json:"ruta"`
	Name        string `json:"nombre"`
	Description string `json:"descripcion,omitempty"`
	Kind        string `json:"tipo"`
	Archived    bool   `json:"archivada,omitempty"`
}

// discussions lee en una foto, como las propuestas.
func (w *writing) discussions(ctx context.Context) error {
	tx, err := w.s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if secciones.Off(w.p, secciones.Discussions) {
		w.note("La sección Discusiones está apagada: sus discusiones van igual.")
	}
	cats, err := q.ListDiscussionCategories(ctx, w.p.ID)
	if err != nil {
		return err
	}
	if len(cats) > 0 {
		out := make([]categoryDoc, len(cats))
		for i, c := range cats {
			out[i] = categoryDoc{Slug: c.Slug, Name: c.Name, Description: c.Description, Kind: c.Kind, Archived: c.Archived}
		}
		if err := w.b.json("discusiones/categorias.json", out); err != nil {
			return err
		}
	}
	var after, hidden int32
	total := 0
	for {
		rows, err := q.ExportProjectDiscussions(ctx, store.ExportProjectDiscussionsParams{ProjectID: w.p.ID, AfterNumber: after, MaxRows: discussionsPage})
		if err != nil {
			return err
		}
		for _, r := range rows {
			after = r.Number
			if total >= w.max.Discussions {
				w.note("Solo van las primeras %d discusiones.", w.max.Discussions)
				goto done
			}
			total++
			key := strconv.Itoa(int(r.Number))
			dir := "discusiones/" + key
			doc := discussionDoc{Number: r.Number, Title: r.Title, Category: r.CategorySlug, State: r.State, Reason: val(r.CloseReason),
				DuplicateOf: r.DuplicateOf, Author: r.AuthorName, Locked: r.Locked, Pinned: r.Pinned, Votes: r.Votes,
				Issue: r.ConvertedIssue, CreatedAt: r.CreatedAt.Time.UTC(), ActiveAt: r.LastActivityAt.Time.UTC(), PollClosed: r.PollClosed || r.PollClosesAt.Valid && !time.Now().Before(r.PollClosesAt.Time)}
			if r.PollClosesAt.Valid {
				doc.PollCloses = r.PollClosesAt.Time.UTC()
			}
			if r.AnswerCommentID != nil {
				doc.Answer = r.AnswerCommentID.String()
			}
			labels, err := q.LabelsForSubjects(ctx, store.LabelsForSubjectsParams{ProjectID: w.p.ID, SubjectKind: "discussion", Column3: []string{key}})
			if err != nil {
				return err
			}
			for _, l := range labels {
				doc.Labels = append(doc.Labels, l.Name)
			}
			if r.Poll {
				options, err := q.ListPollOptions(ctx, r.ID)
				if err != nil {
					return err
				}
				for _, o := range options {
					doc.Poll = append(doc.Poll, pollDoc{Option: o.Label, Votes: o.Votes})
				}
				if r.PollMultiple {
					doc.PollMultiple = true
					if doc.PollVoters, err = q.CountPollVoters(ctx, r.ID); err != nil {
						return err
					}
				}
			}
			if err := w.b.json(dir+"/discusion.json", doc); err != nil {
				return err
			}
			n, err := w.comments(ctx, q, dir, "discussion", key)
			if err != nil {
				return err
			}
			hidden += n
			w.idx.Discussions = append(w.idx.Discussions, indexEntry{Name: "#" + key, Title: r.Title, Path: dir + "/"})
		}
		if len(rows) < discussionsPage {
			break
		}
	}
done:
	left, err := q.CountHiddenDiscussions(ctx, w.p.ID)
	if err != nil {
		return err
	}
	if left > 0 {
		w.note("Discusiones ocultas, que no van: %d.", left)
	}
	if hidden > 0 {
		w.note("Comentarios de discusiones ocultos por moderación, que van sin texto: %d.", hidden)
	}
	return nil
}

type cardDoc struct {
	Issue    int            `json:"issue"`
	Title    string         `json:"titulo"`
	State    string         `json:"estado"`
	Status   string         `json:"situacion,omitempty"`
	Position float64        `json:"posicion"`
	AddedBy  string         `json:"puesta_por"`
	AddedAt  time.Time      `json:"puesta"`
	Fields   map[string]any `json:"campos,omitempty"`
}

type boardDoc struct {
	Number int       `json:"numero"`
	Title  string    `json:"titulo"`
	Closed bool      `json:"cerrado,omitempty"`
	Cards  []cardDoc `json:"tarjetas"`
}

// boards escribe, por cada tablero de la organización que quien exporta ve, las tarjetas de issues de este proyecto.
func (w *writing) boards(ctx context.Context) error {
	if w.s.Boards == nil {
		w.note("Los tableros no van: este servidor no puede leerlos.")
		return nil
	}
	if secciones.Off(w.p, secciones.Issues) {
		w.note("La sección Issues está apagada: las tarjetas de sus issues en los tableros no salen.")
		return nil
	}
	counts, err := w.s.Q.CountBoardItems(ctx, w.p.OrgID)
	if err != nil {
		return err
	}
	here := map[uuid.UUID]bool{}
	for _, c := range counts {
		if c.ProjectID != nil && *c.ProjectID == w.p.ID && c.N > 0 {
			here[c.BoardID] = true
		}
	}
	if len(here) == 0 {
		return nil
	}
	mine := func(id uuid.UUID) bool { return id == w.p.ID }
	list, err := w.s.Boards.List(ctx, w.p.OrgID, mine)
	if err != nil {
		return err
	}
	slices.SortFunc(list, func(a, b boards.Board) int { return a.Number - b.Number })
	access := boards.Access{Authz: w.s.Authz}
	written := 0
	for _, b := range list {
		if !here[b.ID] || !access.CanRead(ctx, authz.ActorOf(w.u), b) {
			continue
		}
		if written >= w.max.Boards {
			w.note("Solo van las tarjetas de los primeros %d tableros.", w.max.Boards)
			break
		}
		// Load aplica las reglas pendientes de un tablero abierto: exportar no cambia nada, así que se le pide como cerrado.
		frozen := b
		if frozen.ClosedAt == nil {
			now := w.s.now()
			frozen.ClosedAt = &now
		}
		data, err := w.s.Boards.Load(ctx, frozen, mine)
		if errors.Is(err, boards.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		doc := boardDoc{Number: b.Number, Title: b.Title, Closed: b.Closed(), Cards: []cardDoc{}}
		for _, it := range data.Items {
			if it.Draft || it.ProjectID != w.p.ID {
				continue
			}
			doc.Cards = append(doc.Cards, cardDoc{Issue: it.Number, Title: it.Title, State: it.State, Status: it.Status, Position: it.Position,
				AddedBy: it.AddedBy, AddedAt: it.AddedAt.UTC(), Fields: cardFields(data, it)})
		}
		if len(doc.Cards) == 0 {
			continue
		}
		path := "tableros/" + strconv.Itoa(b.Number) + ".json"
		if err := w.b.json(path, doc); err != nil {
			return err
		}
		written++
		w.idx.Boards = append(w.idx.Boards, indexEntry{Name: strconv.Itoa(b.Number), Title: b.Title, Path: path})
	}
	return nil
}

// cardFields son los valores de los campos propios de una tarjeta, por nombre de campo.
func cardFields(data *boards.Data, it boards.Item) map[string]any {
	out := map[string]any{}
	for id, v := range it.Values {
		f, ok := data.Field(id)
		if !ok {
			continue
		}
		switch f.Kind {
		case boards.KindText:
			out[f.Name] = v.Text
		case boards.KindNumber:
			out[f.Name] = v.Number
		case boards.KindDate:
			out[f.Name] = v.Date.Format("2006-01-02")
		case boards.KindSelect:
			if o, ok := f.Option(v.OptionID); ok {
				out[f.Name] = o.Name
			}
		case boards.KindIteration:
			if i, ok := f.Iteration(v.IterationID); ok {
				out[f.Name] = i.Title
			}
		}
	}
	return out
}
