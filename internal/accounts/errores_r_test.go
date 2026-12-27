package accounts_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
)

// rFalla hace fallar la consulta `consulta` a partir de la vez número `desde`.
type rFalla struct {
	pgx.QueryTracer
	consulta string
	desde    int32
	veces    atomic.Int32
}

func (f *rFalla) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	ctx = f.QueryTracer.TraceQueryStart(ctx, conn, data)
	if strings.Contains(data.SQL, "-- name: "+f.consulta+" ") && f.veces.Add(1) >= f.desde {
		cortado, cortar := context.WithCancel(ctx)
		cortar()
		return cortado
	}
	return ctx
}

// conFallo es el servicio de e sobre una conexión en la que falla esa consulta.
func (e *env) conFallo(t *testing.T, consulta string, desde int32) (*accounts.Service, *rFalla) {
	t.Helper()
	falla := &rFalla{QueryTracer: db.Tracer(), consulta: consulta, desde: desde}
	cfg := e.pool.Config()
	cfg.ConnConfig.Tracer = falla
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return accounts.New(pool, authz.New(store.New(pool))), falla
}

// El informe de la política de dos pasos no dice «0 agentes» cuando no los pudo contar.
func TestErroresRAgentesDelInformeDeDosPasos(t *testing.T) {
	e := newEnv(t)
	svc, falla := e.conFallo(t, "CountOrgAgentsOfNonCompliant", 1)
	rep, err := svc.StrongAuthReport(context.Background(), e.caller(e.owner), e.org)
	if falla.veces.Load() == 0 {
		t.Fatal("no se llegó a contar los agentes")
	}
	if err == nil {
		t.Fatalf("sin poder contar los agentes dice que son %d", rep.Agents)
	}
}

// Levantar una suspensión no dice que la cuenta vuelve si no pudo leerla, y se puede repetir.
func TestErroresRLevantarSinLeerLaCuenta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Suspend(ctx, e.caller(e.admin), e.outsider.Handle, "abuso"); err != nil {
		t.Fatal(err)
	}
	activa := func() bool {
		t.Helper()
		u, err := e.q.GetUser(ctx, e.outsider.ID)
		if err != nil {
			t.Fatal(err)
		}
		return !u.DisabledAt.Valid
	}
	// La primera lectura es la de la cuenta que se pide; la segunda, la de quien hay que reactivar.
	svc, falla := e.conFallo(t, "GetUserByHandle", 2)
	_, err := svc.Unsuspend(ctx, e.caller(e.admin), e.outsider.Handle)
	if falla.veces.Load() < 2 {
		t.Fatal("no se llegó a la segunda lectura")
	}
	if err == nil {
		t.Fatalf("dice que la levantó y la cuenta sigue activa=%v", activa())
	}
	if _, err := e.svc.Unsuspend(ctx, e.caller(e.admin), e.outsider.Handle); err != nil {
		t.Fatalf("repetir: %v", err)
	}
	if !activa() {
		t.Fatal("al repetir, la cuenta tiene que volver")
	}
}
