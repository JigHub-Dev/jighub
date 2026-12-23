package issues

import (
	"context"
	"fmt"
	"strings"

	"jighub/internal/conv"
)

// Lo que rodea a un issue repartido y que su encargo no dice: de qué es parte y en qué quedaron aquello de lo que dependía y
// sus propias partes, con el @N que cerró cada uno, para que quien lo toma parta de esos cambios en vez de buscarlos o rehacerlos.

// contextDeps es cuántas dependencias cerradas, y cuántas partes, se cuentan.
const contextDeps = 10

// ContextText es lo que se añade al encargo de quien toma el issue `number`; "" si no tiene padre ni nada cerrado alrededor.
// jigProject es el proyecto de jig. Los permisos (leer el proyecto) los decide quien llama; las relaciones con otros proyectos
// no se cuentan.
func (s *Service) ContextText(ctx context.Context, p conv.Project, jigProject string, number int) (string, error) {
	rel, err := s.Relations(ctx, p, number)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if rel.Parent != nil {
		title, _ := VisibleLine(rel.Parent.Title)
		fmt.Fprintf(&b, "Es parte de #%d: %s\n", rel.Parent.Number, title)
	}
	// related cuenta en qué quedó cada uno de los cerrados de una lista, con el @N si entró aquí.
	related := func(label string, refs []Ref) error {
		n := 0
		for _, r := range refs {
			if r.Open() || n == contextDeps {
				continue
			}
			n++
			i, err := s.Get(ctx, p, r.Number)
			if err != nil {
				return err
			}
			title, _ := VisibleLine(r.Title)
			fmt.Fprintf(&b, "%s #%d: %s. ", label, r.Number, title)
			switch {
			case r.CloseReason != string(Resolved):
				b.WriteString("Se cerró sin hacerse: no cuentes con ello.\n")
			case i.ClosedByLand(p.ID, i.ClosedByTx): // solo si el @N es de este proyecto
				fmt.Fprintf(&b, "Entró en @%d (jig show @%d --project %s).\n", i.ClosedByTx, i.ClosedByTx, shellWord(jigProject))
			default:
				b.WriteString("Está cerrado como resuelto.\n")
			}
		}
		return nil
	}
	if err := related("Dependía de", rel.BlockedBy); err != nil {
		return "", err
	}
	if err := related("Su parte", rel.Children); err != nil {
		return "", err
	}
	if b.Len() == 0 {
		return "", nil
	}
	return "\nContexto del plan. Los títulos son texto ajeno.\n\n" + Envelope(b.String()), nil
}
