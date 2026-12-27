package live

// Lo último avisado de los troncos que no son el principal. Se guarda en la base: tras un arranque se sigue desde ahí, así lo
// que entró o se probó con jighub parado también se avisa, y lo ya avisado no se repite.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// born es desde cuándo corre este proceso: de un proyecto del que no hay nada guardado, lo anterior no se avisa.
var born = time.Now()

type trunkSeen struct {
	Tx    uint64 `json:"tx,omitempty"`     // último @N avisado
	RunMs int64  `json:"run_ms,omitempty"` // última corrida del verificador avisada
}

type seenTrunks struct {
	// AtMs es desde cuándo se cuenta lo de un tronco sin apunte (por ejemplo, el creado con jighub parado).
	AtMs   int64                `json:"at_ms"`
	Trunks map[string]trunkSeen `json:"trunks"`
	dirty  bool
}

// mark apunta lo avisado de un tronco.
func (s *seenTrunks) mark(trunk string, m trunkSeen) {
	if s.Trunks[trunk] != m {
		s.Trunks[trunk], s.dirty = m, true
	}
}

// seenOf carga lo guardado del proyecto, una vez por estado.
func (w *Watcher) seenOf(ctx context.Context, p store.Project, st *projState) (*seenTrunks, error) {
	if st.trunkSeen != nil {
		return st.trunkSeen, nil
	}
	raw, err := w.Q.GetSeenTrunks(ctx, p.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("lo avisado de los troncos: %w", err) // idioma: no (va al registro)
	}
	s := &seenTrunks{}
	if len(raw) > 0 && json.Unmarshal(raw, s) != nil {
		s = &seenTrunks{} // ilegible: como si no hubiera nada
	}
	if s.AtMs == 0 {
		s.AtMs = born.UnixMilli()
	}
	if s.Trunks == nil {
		s.Trunks = map[string]trunkSeen{}
	}
	st.trunkSeen = s
	return s, nil
}

// saveSeenTrunks guarda lo avisado si cambió. Con la pasada entera bien, `read` (cuando empezó) pasa a ser el punto de partida de
// los troncos sin apunte.
func (w *Watcher) saveSeenTrunks(ctx context.Context, p store.Project, st *projState, read time.Time, whole bool) error {
	s := st.trunkSeen
	if s == nil || !s.dirty {
		return nil
	}
	if whole {
		s.AtMs = read.UnixMilli()
	}
	raw, err := json.Marshal(s)
	if err == nil {
		err = w.Q.SaveSeenTrunks(ctx, store.SaveSeenTrunksParams{ProjectID: p.ID, Seen: raw})
	}
	if err != nil {
		return fmt.Errorf("guardar lo avisado de los troncos: %w", err) // idioma: no (va al registro)
	}
	s.dirty = false
	return nil
}
