package migrate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Los pull requests abiertos entran como propuestas, a nombre de quien los escribió en el origen y sin cuenta: nadie gana un
// permiso, nada se une ni se ejecuta solo, sus reseñas son comentarios y no se avisa a nadie. El que no se puede traer entero
// queda como issue abierto con su conversación y su enlace.

// OpenPulls lo cumple un Provider que sabe traer los pull requests abiertos con lo que cambian.
type OpenPulls interface {
	// Viewer es el usuario del token.
	Viewer(ctx context.Context) (string, error)
	OpenPullRequests(ctx context.Context, fn func(PullRequest) error) error
	PullChanges(ctx context.Context, p PullRequest) (PullChanges, error)
}

// PullChanges es lo que cambia un pull request abierto desde el commit común con su rama de destino. Why, si no está vacío, dice
// por qué no se puede traer como propuesta.
type PullChanges struct {
	MergeBase string
	Files     []proposals.FileInput
	Why       string
}

func (r *runner) openPulls(ctx context.Context, pr *progress, ix *CommitIndex) error {
	o, ok := r.prov.(OpenPulls)
	if !ok || r.s.Proposals == nil || r.user == nil {
		return nil
	}
	by, err := r.s.Q.GetUser(ctx, *r.user)
	if err != nil {
		return err
	}
	// Quién es en el origen quien migra solo se sabe por el token; sin saberlo, su visto bueno no vale en ninguno.
	viewer := ""
	if r.token != "" {
		login, err := o.Viewer(ctx)
		if interrupted(ctx, err) {
			return err
		}
		if err == nil {
			viewer = login
		}
	}
	return o.OpenPullRequests(ctx, func(p PullRequest) error {
		if p.Merged || !p.ClosedAt.IsZero() { // lo cerrado ya se trajo arriba
			return nil
		}
		if pr.created+pr.unlinked+pr.failed >= maxPulls {
			return overLimit("una migración trae como mucho %d %s (vuelve a migrar para seguir)", maxPulls, PullWord(r.m.Provider)) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		p.Title, p.Body, p.Author = issueimport.Clip(p.Title, 1000), issueimport.Clip(p.Body, maxBodyText), issueimport.Clip(p.Author, 100)
		pr.total++
		res, err := r.importOpen(ctx, ix, o, p, by, viewer)
		switch {
		case err != nil:
			var pe *PermanentError
			if interrupted(ctx, err) || errors.As(err, &pe) {
				return err
			}
			pr.failed++
			r.addNote(ctx, PiecePulls, p.Display(), "No se pudo traer: "+oneLine(issueimport.Reason(err)), "", p.URL) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		case res.unchanged:
			pr.existing++
		case res.created && res.unlinked != "":
			pr.unlinked++
			r.addNote(ctx, PiecePulls, p.Display(), res.unlinked, "", p.URL)
		case res.created:
			pr.created++
		default:
			pr.existing++
		}
		return pr.tick(ctx)
	})
}

// interrupted dice si err para la migración entera (una espera, el tope global o el apagado) y no solo ese pull request.
func interrupted(ctx context.Context, err error) bool {
	var wait *WaitError
	return err != nil && (errors.As(err, &wait) || errors.Is(err, issueimport.ErrBudget) || ctx.Err() != nil)
}

func (r *runner) noteOpenProposal(ctx context.Context, p PullRequest, number int32) {
	r.addNote(ctx, PiecePulls, p.Display(), fmt.Sprintf("Ya está aquí como propuesta #%d: lo que pasó después en el origen no la cambia", number), "", p.URL) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
}

func (r *runner) importOpen(ctx context.Context, ix *CommitIndex, o OpenPulls, p PullRequest, by store.User, viewer string) (pullResult, error) {
	source := r.m.Source
	_, err := r.s.Q.GetPullImport(ctx, store.GetPullImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: int32(p.Number)})
	if err == nil {
		return pullResult{unchanged: true}, nil
	}
	if !isNoRows(err) {
		return pullResult{}, err
	}
	before, err := r.s.Issues.ImportStateOf(ctx, r.cp, source+"/pulls", p.Number)
	if err != nil {
		return pullResult{}, err
	}
	if before.Known {
		return r.importAsIssue(ctx, p, "ya estaba como issue", nil) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	changes, err := o.PullChanges(ctx, p)
	if err != nil {
		return pullResult{}, err
	}
	if changes.Why != "" {
		return r.importAsIssue(ctx, p, changes.Why, nil)
	}
	at, err := r.place(ctx, ix, changes.MergeBase)
	if err != nil {
		return pullResult{}, err
	}
	// Con otro punto de partida, la propuesta podría deshacer sin chocar lo que el tronco cambió entretanto.
	if at.Tx == 0 || !at.Exact {
		return r.importAsIssue(ctx, p, "choca: su punto de partida no está en el tronco", nil) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	comments, err := r.conversationOf(ctx, p)
	if err != nil {
		return pullResult{}, err
	}
	labelIDs, _, err := r.labelIDs(ctx, p.Labels)
	if err != nil {
		return pullResult{}, err
	}
	text, err := r.pullBody(p, "")
	if err != nil {
		return pullResult{}, err
	}
	texts, err := r.commentBodies(ctx, comments, nil)
	if err != nil {
		return pullResult{}, err
	}
	author := r.person(p.Author)
	_, err = r.s.Proposals.Import(ctx, r.proj, by, proposals.Imported{
		Title: p.Title, Author: author, BaseTx: at.Tx, Files: changes.Files, Draft: p.Draft,
		ByWriter: viewer == "" || p.AuthorKey == "*" || strings.EqualFold(viewer, cmp.Or(p.AuthorKey, p.Author)),
	}, func(ctx context.Context, q store.Querier, n int) error {
		sub := proposals.Subject(r.cp, n)
		d, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: r.proj.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		if err := q.SetImportedDescription(ctx, store.SetImportedDescriptionParams{ID: d.ID, Body: issues.TrimBody(text), AuthorName: author, CreatedAt: tstz(p.CreatedAt)}); err != nil {
			return err
		}
		for i, c := range comments {
			if strings.TrimSpace(c.Body) == "" {
				continue
			}
			if _, err := q.InsertImportedConvComment(ctx, store.InsertImportedConvCommentParams{ProjectID: r.proj.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
				AuthorName: r.person(c.Author), Body: texts[i], CreatedAt: tstz(c.CreatedAt)}); err != nil {
				return err
			}
		}
		for _, id := range labelIDs {
			if _, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: id, ProjectID: r.proj.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, AppliedBy: author}); err != nil {
				return err
			}
		}
		return q.InsertOpenPullImport(ctx, store.InsertOpenPullImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: int32(p.Number),
			Proposal: int32(n), Title: clip(strings.TrimSpace(p.Title), 300), SourceUpdatedAt: tstz(p.UpdatedAt), ImportedBy: r.by})
	})
	if errors.Is(err, proposals.ErrImportedSecret) {
		return r.importAsIssue(ctx, p, proposals.ErrImportedSecret.Error(), comments)
	}
	var refused *proposals.Error
	if errors.As(err, &refused) && !refused.Busy && refused.Retry == 0 {
		return r.importAsIssue(ctx, p, oneLine(refused.Msg), comments)
	}
	if err != nil {
		return pullResult{}, err
	}
	return pullResult{created: true}, nil
}
