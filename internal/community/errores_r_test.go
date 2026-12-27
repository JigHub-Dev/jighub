package community_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/community"
	"jighub/internal/db"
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

// Sin poder leer lo que hace falta, preguntar por un bloqueo es un error.
func TestErroresRBloqueosSinLeer(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "fuera", Name: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	bot := func(handle string) store.User {
		t.Helper()
		u, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleOrgID: &other.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	uno, dos := bot("fuera-uno"), bot("fuera-dos")
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, uno, "Ruido repetido."); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.BlockInProject(e.ctx, e.ana, e.proj.ID, uno, "Ruido repetido."); err != nil {
		t.Fatal(err)
	}
	enOrg := func(s *community.Service) (bool, error) {
		_, si, err := s.OrgBlockOf(e.ctx, e.org.ID, dos)
		return si, err
	}
	enProyecto := func(s *community.Service) (bool, error) { return s.BlockedInProject(e.ctx, e.proj.ID, dos) }
	for _, c := range []struct {
		consulta string
		pregunta func(*community.Service) (bool, error)
	}{
		{"ListAgentsOfOrg", enOrg},
		{"ListAgentsOfOrg", enProyecto},
		{"GetProjectByID", enProyecto},
	} {
		if si, err := c.pregunta(e.svc); err != nil || !si {
			t.Fatalf("de partida está bloqueada: %v %v", si, err)
		}
		falla := &rFalla{QueryTracer: db.Tracer(), consulta: c.consulta}
		cfg := e.pool.Config()
		cfg.ConnConfig.Tracer = falla
		pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		si, err := c.pregunta(community.New(pool, store.New(pool)))
		pool.Close()
		if falla.veces.Load() == 0 {
			t.Fatalf("%s: no se llegó a leer", c.consulta)
		}
		if err == nil {
			t.Errorf("%s: sin error, bloqueada = %v", c.consulta, si)
		}
	}
}
