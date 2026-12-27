package issues

import (
	"context"
	"fmt"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/textos"
)

// Lo que rodea a un issue repartido y que su encargo no dice: de qué es parte y en qué quedaron aquello de lo que dependía y
// sus propias partes, con el @N que cerró cada uno, para que quien lo toma parta de esos cambios en vez de buscarlos o rehacerlos.

// contextDeps es cuántas dependencias cerradas, y cuántas partes, se cuentan.
const contextDeps = 10

// ContextText es lo que se añade al encargo de quien toma el issue `number`; "" si no tiene padre ni nada cerrado alrededor.
// jigProject es el proyecto de jig. Los permisos (leer el proyecto) los decide quien llama; las relaciones con otros proyectos
// no se cuentan.
func (s *Service) ContextText(ctx context.Context, p conv.Project, jigProject string, number int) (string, error) {
	say := briefLanguage(ctx)
	rel, err := s.Relations(ctx, p, number)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if rel.Parent != nil {
		title, _ := VisibleLine(rel.Parent.Title)
		b.WriteString(textos.EncargoParteDe.T(say, rel.Parent.Number, title) + "\n")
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
				b.WriteString(textos.EncargoSinHacer.T(say) + "\n")
			case i.ClosedByLand(p.ID, i.ClosedByTx): // solo si el @N es de este proyecto
				b.WriteString(textos.EncargoEntroEn.T(say, i.ClosedByTx, i.ClosedByTx, shellWord(jigProject)) + "\n")
			default:
				b.WriteString(textos.EncargoResuelto.T(say) + "\n")
			}
		}
		return nil
	}
	if err := related(textos.EncargoDependia.T(say), rel.BlockedBy); err != nil {
		return "", err
	}
	if err := related(textos.EncargoSuParte.T(say), rel.Children); err != nil {
		return "", err
	}
	if b.Len() == 0 {
		return "", nil
	}
	return "\n" + textos.EncargoContexto.T(say) + "\n\n" + EnvelopeIn(say, b.String()), nil
}
