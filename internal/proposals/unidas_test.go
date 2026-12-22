package proposals_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// proposalBytes es lo que las propuestas suman al espacio de esa persona, con el máximo exento por omisión (100 MB).
func proposalBytes(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) int64 {
	t.Helper()
	sum, err := store.New(pool).SumStoredFileBytes(rls.Maintenance(t.Context(), "prueba"),
		store.SumStoredFileBytesParams{PersonID: &user, OrgIds: []uuid.UUID{}})
	if err != nil {
		t.Fatal(err)
	}
	return sum.Proposals - min(sum.Merged, 100<<20)
}

// inRevision es, de una versión, lo que ocupa su contenido y lo que ocupan sus rutas y diffs.
func inRevision(t *testing.T, pool *pgxpool.Pool, proposal uuid.UUID, rev int) (content, rest int64) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT COALESCE(sum(octet_length(c.new_content)), 0),
		COALESCE(sum(octet_length(c.path) + COALESCE(octet_length(c.old_path), 0) + octet_length(c.diff)), 0)
		FROM proposal_changes c JOIN proposal_revisions v ON v.id = c.revision_id WHERE v.proposal_id = $1 AND v.rev = $2`,
		proposal, rev).Scan(&content, &rest); err != nil {
		t.Fatal(err)
	}
	return content, rest
}

func notes(t *testing.T, pool *pgxpool.Pool) (n int64) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "SELECT COALESCE(sum(octet_length(note)), 0) FROM proposal_revisions").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// purgedEvents son los «se borró contenido» de la conversación de esa propuesta.
func purgedEvents(t *testing.T, pool *pgxpool.Pool, number int, merged bool) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM conv_events WHERE kind = 'proposal_purged' AND subject_key = $1 AND data->>'merged' = $2",
		strconv.Itoa(number), strconv.FormatBool(merged)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// big es un README cambiado y un archivo de texto de 40 000 bytes.
func big(extra string) proposals.Input {
	in := readme(extra)
	in.Files = append(in.Files, proposals.FileInput{Path: extra + ".txt", Content: []byte(strings.Repeat("x\n", 20000))})
	return in
}

// Al unir deja de contar el contenido que entró y nada más; lo cerrado sigue contando; revertir y borrar no descuentan otra vez.
func TestLoUnidoDejaDeContar(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	unida, err := svc.Create(ctx, p, ana, big("unida"))
	if err != nil {
		t.Fatal(err)
	}
	cerrada, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Otra", Files: []proposals.FileInput{{Path: "otro.txt", Content: []byte("otro\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, ana, cerrada.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	before := proposalBytes(t, pool, ana.ID)
	content, rest := inRevision(t, pool, unida.ID, unida.Rev)
	svc.Wait()
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, unida.Number, unida.Rev); err != nil {
		t.Fatal(err)
	}
	left := proposalBytes(t, pool, ana.ID)
	if left != before-content {
		t.Fatalf("deja de contar el contenido que entró: %d, antes %d, contenido %d", left, before, content)
	}
	if c, r := inRevision(t, pool, unida.ID, unida.Rev); c != content || r != rest {
		t.Fatalf("unir no borra nada: %d %d", c, r)
	}
	// Revertida en el tronco: sigue unida y la cuota no se mueve.
	fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main\n", "lib/util.go": "package lib\n"})
	if _, err := svc.Reconcile(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reopen(ctx, p, authz.ActorOf(ana), unida.Number); !proposals.IsUserError(err) {
		t.Fatalf("una unida no se reabre: %v", err)
	}
	if err := svc.Purge(ctx, ana, unida.ID); !proposals.IsUserError(err) {
		t.Fatalf("lo que entró no se borra: %v", err)
	}
	if got := proposalBytes(t, pool, ana.ID); got != left {
		t.Fatalf("revertir o intentar borrar no cambia la cuota: %d y eran %d", got, left)
	}
	for range 2 {
		if err := svc.Purge(ctx, ana, cerrada.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := purgedEvents(t, pool, cerrada.Number, false); n != 1 {
		t.Fatalf("de una cerrada, un evento aunque se repita: %d", n)
	}
	if got, want := proposalBytes(t, pool, ana.ID), rest+notes(t, pool); got != want {
		t.Fatalf("quedan el diff y las notas: %d, quería %d", got, want)
	}
}

// Ataque: subir algo grande, quitarlo en la versión siguiente y unir, una y otra vez. Sigue contando hasta que se borra, y
// borrarlo no toca lo que entró.
func TestAtaqueUnirRepetirSigueContando(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	var merged []proposals.Proposal
	for i, n := range []string{"uno", "dos"} {
		pr, err := svc.Create(ctx, p, ana, big(n))
		if err != nil {
			t.Fatal(err)
		}
		if pr, err = svc.AddRevision(ctx, p, ana, pr.Number, readme(n)); err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
			t.Fatal(err)
		}
		merged = append(merged, pr)
		if got := proposalBytes(t, pool, ana.ID); got < int64(i+1)*40000 {
			t.Fatalf("lo que no entró sigue contando: %d", got)
		}
	}
	rows, err := svc.Charged(ctx, &ana.ID, nil)
	if err != nil || len(rows) != 2 || !rows[0].Earlier || !rows[1].Earlier {
		t.Fatalf("se ofrece borrar lo anterior: %+v %v", rows, err)
	}
	var want int64
	for _, pr := range merged {
		content, rest := inRevision(t, pool, pr.ID, pr.Rev)
		if err := svc.Purge(ctx, ana, pr.ID); err != nil {
			t.Fatal(err)
		}
		if c, r := inRevision(t, pool, pr.ID, pr.Rev); c != content || r != rest {
			t.Fatalf("lo que entró no se toca: %d %d", c, r)
		}
		if c, r := inRevision(t, pool, pr.ID, 1); c != 0 || r != 0 {
			t.Fatalf("la versión anterior se vacía: %d %d", c, r)
		}
		if n := purgedEvents(t, pool, pr.Number, true); n != 1 {
			t.Fatalf("borrar de una unida deja su evento: %d", n)
		}
		if err := svc.Purge(ctx, ana, pr.ID); err != nil {
			t.Fatal(err)
		}
		if n := purgedEvents(t, pool, pr.Number, true); n != 1 {
			t.Fatalf("repetir sin nada que borrar no anota otra vez: %d", n)
		}
		want += rest
	}
	want += notes(t, pool)
	if got := proposalBytes(t, pool, ana.ID); got != want {
		t.Fatalf("quedan los diffs de lo que entró: %d, quería %d", got, want)
	}
	if rows, err := svc.Charged(ctx, &ana.ID, nil); err != nil || len(rows) != 2 || rows[0].Earlier || rows[1].Earlier {
		t.Fatalf("ya no hay nada que borrar: %+v %v", rows, err)
	}
}

// La versión que entra suele ser una puesta al día, con copias sin cobrar: el contenido se descuenta una sola vez, y borrar la
// anterior (la copia cobrada) no deja la cuenta en negativo ni regala el diff.
func TestUnidaTrasPonerAlDiaNoDescuentaDosVeces(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, big("extra"))
	if err != nil {
		t.Fatal(err)
	}
	fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main // otro\n", "lib/util.go": "package lib\n"})
	if pr, err = svc.Rebase(ctx, p, carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	before := proposalBytes(t, pool, ana.ID)
	content, rest := inRevision(t, pool, pr.ID, pr.Rev)
	svc.Wait()
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if got := proposalBytes(t, pool, ana.ID); got != before-content {
		t.Fatalf("el contenido se descuenta una vez: %d, antes %d, contenido %d", got, before, content)
	}
	if err := svc.Purge(ctx, ana, pr.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := proposalBytes(t, pool, ana.ID), rest+notes(t, pool); got != want {
		t.Fatalf("quedan el diff y las notas: %d, quería %d", got, want)
	}
	if rows, err := svc.Charged(ctx, &ana.ID, nil); err != nil || len(rows) != 1 || rows[0].Bytes <= 0 {
		t.Fatalf("en la lista, el diff de lo que entró: %+v %v", rows, err)
	}
}
