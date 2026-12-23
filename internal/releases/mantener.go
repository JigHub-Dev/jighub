package releases

// Mantener una versión que salió de un tronco que no es principal: lo que lleva y no está en el tronco del que salió (la
// siguiente saldría sin ello), lo que entró allí después y aún no salió en ninguna, y el
// tronco cerrado o a punto de cerrarse por inactividad, que ya no admitiría un arreglo. Se dice en la lista de la versión
// (antes_de_publicar.go).

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// closingSoon es desde cuándo el cierre del tronco de una versión es un aviso y no solo un dato.
const closingSoon = 7 * 24 * time.Hour

// LatestOnTrunk es la versión publicada que llega más lejos en un tronco: su etiqueta y su @K de ese tronco. Sin ninguna, "".
func (s *Service) LatestOnTrunk(ctx context.Context, p store.Project, trunk string) (tag string, tx uint64, err error) {
	row, err := s.q.PreviousRelease(ctx, store.PreviousReleaseParams{ProjectID: p.ID, Trunk: TrunkName(trunk), Tx: math.MaxInt64})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	return row.Tag, uint64(row.Tx), nil
}

// HasNewerOnTrunk dice si después de rel salió otra versión publicada de su mismo tronco.
func (s *Service) HasNewerOnTrunk(ctx context.Context, p store.Project, rel Release) (bool, error) {
	_, tx, err := s.LatestOnTrunk(ctx, p, rel.Trunk)
	return tx > rel.Tx, err
}

// maintenance añade lo que hay que saber del tronco de rel para seguir arreglándola. De una publicada a la que ya siguió otra
// de su tronco no hay nada que decir.
func maintenance(add func(code, state, format string, a ...any), rel Release, line ReadyLine) {
	if rel.OnPrincipal() || !line.Known || !rel.Draft && line.Newer {
		return
	}
	trunk := TrunkName(rel.Trunk)
	if names := pendingUpTo(rel, line); names != "" {
		add("pending", CheckWarn, "Lleva cambios que no están en %s (%s): si no se llevan allí, la siguiente versión puede salir sin ellos.", TrunkName(line.PendingTo), names)
	}
	if !rel.Draft && line.Tip > rel.Tx {
		add("unreleased", CheckInfo, "En %s hay cambios después de esta versión (va por %s) que no han salido en ninguna.", trunk, TxRef(rel.Trunk, line.Tip))
	}
	switch {
	case line.Closed:
		add("trunk", CheckInfo, "El tronco %s está cerrado y no se reabre: un arreglo de esta versión saldría de un tronco nuevo nacido de %s.", trunk, rel.Ref())
	case !line.ClosesAt.IsZero():
		state := CheckInfo
		if time.Until(line.ClosesAt) <= closingSoon {
			state = CheckWarn
		}
		add("trunk", state, "jig cerrará el tronco %s el %s si no entra nada, y cerrado no se reabre. Para seguir arreglando esta versión, crea un tronco que se conserve nacido de %s.", trunk, line.ClosesAt.UTC().Format(time.DateOnly), rel.Ref())
	}
}

// maxPending son los tramos sin llevar que se nombran.
const maxPending = 5

// pendingUpTo escribe los tramos que rel lleva y que no se han llevado a su origen: «v1@2, v1@4..@6».
func pendingUpTo(rel Release, line ReadyLine) string {
	var out []string
	for _, r := range line.Pending {
		if r.From > rel.Tx {
			continue
		}
		s := TxRef(rel.Trunk, r.From)
		if to := min(r.To, rel.Tx); to > r.From {
			s += "..@" + strconv.FormatUint(to, 10)
		}
		out = append(out, s)
	}
	if len(out) > maxPending {
		out = append(out[:maxPending], "y más")
	}
	return strings.Join(out, ", ")
}
