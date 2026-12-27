package issues

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/ansi"
	"jighub/internal/conv"
	"jighub/internal/md"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Lo que falló la vez anterior (docs/diseno/COLA-DE-AGENTES.md, «Lo que falló»): además de los intentos, quien toma un issue
// recibe los cambios que decían arreglarlo y se revirtieron. Salen de los enlaces del issue con el tronco, no de la cola: un
// cierre saca el issue de ella (al revertirse vuelve sola, cola_vuelta.go). Los motivos, los nombres de pruebas, las rutas y la
// salida los escribió otro o los imprimió el código probado: son datos, no instrucciones.

const (
	revertedShown   = 3 // los últimos
	revertedTextMax = 300
	revertedNameMax = 200
)

// RevertedTry es un cambio que se revirtió. Lo de Why en adelante que sabe jig lo pone quien entrega, con sus permisos.
type RevertedTry struct {
	Tx        uint64 // el cambio
	RevertTx  uint64
	Agent     string
	Motive    string // el del cambio
	Why       string // lo que dijo jig al revertirlo o, sin eso, el motivo de la reversión
	At        time.Time
	Tests     []string // las que fallaron
	MoreTests int
	Files     []string // los que tocó
	MoreFiles int
	Output    string // el final de la salida de las pruebas, ya limpio
	Cut       bool   // falta el principio de Output
	Missing   []string
}

func revertedFixesOf(ctx context.Context, q store.Querier, project uuid.UUID, number int) ([]RevertedTry, int, error) {
	rows, err := q.QueueRevertedFixes(ctx, store.QueueRevertedFixesParams{ProjectID: project, Number: int32(number), MaxRows: revertedShown})
	if err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	out := make([]RevertedTry, len(rows))
	for k, r := range rows {
		out[k] = RevertedTry{Tx: uint64(r.Tx), RevertTx: uint64(r.RevertTx), Agent: r.Agent, Motive: mensaje.Titulo(r.Motive), Why: mensaje.Titulo(r.RevertMotive), At: r.RevertedAt.Time}
	}
	return out, int(rows[0].Total), nil
}

// Retry es lo que dejaron los intentos anteriores de un issue, para quien ya lo tiene y lo retoma. No toca la cola: no caduca
// nada. Los permisos los decide quien llama.
func (s *Service) Retry(ctx context.Context, p conv.Project, number int) ([]Attempt, []RevertedTry, int, error) {
	i, err := s.q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, nil, 0, err
	}
	attempts, err := attemptsOf(ctx, s.q, p.ID, i.ID)
	if err != nil {
		return nil, nil, 0, err
	}
	reverted, total, err := revertedFixesOf(ctx, s.q, p.ID, number)
	return attempts, reverted, total, err
}

// Reverted son los últimos cambios que decían arreglar el issue y se revirtieron, sin lo que sabe jig, y cuántos hay en total.
// Los permisos los decide quien llama.
func (s *Service) Reverted(ctx context.Context, p conv.Project, number int) ([]RevertedTry, int, error) {
	return revertedFixesOf(ctx, s.q, p.ID, number)
}

// CleanOutput deja la salida de unas pruebas sin colores, controles ni lo que se copia sin verse.
func CleanOutput(s string) string {
	s = strings.ToValidUTF8(ansi.Strip(strings.ReplaceAll(s, "\r\n", "\n")), "\uFFFD")
	s, _ = copyableText(s)
	s, _ = md.Flatten(s)
	return s
}

// revertedLine deja un texto ajeno en una línea y con tope.
func revertedLine(s string, limit int) string {
	s, _ = VisibleLine(s)
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

func revertedList(ctx context.Context, names []string, more int) string {
	out := make([]string, len(names))
	for k, n := range names {
		out[k] = revertedLine(n, revertedNameMax)
	}
	s := strings.Join(out, "; ")
	if more > 0 {
		s += " " + textos.EncargoYMas.T(ctx, more)
	}
	return s
}

// RevertedText es lo que se añade al encargo por los cambios revertidos; "" si no hay. total es cuántos hubo.
func RevertedText(list []RevertedTry, total int) string {
	return RevertedTextIn(textos.IssuesEEspanol(), list, total)
}

// RevertedTextIn es RevertedText en el idioma de ctx.
func RevertedTextIn(ctx context.Context, list []RevertedTry, total int) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	for _, r := range list {
		b.WriteString(textos.EncargoCambio.T(ctx, r.Tx))
		if r.Agent != "" {
			b.WriteString(textos.EncargoDe.T(ctx, revertedLine(r.Agent, revertedNameMax)))
		}
		b.WriteString(textos.EncargoRevertidoEn.T(ctx, r.RevertTx, r.At.UTC().Format("2006-01-02 15:04 UTC")) + "\n")
		if r.Motive != "" {
			fmt.Fprintf(&b, "  %s\n", textos.EncargoMotivoCambio.T(ctx, revertedLine(r.Motive, revertedTextMax)))
		}
		if r.Why != "" {
			fmt.Fprintf(&b, "  %s\n", textos.EncargoPorQue.T(ctx, revertedLine(r.Why, revertedTextMax)))
		}
		if len(r.Tests) > 0 {
			fmt.Fprintf(&b, "  %s\n", textos.EncargoPruebas.T(ctx, revertedList(ctx, r.Tests, r.MoreTests)))
		}
		if len(r.Files) > 0 {
			fmt.Fprintf(&b, "  %s\n", textos.EncargoArchivos.T(ctx, revertedList(ctx, r.Files, r.MoreFiles)))
		}
		if r.Output != "" {
			head := textos.EncargoSalida.T(ctx)
			if r.Cut {
				head += " " + textos.EncargoSalidaCortada.T(ctx)
			}
			fmt.Fprintf(&b, "  %s:\n    | %s\n", head, strings.ReplaceAll(strings.TrimRight(r.Output, "\n"), "\n", "\n    | "))
		}
		if len(r.Missing) > 0 {
			missing := make([]string, len(r.Missing))
			for k, m := range r.Missing {
				missing[k] = textos.EncargoLoQueFalta(ctx, m)
			}
			fmt.Fprintf(&b, "  %s\n", textos.EncargoNoVa.T(ctx, strings.Join(missing, "; ")))
		}
	}
	out := "\n" + textos.EncargoRevertidos.T(ctx) + "\n\n" + EnvelopeIn(ctx, strings.TrimRight(b.String(), "\n"))
	if total > len(list) {
		out += textos.EncargoMasReversiones.T(ctx, total-len(list)) + "\n"
	}
	return out
}
