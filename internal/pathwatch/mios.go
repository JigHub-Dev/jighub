package pathwatch

// «Lo que sigo en el código»: las rutas, funciones y líneas de una persona en todos sus proyectos, para verlas y quitarlas. De un
// proyecto que ya no lee solo queda el identificador: ni su nombre ni el del archivo.

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Qué es cada cosa seguida.
const (
	ItemPath   = "ruta"
	ItemSymbol = "funcion"
	ItemLines  = "lineas"

	pathIDPrefix = "r-" // las rutas no tienen id propio: se derivan del proyecto y la ruta
)

// Item es algo seguido. Hidden: de un proyecto que la persona ya no lee; solo se puede quitar.
type Item struct {
	ID      string
	Project uuid.UUID
	Kind    string
	Path    string
	Symbol  string
	From    int
	To      int
	Lost    bool
	Users   bool
	Name    string // «org/proyecto»; lo pone Named
	Hidden  bool
}

type itemRow struct {
	ID           string
	Project      uuid.UUID
	Kind         string
	Path, Symbol string
	From, To     int
	Lost, Users  bool
}

// Mine es todo lo que sigue la persona, sin nombres de proyecto todavía.
func Mine(ctx context.Context, pool *pgxpool.Pool, user uuid.UUID) ([]Item, error) {
	rows, err := pool.Query(ctx, `SELECT id::text, project_id, CASE WHEN symbol = '' THEN 'lineas' ELSE 'funcion' END, path,
			CASE WHEN scope = '' THEN symbol ELSE scope || '.' || symbol END, from_line, to_line, lost, with_users
		FROM code_watches WHERE user_id = $1
		UNION ALL
		SELECT 'r-' || md5(project_id::text || '/' || path), project_id, 'ruta', path, '', 0, 0, false, false
		FROM path_watches WHERE user_id = $1
		ORDER BY 2, 4, 6, 1`, user)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[itemRow])
	if err != nil {
		return nil, err
	}
	out := make([]Item, len(found))
	for i, r := range found {
		out[i] = Item{ID: r.ID, Project: r.Project, Kind: r.Kind, Path: r.Path, Symbol: r.Symbol, From: r.From, To: r.To, Lost: r.Lost, Users: r.Users}
	}
	return out, nil
}

// Named pone el nombre a lo de los proyectos de names (los que la persona lee ahora) y borra todo lo demás de lo que no.
func Named(items []Item, names map[uuid.UUID]string) []Item {
	for i, x := range items {
		if name := names[x.Project]; name != "" {
			items[i].Name = name
			continue
		}
		items[i] = Item{ID: x.ID, Kind: x.Kind, Hidden: true}
	}
	return items
}

// Forget quita una cosa seguida de la persona, aunque ya no lea el proyecto; false si no era suya.
func Forget(ctx context.Context, pool *pgxpool.Pool, user uuid.UUID, id string) (bool, error) {
	var sql string
	var key any = id
	if strings.HasPrefix(id, pathIDPrefix) {
		sql = `DELETE FROM path_watches WHERE user_id = $1 AND 'r-' || md5(project_id::text || '/' || path) = $2`
	} else {
		n, err := uuid.Parse(id)
		if err != nil {
			return false, nil
		}
		sql, key = `DELETE FROM code_watches WHERE user_id = $1 AND id = $2`, n
	}
	tag, err := pool.Exec(ctx, sql, user, key)
	return tag.RowsAffected() > 0, err
}
