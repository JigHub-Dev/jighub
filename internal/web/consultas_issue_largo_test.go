package web_test

// La página de un issue, la lista y la de una discusión van a la base unas pocas veces, y ni las consultas ni las idas crecen
// con los comentarios o las filas.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/web"
)

// idasContador es el contador de consultas que además apunta cuáles viajan en cada ida a la base.
type idasContador struct {
	*contador
	rondas []string
}

func (c *idasContador) apuntar(sqls ...string) {
	nombres := make([]string, len(sqls))
	for i, s := range sqls {
		line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
		if name, ok := strings.CutPrefix(line, "-- name: "); ok {
			line, _, _ = strings.Cut(name, " ")
		}
		nombres[i] = line
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rondas = append(c.rondas, strings.Join(nombres, " "))
}

func (c *idasContador) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	c.apuntar(d.SQL)
	return c.contador.TraceQueryStart(ctx, conn, d)
}

func (c *idasContador) TraceBatchStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceBatchStartData) context.Context {
	var sqls []string
	for _, q := range d.Batch.QueuedQueries {
		sqls = append(sqls, q.SQL)
	}
	c.apuntar(sqls...)
	return c.contador.TraceBatchStart(ctx, conn, d)
}

// Topes de idas a la base de cada página, en la segunda visita y con sesión. Unas 12 son de lo común a toda página (la sesión y
// los permisos antes, la cabecera después).
var topeIdas = map[string]int{
	"/equipo/jig/issues/1":      27,
	"/equipo/jig/issues":        18,
	"/equipo/jig/discusiones/1": 26,
}

func TestConsultasDeIssueLargo(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	issue := func(titulo string) {
		if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {titulo}, "texto": {"cuerpo"}}); w.Code != http.StatusSeeOther {
			t.Fatalf("crear issue: %d", w.Code)
		}
	}
	for i := 1; i <= 12; i++ {
		issue(fmt.Sprintf("Issue %d", i))
	}
	e.sql(t, `UPDATE projects SET discussions_on = true`)
	comment := func(from, to int) {
		for i := from; i < to; i++ {
			body := url.Values{"body": {fmt.Sprintf("comentario %d sobre #%d y @dev", i, 2+i%11)}}
			expect(t, e.cpost(t, "/equipo/jig/issues/1/comentarios", body), http.StatusSeeOther)
			expect(t, e.cpost(t, "/equipo/jig/discusiones/1/comentarios", body), http.StatusSeeOther)
		}
	}

	count := &idasContador{contador: &contador{}}
	tracer := db.Tracer()
	count.QueryTracer, count.AcquireTracer = tracer, tracer.(pgxpool.AcquireTracer)
	pc := e.pool(t).Config()
	pc.ConnConfig.Tracer = count
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	e.h = srv.Handler()
	expect(t, e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"preguntas"}, "titulo": {"¿Cómo se prueba?"}, "texto": {"Quiero probar."}}), http.StatusSeeOther)

	type medida struct{ consultas, idas int }
	medir := func(path string) (medida, string) {
		e.get(t, path)
		count.mu.Lock()
		count.rondas = nil
		count.mu.Unlock()
		var code int
		total, repeated, detail := count.medir(func() { code = e.get(t, path).Code })
		count.mu.Lock()
		idas := len(count.rondas)
		rondas := strings.Join(count.rondas, "\n")
		count.mu.Unlock()
		t.Logf("%s %d: %d consultas, %d repetidas, %d idas", path, code, total, repeated, idas)
		if os.Getenv("JIGHUB_CONSULTAS") != "" {
			t.Log("\n" + strings.Join(detail, "\n") + "\n--- idas:\n" + rondas)
		}
		if code != http.StatusOK {
			t.Fatalf("la página %s: %d", path, code)
		}
		return medida{total, idas}, rondas
	}
	comment(0, 4)
	few := map[string]medida{}
	for path := range topeIdas {
		few[path], _ = medir(path)
	}
	comment(4, 30)
	for i := 13; i <= 20; i++ {
		issue(fmt.Sprintf("Issue %d", i))
	}
	for path, tope := range topeIdas {
		many, rondas := medir(path)
		if many.consultas > few[path].consultas || many.idas > few[path].idas {
			t.Errorf("%s: con más filas hace %d consultas en %d idas y con menos, %d en %d\n%s", path,
				many.consultas, many.idas, few[path].consultas, few[path].idas, rondas)
		}
		if strings.Contains(rondas, "LockIssueRelations") {
			t.Errorf("%s: sin nada caducado abre la transacción de la cola\n%s", path, rondas)
		}
		if many.idas > tope {
			t.Errorf("%s: %d idas a la base, y su tope es %d\n%s", path, many.idas, tope, rondas)
		}
	}
}

// Ver la ficha devuelve a la cola lo que pasó su plazo y anota lo que pasó su tope, aunque ya no abra la transacción en cada
// visita; lo que sigue en plazo no se toca.
func TestFichaConColaCaducada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, titulo := range []string{"Caducado", "En plazo", "Con tope"} {
		expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {titulo}, "texto": {"cuerpo"}}), http.StatusSeeOther)
	}
	queued := func(number int, holder, expires string) {
		e.sql(t, `INSERT INTO issue_queue (issue_id, project_id, holder, holder_user, holder_owner, taken_at, expires_at)
			SELECT i.id, i.project_id, $2::text, u.id, u.id, now() - interval '2 hours', now() + $3::text::interval
			FROM issues i, users u WHERE i.number = $1 AND u.handle = 'ana'`, number, holder, expires)
	}
	queued(1, "bot-tarde", "-1 hour")
	queued(2, "bot-a-tiempo", "1 hour")
	queued(3, "bot-gastador", "1 hour")
	e.sql(t, `INSERT INTO issue_queue_caps (issue_id, project_id, max_tokens, spent_tokens)
		SELECT id, project_id, 10, 100 FROM issues WHERE number = 3`)
	holds := func(holder string) bool {
		var n int
		if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM issue_queue WHERE holder = $1`, holder).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	told := func() bool {
		var ok bool
		if err := e.pool(t).QueryRow(context.Background(), `SELECT told_at IS NOT NULL FROM issue_queue_caps`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	// El tope pasado basta para atender la cola, y de paso vuelve lo caducado.
	expect(t, e.get(t, "/equipo/jig/issues/2"), http.StatusOK)
	if holds("bot-tarde") || !holds("bot-a-tiempo") || !told() {
		t.Fatalf("tras ver la ficha: caducado sigue %v, en plazo sigue %v, tope anotado %v", holds("bot-tarde"), holds("bot-a-tiempo"), told())
	}
	// Y un plazo vencido por sí solo también.
	e.sql(t, `UPDATE issue_queue SET expires_at = now() - interval '1 minute' WHERE holder = 'bot-a-tiempo'`)
	expect(t, e.get(t, "/equipo/jig/issues/1"), http.StatusOK)
	if holds("bot-a-tiempo") {
		t.Fatal("el plazo vencido no volvió a la cola al ver la ficha")
	}
}
