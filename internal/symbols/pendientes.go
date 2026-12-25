package symbols

// Lo que la cola recuerda del índice de principal: hasta qué @N quedó completo (trunk_index_state). Desde ahí basta con mirar lo
// que cambió después, que no crece con la historia.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// analyzerVersion se sube cuando cambia qué se indexa o cómo: el índice se vuelve a repasar entero.
const analyzerVersion = 1

// indexRules resume de qué depende que un archivo tenga que estar indexado.
func indexRules(files, bytes int64) string {
	return fmt.Sprintf("%d|%d|%d|%s", analyzerVersion, files, bytes, strings.Join(Extensions(), ","))
}

// IndexPending es IndexUpTo para el trabajo de la cola: mira solo lo posterior al último @N completo, y el árbol entero cuando eso
// no basta (nunca se completó, se invalidó, cambiaron las reglas, el proyecto pasa del tope o se pide un @N anterior a la punta).
func (s *Service) IndexPending(ctx context.Context, p store.Project, tx uint64, maxFiles int, budget time.Duration) (indexed, remaining int, err error) {
	st, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.IndexUpTo(ctx, p, tx, maxFiles, budget)
	}
	if err != nil {
		return 0, 0, err
	}
	files, bytes := projectLimits()
	rules := indexRules(files, bytes)
	l := s.nuevoLote(p, tx, time.Now().Add(budget))
	complete := func(nFiles, nBytes int64) error {
		return s.Q.SetSymbolState(ctx, store.SetSymbolStateParams{ProjectID: p.ID, Epoch: st.SymbolEpoch, Tx: int64(tx),
			Files: nFiles, Bytes: nBytes, Rules: rules})
	}

	// Antes de la punta pudieron retirarse versiones (PruneSymbolVersions): lo apuntado solo vale desde ella.
	if st.SymbolTx > 0 && st.SymbolRules == rules && int64(tx) >= st.SymbolTx && int64(tx) >= st.TouchTip {
		if int64(tx) == st.SymbolTx {
			return 0, 0, nil
		}
		pending, nFiles, nBytes, changed, err := s.changedSince(ctx, p, st, tx)
		if err != nil {
			return 0, 0, err
		}
		// Con más archivos que el tope, cuáles entran depende del orden de todas las rutas.
		if !changed || (st.SymbolFiles <= files && st.SymbolBytes <= bytes && nFiles <= files && nBytes <= bytes) {
			if len(pending) > 0 {
				if indexed, err = l.indexar(ctx, pending[:min(len(pending), maxFiles)]); err != nil {
					return indexed, 0, err
				}
				// se vuelve a preguntar: indexar puede no haber guardado (disco lleno)
				if pending, _, _, _, err = s.changedSince(ctx, p, st, tx); err != nil {
					return indexed, 0, err
				}
			}
			if len(pending) > 0 {
				return indexed, len(pending), nil
			}
			return indexed, 0, complete(nFiles, nBytes)
		}
	}

	for indexed < maxFiles && !l.acabado(ctx) {
		limit := min(tandaArchivos, maxFiles-indexed)
		batch, err := s.Missing(ctx, p, tx, limit)
		if err != nil {
			return indexed, 0, err
		}
		done, err := l.indexar(ctx, batch)
		indexed += done
		if err != nil {
			return indexed, 0, err
		}
		if len(batch) < limit || done == 0 {
			break
		}
	}
	c, err := s.Q.SymbolCoverage(ctx, store.SymbolCoverageParams{ProjectID: p.ID, Tx: int64(tx), Exts: Extensions(), MaxFiles: files, MaxBytes: bytes})
	if err != nil || c.Missing > 0 {
		return indexed, int(c.Missing), err
	}
	return indexed, 0, complete(c.Files, c.Bytes)
}

// changedSince son los archivos sin indexar entre los tocados desde el último @N completo, con las cuentas del tope ya ajustadas.
// changed dice si se tocó algún archivo de código.
func (s *Service) changedSince(ctx context.Context, p store.Project, st store.TrunkIndexState, tx uint64) (pending []MissingFile, files, bytes int64, changed bool, err error) {
	rows, err := s.Q.SymbolChangedSince(ctx, store.SymbolChangedSinceParams{ProjectID: p.ID, Since: st.SymbolTx, Tx: int64(tx), Exts: Extensions()})
	if err != nil {
		return nil, 0, 0, false, err
	}
	weight := func(size int64) int64 {
		if size > MaxBytes {
			return 0
		}
		return size
	}
	files, bytes = st.SymbolFiles, st.SymbolBytes
	for _, r := range rows {
		if r.OldOp != "delete" {
			files, bytes = files-1, bytes-weight(r.OldSize)
		}
		if r.Op == "delete" {
			continue
		}
		files, bytes = files+1, bytes+weight(r.Size)
		if !r.Indexed {
			pending = append(pending, MissingFile{Path: r.Path, Tx: uint64(r.Tx), Size: r.Size})
		}
	}
	return pending, files, bytes, len(rows) > 0, nil
}
