package mcpsrv

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/tokens"
)

// Quien atiende una ruta puede tener un candado puesto mientras consulta (una memoria que se carga, por ejemplo). Una
// herramienta que lee varias rutas no puede quedarse esperándose a sí misma, ni con varias llamadas a la vez.
func TestHerramientaNoSeCuelgaConUnCandado(t *testing.T) {
	admin := dbtest.Pool(t)
	for _, c := range []struct {
		modo string
		pool *pgxpool.Pool
		ctx  context.Context
	}{
		{"normal", admin, context.Background()},
		{"nube", dbtest.CloudPool(t, admin), rls.WithOrg(context.Background(), uuid.New())},
	} {
		t.Run(c.modo, func(t *testing.T) {
			var candado sync.Mutex
			ruta := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				candado.Lock()
				defer candado.Unlock()
				var n int
				if err := (db.Joined{Pool: c.pool}).QueryRow(r.Context(), "SELECT 1").Scan(&n); err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("{}"))
			})
			const llamadas = 8
			done := make(chan error, llamadas)
			for range llamadas {
				go func() {
					ctx := db.Remember(c.ctx)
					s := &session{d: Deps{API: ruta, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
					_, err := s.getProject(ctx, getProjectInput{Project: "equipo/jig"})
					done <- err
				}()
			}
			limite := time.After(20 * time.Second)
			for range llamadas {
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-limite:
					t.Fatal("get_project se quedó colgada: una ruta consultó con un candado puesto")
				}
			}
		})
	}
}
