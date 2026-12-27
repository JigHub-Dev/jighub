package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// pathBatch es cuántos archivos de un @N van en cada INSERT (un @N importado puede tocar decenas de miles).
const pathBatch = 2000

// pageBatch es lo más que pide quien tiene a alguien esperando la respuesta (la web y la API piden 80).
const pageBatch = 100

// showCap es cuántas rutas lista como mucho `show` de jig; `files` dice cuántas tocó el cambio.
const showCap = 1000

type pathRow struct {
	Path string `json:"path"`
	Op   string `json:"op"`
	Size int64  `json:"size"`
}

// RefreshPaths pone al día el índice de rutas tocadas (path_touch): por cada @N nuevo pide `show` y guarda los archivos que
// cambió. Es la fuente de «último cambio» de cada entrada del explorador, de la historia de un archivo, de la lista de
// archivos de la paleta y de las versiones que recorre la autoría por línea. Hasta que jig tenga `tree` y `blame`
// (docs/PETICIONES-A-JIG.md) es la forma barata de responderlo sin una llamada por archivo.
//
// Procesa hasta max @N por llamada (0 es sin tope) y devuelve cuántos hizo y hasta dónde llegó. Cada @N es idempotente:
// borra sus filas antes de insertarlas, así que repetir tras un corte no duplica nada.
//
// Solo una llamada a la vez por proyecto. Si otra ya está en ello, esta la espera y sigue desde donde quedó; salvo la de una
// página (max de hasta pageBatch) cuando queda más de lo que haría, que vuelve enseguida sin hacer nada.
func RefreshPaths(ctx context.Context, q store.Querier, jd *jigd.Client, project store.Project, max int) (done int, upTo uint64, err error) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	read := func() (store.TrunkIndexState, error) {
		state, err := q.GetIndexState(ctx, project.ID)
		if err != nil {
			err = fmt.Errorf("índice de rutas de %s: el índice del tronco aún no existe: %w", project.Slug, err) // idioma: no: registro o mensaje para quien opera
		}
		return state, err
	}
	turn := turnOf(turnPaths, project.ID)
	if !tryTurn(turn) {
		state, err := read()
		if err != nil {
			return 0, 0, err
		}
		if max > 0 && max <= pageBatch && state.IndexedTip-state.TouchTip > int64(max) {
			return 0, uint64(state.TouchTip), nil
		}
		if err := waitTurn(ctx, turn); err != nil {
			return 0, uint64(state.TouchTip), err
		}
	}
	defer func() { <-turn }()
	state, err := read()
	if err != nil {
		return 0, 0, err
	}
	upTo = uint64(state.TouchTip)
	for tx := uint64(state.TouchTip) + 1; tx <= uint64(state.IndexedTip); tx++ {
		if max > 0 && done >= max {
			break
		}
		if err := ctx.Err(); err != nil {
			return done, upTo, err
		}
		show, err := jd.Show(ctx, project.JigdProject, tx)
		if err != nil {
			return done, upTo, fmt.Errorf("índice de rutas de %s: @%d: %w", project.Slug, tx, err) // idioma: no: registro o mensaje para quien opera
		}
		rows, err := allChanges(ctx, jd, project.JigdProject, tx, show) // antes de borrar: con jig por medio tarda
		if err != nil {
			return done, upTo, fmt.Errorf("índice de rutas de %s: @%d: %w", project.Slug, tx, err) // idioma: no: registro o mensaje para quien opera
		}
		if err := q.DeletePathTouchesAt(ctx, store.DeletePathTouchesAtParams{ProjectID: project.ID, Tx: int64(tx)}); err != nil {
			return done, upTo, err
		}
		for batch := range slices.Chunk(rows, pathBatch) {
			touches, err := json.Marshal(batch)
			if err != nil {
				return done, upTo, err
			}
			if err := q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: project.ID, Tx: int64(tx), Touches: touches}); err != nil {
				if SetAside(ctx, q, project, tx, err) {
					break
				}
				return done, upTo, fmt.Errorf("índice de rutas de %s: guardando @%d: %w", project.Slug, tx, err) // idioma: no: registro o mensaje para quien opera
			}
		}
		if err := q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: project.ID, TouchTip: int64(tx)}); err != nil {
			return done, upTo, err
		}
		done++
		upTo = tx
	}
	return done, upTo, nil
}

// RepairPaths completa los @N de los que una versión anterior guardó solo las 1000 rutas que lista `show`, y dice cuántos completó.
// Solo añade las rutas que faltan (en una sentencia por @N): no estorba a quien lee, pueden hacerlo varios a la vez y, hecho, no
// vuelve a encontrar nada. Se mira en cada vuelta y no una sola vez porque la versión anterior puede seguir indexando mientras entra
// la nueva.
func RepairPaths(ctx context.Context, q store.Querier, jd *jigd.Client, project store.Project) (int, error) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	txs, err := q.CutPathTouchTxs(ctx, project.ID)
	if err != nil {
		return 0, err
	}
	for done, tx := range txs {
		show, err := jd.Show(ctx, project.JigdProject, uint64(tx))
		if err != nil {
			return done, fmt.Errorf("@%d: %w", tx, err)
		}
		rows, err := allChanges(ctx, jd, project.JigdProject, uint64(tx), show)
		if err != nil {
			return done, fmt.Errorf("@%d: %w", tx, err)
		}
		touches, err := json.Marshal(rows)
		if err != nil {
			return done, err
		}
		if err := q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: project.ID, Tx: tx, Touches: touches}); err != nil {
			return done, fmt.Errorf("@%d: %w", tx, err)
		}
		// rutas nuevas en un @N ya pasado: mirar solo lo posterior no las vería
		if err := q.ResetSymbolState(ctx, project.ID); err != nil {
			return done, err
		}
	}
	if len(txs) == 0 {
		return 0, nil
	}
	return len(txs), staleDerived(ctx, q, project.ID)
}

// staleDerived marca para rehacer lo que se calculó con la lista cortada: los lenguajes y la licencia, y la tarjeta de la galería.
// Sin esto seguirían igual hasta que el tronco avance. Lo que muestran se conserva mientras tanto.
func staleDerived(ctx context.Context, q store.Querier, project uuid.UUID) error {
	f, err := q.GetProjectFacets(ctx, project)
	if err == nil {
		err = q.UpsertProjectFacets(ctx, store.UpsertProjectFacetsParams{ProjectID: project, Languages: f.Languages, License: f.License})
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	g, err := q.GetProjectGallery(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.UpsertProjectGallery(ctx, store.UpsertProjectGalleryParams{
		ProjectID: project, Summary: g.Summary, Image: g.Image, ChangedAt: g.ChangedAt, Score: g.Score, Sunk: g.Sunk,
	})
}

// allChanges son todos los archivos de un @N, como filas del índice de rutas.
func allChanges(ctx context.Context, jd *jigd.Client, project string, tx uint64, show jigd.Show) ([]pathRow, error) {
	files, err := ChangeFiles(ctx, jd, project, tx, show)
	if err != nil {
		return nil, err
	}
	if len(files) > len(show.Changes) { // `show` recortó: a lo que vino de `diff` le falta el tamaño
		if err := SizeChanges(ctx, jd, project, tx, show.Parent, files); err != nil {
			return nil, err
		}
	}
	rows := make([]pathRow, len(files))
	for i, c := range files {
		rows[i] = pathRow{Path: c.Path, Op: touchOp(c.Op), Size: c.Size}
	}
	return rows, nil
}

// ChangeFiles son todos los archivos de un @N: primero los que lista `show`, en su orden, y, si recortó la lista (una
// importación, por ejemplo), el resto según `diff` con stat. Estos vienen sin tamaño (Size -1): se pide con SizeChanges.
func ChangeFiles(ctx context.Context, jd *jigd.Client, project string, tx uint64, show jigd.Show) ([]jigd.Change, error) {
	if len(show.Changes) < showCap || show.Files <= len(show.Changes) {
		return show.Changes, nil
	}
	diff, err := jd.DiffStat(ctx, project, tx)
	if err != nil {
		return nil, err
	}
	listed := make(map[string]bool, len(show.Changes))
	for _, c := range show.Changes {
		listed[c.Path] = true
	}
	files := append(make([]jigd.Change, 0, show.Files), show.Changes...)
	add := func(name, op string) {
		if !listed[name] {
			files = append(files, jigd.Change{Path: name, Op: op, Size: -1})
		}
	}
	for _, f := range diff.Files {
		op := f.Op
		if op == "rename" { // como en `show`, un renombre es un borrado y un alta
			add(f.OldPath, "delete")
			op = "add"
		}
		add(f.Path, touchOp(op))
	}
	return files, nil
}

// SizeChanges pone el tamaño a las entradas de ChangeFiles que vienen sin él, preguntando a `tree` carpeta por carpeta: en @tx,
// o en su padre para lo borrado. Vale con un trozo de la lista: solo pregunta por sus carpetas.
func SizeChanges(ctx context.Context, jd *jigd.Client, project string, tx, parent uint64, files []jigd.Change) error {
	type folder struct {
		tx  uint64
		dir string
	}
	unsized := map[folder][]int{}
	for i, f := range files {
		if f.Size >= 0 {
			continue
		}
		at := folder{tx, path.Dir(f.Path)}
		if at.dir == "." {
			at.dir = ""
		}
		if f.Op == "delete" {
			at.tx = parent
		}
		unsized[at] = append(unsized[at], i)
	}
	for at, rows := range unsized {
		byName := map[string]int64{}
		if at.tx > 0 {
			tree, err := jd.Tree(ctx, project, at.tx, at.dir)
			if err != nil {
				return err
			}
			for _, e := range tree.Entries {
				if e.Kind == "file" {
					byName[e.Name] = e.Size
				}
			}
		}
		for _, i := range rows {
			files[i].Size = byName[path.Base(files[i].Path)]
		}
	}
	return nil
}

// touchOp reduce la operación de jig a las tres del índice.
func touchOp(op string) string {
	if op != "add" && op != "delete" {
		return "modify"
	}
	return op
}
