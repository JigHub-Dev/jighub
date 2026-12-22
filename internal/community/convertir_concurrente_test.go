package community_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// replica arma los servicios de una réplica de jighub, con topes de texto y un cupo de issuesPerDay (0: el normal).
func (e *env) replica(issuesPerDay int) (*community.Service, *issues.Service) {
	q := store.New(e.pool)
	c := conv.New(e.pool, q)
	c.Meter = &accounts.TextLimit{IssuesPerDayOf: func(context.Context, store.User) (int, error) { return issuesPerDay, nil }}
	return community.New(e.pool, q), issues.New(e.pool, q, c, labels.New(q, c))
}

// convertir hace lo que la ruta web: bloquea la discusión, abre el issue y la marca, todo en la transacción de issues.Create.
func (e *env) convertir(com *community.Service, iss *issues.Service, d store.Discussion, by store.User) (int32, error) {
	p := conv.Project{ID: e.proj.ID, OrgID: e.org.ID, OrgSlug: e.org.Slug, Slug: e.proj.Slug}
	return com.ConvertToIssue(e.ctx, e.proj.ID, d.Number, func(ctx context.Context, d store.Discussion, claim func(context.Context, store.Querier, int32) error) (int32, error) {
		src, err := com.IssueText(ctx, d)
		if err != nil {
			return 0, err
		}
		is, err := iss.Create(ctx, p, conv.User(by.ID, by.Handle), issues.CreateInput{Title: src.Title, Body: "Texto de la discusión.",
			Lock: com.LockForIssue(e.proj.ID, d.Number, src),
			InTx: func(ctx context.Context, q store.Querier, n int) error { return claim(ctx, q, int32(n)) }})
		return int32(is.Number), err
	})
}

// hold bloquea la fila de la discusión en otra conexión, como la purga.
func (e *env) hold(t *testing.T, d store.Discussion) pgx.Tx {
	t.Helper()
	tx, err := e.pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := store.New(tx).LockDiscussionRow(e.ctx, store.LockDiscussionRowParams{ProjectID: e.proj.ID, Number: d.Number}); err != nil {
		t.Fatal(err)
	}
	return tx
}

// waiting espera a que n conexiones hagan cola, directa o indirectamente, detrás de la de tx.
func (e *env) waiting(t *testing.T, tx pgx.Tx, n int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var got int
		err := e.pool.QueryRow(e.ctx, `WITH RECURSIVE b(pid) AS (SELECT $1::int
			UNION SELECT a.pid FROM pg_stat_activity a JOIN b ON b.pid = ANY(pg_blocking_pids(a.pid)))
			SELECT count(*) - 1 FROM b`, int32(tx.Conn().PgConn().PID())).Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		if got >= n {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("esperando %d conexiones en cola, hay %d", n, got)
		}
	}
}

// spent cuenta lo que deja una conversión: issues, el último número repartido en el proyecto y las escrituras cobradas.
func (e *env) spent(t *testing.T) (opened, number, charged int) {
	t.Helper()
	err := e.pool.QueryRow(e.ctx, `SELECT (SELECT count(*) FROM issues WHERE project_id = $1),
		COALESCE((SELECT last_number FROM project_numbers WHERE project_id = $1), 0),
		(SELECT count(*) FROM text_writes)`, e.proj.ID).Scan(&opened, &number, &charged)
	if err != nil {
		t.Fatal(err)
	}
	return opened, number, charged
}

type converted struct {
	n   int32
	err error
}

// Un doble clic con sitio para un solo issue más: el segundo se entera de que ya está convertida, no de que llegó al máximo.
func TestConvertirConElUltimoCupoDiceQueYaEsta(t *testing.T) {
	e := newEnv(t)
	d := e.openDisc(t, e.beto, "ideas", "Falta un modo offline")
	tx := e.hold(t, d)
	results := make(chan converted, 2)
	for range 2 {
		com, iss := e.replica(1)
		go func() {
			n, err := e.convertir(com, iss, d, e.ana)
			results <- converted{n, err}
		}()
	}
	e.waiting(t, tx, 2) // las dos leyeron la discusión sin convertir
	if err := tx.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	won, lost := <-results, <-results
	if won.err != nil {
		won, lost = lost, won
	}
	if won.err != nil || lost.err == nil {
		t.Fatalf("una gana y la otra no: %v / %v", won.err, lost.err)
	}
	if !community.IsUser(lost.err) || !strings.Contains(lost.err.Error(), "ya se convirtió en el issue #1") {
		t.Errorf("quien pierde recibe el issue ya creado: %v", lost.err)
	}
	if opened, number, charged := e.spent(t); opened != 1 || number != 1 || charged != 1 {
		t.Errorf("un issue, un número y un cobro: %d issues, último número %d, %d cobros", opened, number, charged)
	}
}

// Si la descripción no se puede escribir, no queda ni la discusión cerrada ni un issue sin texto.
func TestConvertirSinDescripcionNoDejaNada(t *testing.T) {
	e := newEnv(t)
	d := e.openDisc(t, e.beto, "ideas", "Falta un modo offline")
	for _, sql := range []string{
		`CREATE FUNCTION rompe_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'sin base'; END $$`,
		`CREATE TRIGGER rompe_descripcion BEFORE UPDATE ON conv_comments FOR EACH ROW WHEN (NEW.body <> '') EXECUTE FUNCTION rompe_descripcion()`,
	} {
		if _, err := e.pool.Exec(e.ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	com, iss := e.replica(0)
	if _, err := e.convertir(com, iss, d, e.ana); err == nil || !strings.Contains(err.Error(), "sin base") {
		t.Fatalf("la descripción falla: %v", err)
	}
	if opened, number, charged := e.spent(t); opened != 0 || number != 0 || charged != 0 {
		t.Errorf("nada gastado: %d issues, último número %d, %d cobros", opened, number, charged)
	}
	if got := e.discOf(t, d.Number); got.ConvertedIssue != nil || got.State != "abierta" {
		t.Errorf("la discusión sigue como estaba: %+v", got)
	}
	if _, err := e.pool.Exec(e.ctx, "DROP TRIGGER rompe_descripcion ON conv_comments"); err != nil {
		t.Fatal(err)
	}
	if n, err := e.convertir(com, iss, d, e.ana); err != nil || n != 1 {
		t.Fatalf("después sí se convierte: %d %v", n, err)
	}
	var body string
	err := e.pool.QueryRow(e.ctx, "SELECT body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = '1' AND role = 'description'", e.proj.ID).Scan(&body)
	if err != nil || body != "Texto de la discusión." {
		t.Errorf("el issue nace con su descripción: %q %v", body, err)
	}
}

// Si el texto cambia entre que se leyó y que se bloquea la discusión, no se abre el issue: lo ocultado no llega a él.
func TestConvertirNoCopiaLoQueCambioMientrasEsperaba(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T, e *env, tx pgx.Tx, d store.Discussion, desc uuid.UUID)
		body   string // lo que se puede copiar después
	}{
		{"descripción oculta", func(t *testing.T, e *env, _ pgx.Tx, _ store.Discussion, desc uuid.UUID) {
			c := conv.New(e.pool, store.New(e.pool))
			if _, _, err := c.HideComment(e.ctx, desc, conv.User(e.ana.ID, e.ana.Handle), "spam"); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"descripción editada", func(t *testing.T, e *env, _ pgx.Tx, _ store.Discussion, desc uuid.UUID) {
			if _, err := e.pool.Exec(e.ctx, "UPDATE conv_comments SET body = 'editado' WHERE id = $1", desc); err != nil {
				t.Fatal(err)
			}
		}, "editado"},
		{"discusión oculta", func(t *testing.T, e *env, tx pgx.Tx, d store.Discussion, _ uuid.UUID) {
			if err := store.New(tx).HideDiscussion(e.ctx, store.HideDiscussionParams{ProjectID: d.ProjectID, Number: d.Number}); err != nil {
				t.Fatal(err)
			}
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			d := e.openDisc(t, e.beto, "ideas", "Falta un modo offline")
			desc := e.describe(t, d, "secreto")
			tx := e.hold(t, d)
			com, iss := e.replica(0)
			result := make(chan converted, 1)
			go func() {
				n, err := e.convertir(com, iss, d, e.ana)
				result <- converted{n, err}
			}()
			e.waiting(t, tx, 1) // ya leyó el texto de antes
			c.change(t, e, tx, d, desc)
			if err := tx.Commit(e.ctx); err != nil {
				t.Fatal(err)
			}
			if got := <-result; got.err == nil || !community.IsUser(got.err) || !strings.Contains(got.err.Error(), "cambió mientras se convertía") {
				t.Fatalf("no se abre con el texto viejo: %d %v", got.n, got.err)
			}
			if opened, number, charged := e.spent(t); opened != 0 || number != 0 || charged != 0 {
				t.Errorf("nada gastado: %d issues, último número %d, %d cobros", opened, number, charged)
			}
			src, err := com.IssueText(e.ctx, e.discOf(t, d.Number))
			if err != nil || src.Body != c.body {
				t.Errorf("lo que se copiaría ahora: %q %v, quiero %q", src.Body, err, c.body)
			}
		})
	}
}

// La purga bloquea la discusión y después resta del texto del proyecto; convertir sigue el mismo orden y no se cruzan.
func TestConvertirNoSeCruzaConLaPurga(t *testing.T) {
	e := newEnv(t)
	d := e.openDisc(t, e.beto, "ideas", "Falta un modo offline")
	tx := e.hold(t, d)
	com, iss := e.replica(0)
	result := make(chan converted, 1)
	go func() {
		n, err := e.convertir(com, iss, d, e.ana)
		result <- converted{n, err}
	}()
	e.waiting(t, tx, 1)
	if _, err := store.New(tx).AddProjectText(e.ctx, store.AddProjectTextParams{ProjectID: e.proj.ID}); err != nil {
		t.Fatalf("la conversión no puede tener ya el texto del proyecto: %v", err)
	}
	if err := tx.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got.err != nil || got.n != 1 {
		t.Errorf("convierte al soltar la fila: %d %v", got.n, got.err)
	}
}
