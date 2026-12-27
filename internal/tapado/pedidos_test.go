package tapado

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/store"
)

// unaFila es una base de mentira: toda consulta devuelve una fila del proyecto dado, con «SECRETO» en cada texto.
type unaFila struct {
	pgx.Rows
	project uuid.UUID
	leida   bool
}

func (f *unaFila) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (f *unaFila) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return &unaFila{project: f.project}, nil
}

func (f *unaFila) QueryRow(context.Context, string, ...any) pgx.Row {
	return &unaFila{project: f.project}
}

func (f *unaFila) Close()     {}
func (f *unaFila) Err() error { return nil }

func (f *unaFila) Next() bool {
	primera := !f.leida
	f.leida = true
	return primera
}

func (f *unaFila) Scan(dest ...any) error {
	for _, d := range dest {
		switch p := d.(type) {
		case *string:
			*p = "SECRETO"
		case *uuid.UUID:
			*p = f.project
		}
	}
	return nil
}

// Las lecturas de pedidos siguen la misma regla: a quien no es miembro, lo escrito en `jig land` le llega tapado.
func TestPedidosSegunQuienLee(t *testing.T) {
	deMentira(t)
	proyecto := uuid.New()
	q := Lecturas(store.New(&unaFila{project: proyecto}))
	lecturas := map[string]func(context.Context) (any, error){
		"AutoRequestLands": func(ctx context.Context) (any, error) {
			return q.AutoRequestLands(ctx, store.AutoRequestLandsParams{ProjectID: proyecto})
		},
		"CreateRequestUndo": func(ctx context.Context) (any, error) {
			return q.CreateRequestUndo(ctx, store.CreateRequestUndoParams{ProjectID: proyecto})
		},
		"GetRequestUndo": func(ctx context.Context) (any, error) {
			return q.GetRequestUndo(ctx, store.GetRequestUndoParams{ProjectID: proyecto})
		},
		"LandsOfAuthorsIn": func(ctx context.Context) (any, error) {
			return q.LandsOfAuthorsIn(ctx, store.LandsOfAuthorsInParams{ProjectIds: []uuid.UUID{proyecto}})
		},
		"ListRequestUndos": func(ctx context.Context) (any, error) { return q.ListRequestUndos(ctx, proyecto) },
		"OpenRequestUndo": func(ctx context.Context) (any, error) {
			return q.OpenRequestUndo(ctx, store.OpenRequestUndoParams{ProjectID: proyecto})
		},
		"PedidoLinks": func(ctx context.Context) (any, error) { return q.PedidoLinks(ctx, store.PedidoLinksParams{}) },
	}
	for nombre, leer := range lecturas {
		for _, fuera := range []bool{true, false} {
			ctx := ConFuera(context.Background(), func(context.Context, uuid.UUID) bool { return fuera })
			v, err := leer(ctx)
			if err != nil {
				t.Fatalf("%s: %v", nombre, err)
			}
			raw, _ := json.Marshal(v)
			var filas any
			if err := json.Unmarshal(raw, &filas); err != nil {
				t.Fatal(err)
			}
			if lista, ok := filas.([]any); ok {
				filas = lista[0]
			}
			fila := filas.(map[string]any)
			for campo, valor := range fila {
				switch strings.ToLower(strings.ReplaceAll(campo, "_", "")) {
				case "motive", "task", "stoppedwhy":
					if tapado := valor != "SECRETO"; tapado != fuera {
						t.Errorf("%s (fuera=%t): %s = %q", nombre, fuera, campo, valor)
					}
				}
			}
		}
	}
}
