package projectexport

// Discusiones del archivo. Las ocultas no salen.

import (
	"archive/zip"
	"context"
	"errors"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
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
		w.noteT(textos.EntregaBDiscusionesApagada.T)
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
				w.noteT(func(ctx context.Context) string { return textos.EntregaBSoloDiscusiones.T(ctx, w.max.Discussions) })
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
			w.talk = w.talk[:0]
			n, err := w.comments(ctx, q, dir, "discussion", key)
			if err != nil {
				return err
			}
			hidden += n
			if err := w.textFiles(ctx, q, "discusiones/-/"); err != nil {
				return err
			}
			w.idx.Discussions = append(w.idx.Discussions, indexEntry{Name: "#" + key, Title: r.Title, Path: dir + "/"})
		}
		if len(rows) < discussionsPage {
			break
		}
	}
done:
	if w.talkLeft > 0 {
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaBDiscusionImagenes.T(ctx, w.max.DiscussionFilesBytes>>20, w.talkLeft)
		})
	}
	left, err := q.CountHiddenDiscussions(ctx, w.p.ID)
	if err != nil {
		return err
	}
	if left > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaBDiscusionesOcultas.T(ctx, left) })
	}
	if hidden > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaBComentariosOcultos.T(ctx, hidden) })
	}
	return nil
}

type talkText struct {
	comment uuid.UUID
	body    string
}

var talkRef = regexp.MustCompile(`-/(imagen|archivo)/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// textFiles copia en dir (`discusiones/-/` o `cambios/-/`) lo que enlazan los textos recién escritos, con la ruta que usan.
// Solo lo que publicó ese mismo comentario: un texto que nombra algo de otro sitio no lo saca. Lo oculto y lo borrado van
// sin texto, así que tampoco sus archivos.
func (w *writing) textFiles(ctx context.Context, q *store.Queries, dir string) error {
	for _, t := range w.talk {
		for _, m := range talkRef.FindAllStringSubmatch(t.body, -1) {
			id, err := uuid.Parse(m[2])
			if err != nil {
				continue
			}
			f, err := q.GetIssueImage(ctx, store.GetIssueImageParams{ProjectID: w.p.ID, ID: id})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			path := dir + m[1] + "/" + m[2]
			if f.CommentID == nil || *f.CommentID != t.comment || w.b.used[path] {
				continue
			}
			if w.talkBytes+int64(len(f.Data)) > w.max.DiscussionFilesBytes {
				w.talkLeft++
				continue
			}
			out, _, ok, err := w.b.create(path, zip.Store, false)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if _, err := out.Write(f.Data); err != nil {
				return err
			}
			w.talkBytes += int64(len(f.Data))
		}
	}
	return nil
}
