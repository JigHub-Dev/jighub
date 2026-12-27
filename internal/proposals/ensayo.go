package proposals

// Lo que jighub le pregunta o no puede pedirle a jig: el ensayo del injerto antes de unir (`graft` con `dry_run`) y los dos
// motivos por los que la instalación no deja escribir en jig (falta `act_as`, o jigd está al otro lado de la red).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ActAsMessage es lo que se dice cuando jig no deja a jighub declarar la autoría de otra persona. Quién puede arreglarlo y cómo
// lo añade la web según quién esté mirando.
const ActAsMessage = "A esta instalación le falta un permiso para anotar quién escribió el cambio. Solo lo puede dar quien administra la instalación." // idioma: no (la web la compara y pone su texto)

// ErrActAs es el `Forbidden` de `act_as` en `land` o `graft`.
type ErrActAs struct{}

func (e *ErrActAs) Error() string { return ActAsMessage }

// Unwrap hace que se trate como los demás fallos que se enseñan tal cual.
func (e *ErrActAs) Unwrap() error {
	return &Error{Msg: ActAsMessage, Dicho: textos.RevisionUnionActAs.T}
}

// forbidden traduce un `Forbidden` de jig.
func forbidden(je *jigd.Error) error {
	if refusedByRole(je) {
		return diTexto1(textos.RevisionUnionNoSePuede, jigd.Plain(je))
	}
	if jigd.NeedsActAs(je) {
		return &ErrActAs{}
	}
	return fail("%s", jigd.Plain(je))
}

// DelegatesAuthor dice si jig deja declarar al autor de un cambio ajeno (`act_as`), que hace falta para unir y para probar antes
// de unir. Si no se puede saber contesta true: el fallo se verá, con su motivo, al intentarlo.
func (s *Service) DelegatesAuthor(ctx context.Context, p store.Project) bool {
	ok, err := s.jig.ActAsAllowed(ctx, p.JigdProject)
	if err != nil {
		slog.Debug("propuestas: no se pudo comprobar act_as", "error", err)
		return true
	}
	return ok
}

const checkRehearsal = "jig-ensayo" // resultado del último ensayo (la primera línea del detalle dice de qué estado es)

// rehearsed es lo que jig contestó sobre cómo entraría la propuesta.
type rehearsed struct {
	clashes  []Clash // archivos que chocarían; vacío si entra limpia
	asked    bool    // jig contestó
	outdated string  // jigd demasiado viejo: el mensaje de versión del cliente
}

// rehearse ensaya en jig el injerto del tronco de la propuesta en principal. Solo pregunta cuando principal cambió alguno de sus
// archivos desde la base: con los archivos iguales que en el origen no hay nada que pueda chocar.
// El resultado se guarda por estado (tronco y contenido de esos archivos) y no se vuelve a preguntar mientras no cambien.
func (s *Service) rehearse(ctx context.Context, p store.Project, pr Proposal, m mergePlan) rehearsed {
	if pr.Draft || pr.PendingApproval != "" {
		return rehearsed{}
	}
	h := sha256.New()
	moved := false
	for _, it := range m.items {
		if it.moved {
			moved = true
			fmt.Fprintf(h, "%q %s\n", it.change.Path, it.curHash)
		}
	}
	if !moved {
		return rehearsed{}
	}
	row, have, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil || !have || row.ClosedAt.Valid || int(row.Rev) != pr.Rev {
		return rehearsed{}
	}
	key := fmt.Sprintf("%s@%d %s", row.Name, row.Tip, hex.EncodeToString(h.Sum(nil))[:16])
	if last := s.lastCheck(ctx, pr, checkRehearsal); last != nil {
		var saved []Clash
		if k, body, _ := strings.Cut(last.Detail, "\n"); k == key && json.Unmarshal([]byte(body), &saved) == nil {
			return rehearsed{asked: true, clashes: saved}
		}
	}
	mu := s.lockFor(pr.ID)
	if !mu.TryLock() {
		return rehearsed{} // se está subiendo o uniendo: se pregunta en la siguiente mirada
	}
	defer mu.Unlock()
	// Por red el ensayo es de quien mira: si no puede escribir, jighub no le da token y la propuesta se enseña sin ensayo.
	res, err := s.jig.GraftRehearsal(asRequester(ctx), jigd.GraftInput{
		Project: p.JigdProject, Source: fmt.Sprintf("%s@2..%s@%d", row.Name, row.Name, row.Tip),
		Motive: fmt.Sprintf("Ensayar la propuesta #%d", pr.Number), Agent: "jighub", Squash: true, // idioma: no (motivo que recibe jig)
	})
	if err != nil {
		var je *jigd.Error
		if errors.As(err, &je) && je.Code == jigd.CodeOutdated {
			return rehearsed{outdated: jigd.Plain(err)}
		}
		slog.Debug("propuestas: ensayo del injerto", "propuesta", pr.Number, "error", err)
		return rehearsed{}
	}
	out := rehearsed{asked: true}
	if !res.Clean {
		out.clashes = clashesOf(res.Conflicts)
		if len(out.clashes) == 0 {
			said := says(textos.RevisionUnionChoqueSinDecir)
			out.clashes = []Clash{{Path: "archivos que jig no nombró", Why: said.es(), say: said}} // idioma: no (la ruta es un dato)
		}
	}
	state := "ok"
	if len(out.clashes) > 0 {
		state = "fail"
	}
	body, _ := json.Marshal(out.clashes)
	_ = s.q.UpsertProposalCheck(ctx, store.UpsertProposalCheckParams{ProposalID: pr.ID, Rev: int32(pr.Rev), Name: checkRehearsal, State: state,
		Detail: key + "\n" + string(body)})
	return out
}

func (s *Service) lastCheck(ctx context.Context, pr Proposal, name string) *store.ProposalCheck {
	cs, err := s.q.ListProposalChecks(ctx, store.ListProposalChecksParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return nil
	}
	for i := range cs {
		if cs[i].Name == name {
			return &cs[i]
		}
	}
	return nil
}
