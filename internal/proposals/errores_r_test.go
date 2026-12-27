package proposals_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// rFalla hace fallar la consulta `consulta`.
type rFalla struct {
	pgx.QueryTracer
	consulta string
	veces    atomic.Int32
}

func (f *rFalla) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	ctx = f.QueryTracer.TraceQueryStart(ctx, conn, data)
	if strings.Contains(data.SQL, "-- name: "+f.consulta+" ") {
		f.veces.Add(1)
		cortado, cortar := context.WithCancel(ctx)
		cortar()
		return cortado
	}
	return ctx
}

// La lista de lo que falta para unir no la da por lista si no pudo consultar los bloqueos.
func TestErroresRFaltaSinConsultarBloqueos(t *testing.T) {
	for _, consulta := range []string{"IsBlockedInProject", "GetOrgBlockOf"} {
		t.Run(consulta, func(t *testing.T) {
			e := newAutoEnv(t)
			e.svc.SetCommunity(community.New(e.pool, e.q))
			if m, items := e.needs(e.diego, true); !m.Ready || items["blocked"].State != "" {
				t.Fatalf("de partida está lista: %+v", m.Pending())
			}
			falla := &rFalla{QueryTracer: db.Tracer(), consulta: consulta}
			cfg := e.pool.Config()
			cfg.ConnConfig.Tracer = falla
			roto, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(roto.Close)
			e.svc.SetCommunity(community.New(roto, store.New(roto)))
			m, items := e.needs(e.diego, true)
			if falla.veces.Load() == 0 {
				t.Fatal("no se llegó a consultar")
			}
			if m.Ready || items["blocked"].State != proposals.NeedMissing {
				t.Fatalf("sin poder consultar: lista=%v %+v", m.Ready, items["blocked"])
			}
		})
	}
}
