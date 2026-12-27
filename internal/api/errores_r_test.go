package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/dbtest"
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

// Sin poder consultar el bloqueo, ni se escribe ni se ofrece lanzar.
func TestErroresRBloqueoSinConsultar(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "abierto", Name: "Abierto", JigdProject: "abierto", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	falla := &rFalla{QueryTracer: db.Tracer(), consulta: "IsBlockedInProject"}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = falla
	roto, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(roto.Close)

	c := caller{actor: authz.ActorOf(u)}
	preguntar := func(com *community.Service) (contesta bool, code int, abierto bool) {
		a := &API{d: Deps{Q: q}, au: audit.New(q), com: CommunityTools{Com: com}}
		w := httptest.NewRecorder()
		contesta = a.blockedIn(w, httptest.NewRequest(http.MethodPost, "/", nil), c, p, u)
		return contesta, w.Code, a.gateOpen(ctx, c, p)
	}
	if contesta, _, abierto := preguntar(community.New(pool, q)); contesta || !abierto {
		t.Fatalf("sin bloqueo se puede: contesta=%v abierto=%v", contesta, abierto)
	}
	contesta, code, abierto := preguntar(community.New(roto, store.New(roto)))
	if falla.veces.Load() == 0 {
		t.Fatal("no se llegó a consultar")
	}
	if !contesta || code != http.StatusInternalServerError {
		t.Errorf("escribir: contesta=%v código=%d, se esperaba un 500", contesta, code)
	}
	if abierto {
		t.Error("lanzar: lo ofrece sin haberlo podido consultar")
	}
}
