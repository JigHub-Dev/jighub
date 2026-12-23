package issues

import (
	"context"
	"strconv"
	"strings"

	"jighub/internal/conv"
)

// Abrir un issue copiando otro del mismo proyecto. La copia lleva el título, la descripción y cómo está clasificado; no
// el estado, los comentarios, las relaciones ni la fecha límite.

// CopySource es lo que un issue pone en su copia. TypeName es el nombre de TypeID, para el formulario.
type CopySource struct {
	CreateInput
	TypeName string
}

// CopyNote es la línea que enlaza la copia con su original.
func CopyNote(number int) string { return "Copia de #" + strconv.Itoa(number) + "." }

// WithCopyNote pone la nota detrás del texto.
func WithCopyNote(body string, number int) string {
	if body = strings.TrimSpace(body); body != "" {
		body += "\n\n"
	}
	return body + CopyNote(number) + "\n"
}

// CopyOf devuelve lo que llevaría una copia del issue number. Una descripción oculta por moderación no se copia, y un
// responsable que ya no puede serlo se deja fuera.
func (s *Service) CopyOf(ctx context.Context, p conv.Project, number int) (CopySource, error) {
	i, err := s.Load(ctx, p, number)
	if err != nil {
		return CopySource{}, err
	}
	d, err := s.conv.Description(ctx, Subject(p, number))
	if err != nil {
		return CopySource{}, err
	}
	// Description ya viene vacía si se borró o está oculta.
	out := CopySource{CreateInput: CreateInput{Title: i.Title, Body: WithCopyNote(d.Raw, number), Kind: i.Kind,
		MilestoneID: i.MilestoneID, TypeID: i.TypeID, Estimate: i.EstimateLabel}, TypeName: i.Type}
	for _, l := range i.Labels {
		out.LabelIDs = append(out.LabelIDs, l.ID)
	}
	for _, a := range i.Assignees {
		if s.CheckAssignees(ctx, p, []string{a.Name}) == nil {
			out.Assignees = append(out.Assignees, a.Name)
		}
	}
	return out, nil
}
