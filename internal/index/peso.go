package index

// Cuánto pesa el código de la punta: el total de una carpeta, lo que pesa cada cosa de dentro y sus archivos más grandes
// (docs/diseno/HISTORIA-Y-ARBOL.md). Sale de path_current, que ya guarda una fila por archivo con su tamaño.

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	// MaxWeightEntries son las carpetas y archivos de dentro que se dan como mucho, los que más pesan.
	MaxWeightEntries = 200
	// MaxLargest son los archivos grandes que se pueden pedir de una vez.
	MaxLargest = 100
)

// Weight es lo que pesa una carpeta («» es el proyecto entero).
type Weight struct {
	Files, Bytes int64
	// Entries: lo que hay justo dentro, de lo más pesado a lo que menos; Entries corta en MaxWeightEntries y Total dice cuántas hay.
	Entries []WeightEntry
	Total   int64
	Largest []LargeFile
}

// WeightEntry es una carpeta o un archivo de la carpeta que se mira.
type WeightEntry struct {
	Name         string
	Dir          bool
	Files, Bytes int64
}

// LargeFile es un archivo grande, con el cambio que lo dejó así.
type LargeFile struct {
	Path string
	Size int64
	Tx   uint64
}

type weighQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// El rango «ruta/» … «ruta0» es lo de dentro de una carpeta y usa los índices; $2 es «» o «ruta/».
const weightUnder = `project_id = $1 AND live AND ($2 = '' OR (path ~>=~ $2 AND path ~<~ (left($2, -1) || '0')))`

const weightEntriesSQL = `SELECT split_part(rest, '/', 1) AS name, strpos(rest, '/') > 0 AS dir, count(*), sum(bytes)::bigint,
  sum(count(*)) OVER ()::bigint, sum(sum(bytes)) OVER ()::bigint, count(*) OVER ()
FROM (SELECT substr(path, char_length($2) + 1) AS rest, greatest(size, 0) AS bytes FROM path_current WHERE ` + weightUnder + `) t
GROUP BY 1, 2 ORDER BY 4 DESC, 1 LIMIT $3`

const weightLargestSQL = `SELECT path, greatest(size, 0), tx FROM path_current WHERE ` + weightUnder + `
ORDER BY size DESC, path LIMIT $3`

// TreeWeight mide la carpeta under («» es la raíz) en lo último indexado, con sus largest archivos más grandes. El proyecto
// ya está autorizado y ctx lleva su organización.
func TreeWeight(ctx context.Context, db weighQuerier, project uuid.UUID, under string, largest int) (Weight, error) {
	prefix := ""
	if under != "" {
		prefix = under + "/"
	}
	var w Weight
	rows, err := db.Query(ctx, weightEntriesSQL, project, prefix, MaxWeightEntries)
	if err != nil {
		return w, err
	}
	w.Entries, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (WeightEntry, error) {
		var e WeightEntry
		err := row.Scan(&e.Name, &e.Dir, &e.Files, &e.Bytes, &w.Files, &w.Bytes, &w.Total)
		return e, err
	})
	if err != nil {
		return w, err
	}
	if rows, err = db.Query(ctx, weightLargestSQL, project, prefix, min(largest, MaxLargest)); err != nil {
		return w, err
	}
	w.Largest, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (LargeFile, error) {
		var f LargeFile
		var tx int64
		err := row.Scan(&f.Path, &f.Size, &tx)
		f.Tx = uint64(tx)
		return f, err
	})
	return w, err
}
