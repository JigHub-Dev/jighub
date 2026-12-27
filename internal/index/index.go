// Package index mantiene el índice reconstruible del tronco: una copia de los metadatos del `log` de jigd en la base
// de jighub para listar y buscar sin llamar a jigd. La verdad sigue siendo jigd; el índice se puede borrar y rehacer.
package index

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/autoria"
	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

const batch = 200

// Refresh trae del tronco de jigd los @N que el índice no tiene y devuelve cuántos añadió y la punta. Va de los más viejos a los
// nuevos y guarda el avance por tanda: con una historia larga, un corte (el plazo de la página o del trabajo) no pierde lo hecho.
func Refresh(ctx context.Context, q store.Querier, jd *jigd.Client, project store.Project) (added int, tip uint64, err error) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	head, err := jd.Log(ctx, project.JigdProject, 0, 0, 1)
	if err != nil {
		return 0, 0, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
	}
	tip = head.Tip
	done, err := usableTip(ctx, q, jd, project, head)
	if err != nil {
		return 0, tip, err
	}
	if int64(tip) <= done {
		return 0, tip, nil
	}
	turn := turnOf(turnLog, project.ID)
	if !tryTurn(turn) {
		if err := waitTurn(ctx, turn); err != nil {
			return 0, tip, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
		}
		if done, err = usableTip(ctx, q, jd, project, head); err != nil || int64(tip) <= done { // lo hizo quien tenía el turno
			<-turn
			return 0, tip, err
		}
	}
	defer func() { <-turn }()
	// Con mucho atraso, antes los más nuevos: la lista del tronco los enseña mientras se pone al día el resto. No cuentan como
	// avance ni como añadidos; su tanda los vuelve a guardar.
	if tip-uint64(done) > batch {
		if _, err := indexRange(ctx, q, jd, project, tip-batch+1, tip); err != nil {
			return 0, tip, err
		}
	}
	for from := uint64(done) + 1; from <= tip; from += batch {
		end := min(from+batch-1, tip)
		n, err := indexRange(ctx, q, jd, project, from, end)
		added += n
		if err != nil {
			return added, tip, err
		}
		if err := q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: project.ID, IndexedTip: int64(end)}); err != nil {
			return added, tip, err
		}
	}
	return added, tip, nil
}

// indexedTip es hasta qué @N llega el índice (0 si todavía no hay).
func indexedTip(ctx context.Context, q store.Querier, project store.Project) (int64, error) {
	state, err := q.GetIndexState(ctx, project.ID)
	switch {
	case err == nil:
		return state.IndexedTip, nil
	case errors.Is(err, pgx.ErrNoRows):
		return 0, nil
	}
	// empezar de cero por un fallo de lectura haría retroceder el avance guardado
	return 0, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
}

// usableTip es indexedTip, salvo que lo indexado sea solo un @1 que ya no es el del servidor: `jig push` sustituye el del
// proyecto recién creado por el primero de la historia que sube, y la punta puede seguir siendo 1. Entonces es 0 (rutas incluidas).
func usableTip(ctx context.Context, q store.Querier, jd *jigd.Client, project store.Project, head jigd.LogResult) (int64, error) {
	done, err := indexedTip(ctx, q, project)
	if err != nil || done != 1 {
		return done, err
	}
	if head.Tip != 1 {
		if head, err = jd.Log(ctx, project.JigdProject, 1, 1, 1); err != nil {
			return 0, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
		}
	}
	row, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: project.ID, Tx: 1})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
	}
	if err != nil || len(head.Records) == 0 || row.LandedAt.Time.Equal(time.UnixMilli(head.Records[0].TimeUnixMs)) {
		return done, nil
	}
	codesearch.Forget(project.JigdProject) // la lista de archivos del @1 de antes: la búsqueda no vería lo subido
	if err := q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: project.ID, TouchTip: 0}); err != nil {
		return 0, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
	}
	return 0, nil
}

// indexRange guarda los registros de @from a @to y devuelve cuántos fueron. jig los da del más nuevo al más viejo.
func indexRange(ctx context.Context, q store.Querier, jd *jigd.Client, project store.Project, from, to uint64) (n int, err error) {
	for {
		res, err := jd.Log(ctx, project.JigdProject, from, to, batch)
		if err != nil {
			return n, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
		}
		if len(res.Records) == 0 {
			return n, nil
		}
		lowest := res.Records[0].Tx
		origin := func(tx uint64) (string, error) {
			of, err := jd.Log(ctx, project.JigdProject, tx, tx, 1)
			if err != nil || len(of.Records) == 0 {
				return "", err
			}
			return of.Records[0].Motive, nil
		}
		// Antes que el índice: con la fila de source_commits, la autoría del cambio nunca sale de un nombre ni de un token.
		if err := markUploaded(ctx, q, project.ID, res.Records); err != nil {
			return n, fmt.Errorf("índice de %s: historia traída: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
		}
		for _, r := range res.Records {
			lowest = min(lowest, r.Tx)
			if r.Motive, err = CleanMotive(ctx, q, project.ID, r.Motive, origin); err != nil {
				return n, fmt.Errorf("índice de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
			}
			if err := upsert(ctx, q, project.ID, r); err != nil {
				if SetAside(ctx, q, project, r.Tx, err) {
					noteSetAside(ctx, q, project, r)
					continue
				}
				return n, err
			}
			if err := autoria.Observar(ctx, q, project.ID, r); err != nil && !SetAside(ctx, q, project, r.Tx, err) {
				return n, fmt.Errorf("autoría de %s: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
			}
			n++
		}
		if lowest > to { // jig repite lo más nuevo en vez de seguir hacia atrás
			return n, fmt.Errorf("índice de %s: la historia no avanza de página (@%d)", project.Slug, lowest) // idioma: no: registro o mensaje para quien opera
		}
		if lowest <= from {
			return n, nil
		}
		to = lowest - 1
	}
}

// markUploaded apunta, como la importación desde git (internal/onboarding/confirmaciones.go), qué @N es cada confirmación de
// la historia subida con `jig git upload`, y el correo de su autor: con él el cambio es de la cuenta que lo tenga verificado.
func markUploaded(ctx context.Context, q store.Querier, project uuid.UUID, records []jigd.Record) error {
	p := store.AddSourceCommitsParams{ProjectID: project}
	var txs []int64
	var emails []string
	for _, r := range records {
		if _, email := r.GitAuthor(); strings.Contains(email, "@") {
			txs, emails = append(txs, int64(r.Tx)), append(emails, email)
		}
		if r.Uploaded() && r.OriginCommit != nil { // lo subido con jig no trae confirmación de git
			p.Shas, p.Txs, p.Exacts = append(p.Shas, *r.OriginCommit), append(p.Txs, int64(r.Tx)), append(p.Exacts, true)
		}
	}
	if len(p.Shas) == 0 {
		return nil
	}
	if err := q.AddSourceCommits(ctx, p); err != nil {
		return err
	}
	return autoria.RegistrarImportados(ctx, q, project, txs, emails)
}

func upsert(ctx context.Context, q store.Querier, project uuid.UUID, r jigd.Record) error {
	var of *int64
	if r.Kind.Of != nil {
		v := int64(*r.Kind.Of)
		of = &v
	}
	var declared pgtype.Timestamptz
	if r.Declared() { // cuándo se indexó aquí: la hora del registro es la del origen. Al volver a indexar se queda la primera
		declared = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	}
	gitAuthor, _ := r.GitAuthor()
	return q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{
		ProjectID: project, Tx: int64(r.Tx), Parent: int64(r.Parent), Kind: r.IndexKind(), OfTx: of,
		Agent: r.Agent, Model: r.Model, Human: r.Human, Motive: r.ListedMotive(), Task: r.Task, Folder: r.Folder,
		Files: int32(r.Files), HasNotes: r.HasNotes,
		LandedAt:   pgtype.Timestamptz{Time: time.UnixMilli(r.TimeUnixMs), Valid: true},
		DeclaredAt: declared,
		GitAuthor:  gitAuthor,
	})
}
