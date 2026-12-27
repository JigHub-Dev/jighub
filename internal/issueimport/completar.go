package issueimport

// Completar lo que una importación cortada dejó a medias. Cada issue se guarda de una vez; sus relaciones y sus `#N` se
// ponen después, así que hasta entonces queda anotado como pendiente (issue_imports.pending) y la siguiente importación lo
// completa aunque en el origen no haya cambiado. Las imágenes se vuelven a mirar siempre (manager.go).

import (
	"context"

	"jighub/internal/conv"
)

// pendingIssue es un issue de origen ya completado, a falta de las relaciones o los `#N`, que se ponen al final. others
// dice que dependen de otros issues.
type pendingIssue struct {
	source string
	number int
	others bool
}

// finishIssue trae lo que le faltó a un issue ya guardado (here es su número aquí), sin volver a escribirlo.
func (m *Manager) finishIssue(ctx context.Context, x *run, prov Provider, p conv.Project, i Issue, here int, still func(bool) error) error {
	if err := still(false); err != nil {
		return err
	}
	links, err := x.readLinks(ctx, prov, i)
	if err != nil {
		return err
	}
	x.keepLinks(links)
	m.bringPictures(ctx, x, prov, p, here, i.Number)
	x.withRefs = append(x.withRefs, here)
	if !links.lost && !links.retry {
		x.pending = append(x.pending, pendingIssue{source: prov.Origin().Source, number: i.Number, others: true})
	}
	return nil
}

// settle quita la marca a los completados. Con la importación entera (whole) a todos; cortada por el cupo o por un tope,
// no a los que dependen de otros: el otro puede no haber entrado todavía.
func (m *Manager) settle(ctx context.Context, x *run, p conv.Project, whole bool) error {
	numbers := map[string][]int{} // por origen
	for _, i := range x.pending {
		if i.others && !whole {
			continue
		}
		numbers[i.source] = append(numbers[i.source], i.number)
	}
	for source, list := range numbers {
		if err := m.svc.SettleImports(ctx, p, source, list); err != nil {
			return err
		}
	}
	x.pending = nil
	return nil
}
