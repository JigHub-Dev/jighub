package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// Abrir un issue que parte de algo ya escrito en el proyecto: `from_comment` lo empieza citando un comentario y
// `copy_of` copia otro issue.

type issueOrigin struct {
	quote  string             // la cita que va delante de la descripción
	copied *issues.CopySource // el issue copiado
}

// issueSource pone en ci lo que sale del issue copiado (título, texto y clase, si no vienen) y prepara la cita. Con
// falso ya contestó.
func (a *API) issueSource(w http.ResponseWriter, r *http.Request, p store.Project, cp conv.Project, in issueNewIn, ci *issues.CreateInput) (issueOrigin, bool) {
	var out issueOrigin
	if in.FromComment != "" && in.CopyOf != 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`from_comment` y `copy_of` no van juntos.")
		return out, false
	}
	if in.CopyOf != 0 {
		src, err := a.iss.Issues.CopyOf(r.Context(), cp, in.CopyOf)
		if errors.Is(err, issues.ErrNotFound) {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`copy_of`: ese issue no existe en este proyecto.")
			return out, false
		} else if err != nil {
			a.failIssue(w, err)
			return out, false
		}
		if strings.TrimSpace(ci.Title) == "" {
			ci.Title = src.Title
		}
		if strings.TrimSpace(ci.Body) == "" {
			ci.Body = src.Body
		} else {
			ci.Body = issues.WithCopyNote(ci.Body, in.CopyOf)
		}
		if ci.Kind == "" {
			ci.Kind = src.Kind
		}
		out.copied = &src
	}
	if in.FromComment != "" {
		quote, err := a.issueQuote(r, p, cp, in.FromComment)
		if err != nil {
			a.failIssue(w, err)
			return out, false
		}
		if quote == "" {
			fail(w, http.StatusUnprocessableEntity, "not_citable", "`from_comment`: no es un comentario de este proyecto que se pueda citar.")
			return out, false
		}
		out.quote = quote
	}
	return out, true
}

// issueQuote es la cita del comentario; vacía si no se puede repetir su texto: de otro proyecto, borrado, pendiente de
// enviar, oculto (tampoco por quien modera: citarlo lo volvería a publicar) o de una sección apagada.
func (a *API) issueQuote(r *http.Request, p store.Project, cp conv.Project, idText string) (string, error) {
	ctx := r.Context()
	id, err := uuid.Parse(idText)
	if err != nil {
		return "", nil
	}
	c, err := a.iss.Conv.Comment(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, conv.ErrNotFound) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if c.ProjectID != p.ID || c.DeletedAt.Valid || c.PendingBy != nil || strings.TrimSpace(c.Body) == "" {
		return "", nil
	}
	switch c.SubjectKind {
	case "land", "issue", "proposal", "discussion":
	default:
		return "", nil
	}
	if _, off := secciones.FirstOff(p, secciones.ForSubject(c.SubjectKind)); off {
		return "", nil
	}
	if hidden, err := a.iss.Conv.IsHidden(ctx, c.ID); err != nil || hidden {
		return "", err
	}
	if c.SubjectKind == "discussion" {
		if held, err := a.discussionHidden(ctx, p.ID, c.SubjectKey); err != nil || held {
			return "", err
		}
	}
	quote, _ := a.iss.Conv.IssueQuote(ctx, c, "/"+cp.OrgSlug+"/"+p.Slug)
	return quote, nil
}

// copyClassification pone en ci la clasificación del issue copiado, salvo lo que la petición ya dice.
func copyClassification(in issueNewIn, src *issues.CopySource, ci *issues.CreateInput) {
	if in.Labels == nil {
		ci.LabelIDs = src.LabelIDs
	}
	if in.Assignees == nil {
		ci.Assignees = src.Assignees
	}
	if in.Milestone == nil {
		ci.MilestoneID = src.MilestoneID
	}
	if in.Type == nil {
		ci.TypeID = src.TypeID
	}
	if in.Estimate == nil {
		ci.Estimate = src.Estimate
	}
}

// discussionHidden dice si la discusión está oculta por moderación.
func (a *API) discussionHidden(ctx context.Context, project uuid.UUID, key string) (bool, error) {
	n, err := strconv.ParseInt(key, 10, 32)
	if err != nil {
		return false, nil
	}
	d, err := a.d.Q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: project, Number: int32(n)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && d.Hidden, err
}
