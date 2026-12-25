package api_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// follow pide una página y devuelve los números que trae y el cursor de la siguiente.
func (f *fixture) follow(t *testing.T, url, token, cursor string) (nums []int, next string) {
	t.Helper()
	if cursor != "" {
		url += "&cursor=" + cursor
	}
	code, obj, arr, _ := f.get(url, token)
	if code != 200 {
		t.Fatalf("%s: %d %v", url, code, obj)
	}
	for _, v := range arr {
		nums = append(nums, int(v.(map[string]any)["number"].(float64)))
	}
	next, _ = obj["next_cursor"].(string)
	return nums, next
}

// Entre una página y otra entran propuestas nuevas y la última entregada deja de cumplir el filtro: no se pierde ni se repite.
func TestPropuestasCursorAguantaCambiosEntrePaginas(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetProposals(api.ProposalTools{Props: proposals.New(f.pool, f.q, &apiJig{}, conv.New(f.pool, f.q), nil)})
	ids := map[int]uuid.UUID{}
	add := func(n int) {
		t.Helper()
		row, err := f.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: f.pub.ID, Number: int32(n), Title: fmt.Sprintf("propuesta %d", n), Trunk: "principal", BaseTx: 1,
			AuthorKind: "user", AuthorName: "beto", AuthorDisplay: "Beto"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: row.ID, Rev: 1, BaseTx: 1, ByName: "beto", Files: 1}); err != nil {
			t.Fatal(err)
		}
		ids[n] = row.ID
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 7; i++ {
		add(i)
	}
	// Dos abiertas en el mismo instante: desempata el número.
	exec(`UPDATE proposals SET created_at = (SELECT created_at FROM proposals WHERE id = $1) WHERE id = $2`, ids[4], ids[5])
	const base = "/api/v1/projects/acme/abierto/proposals?limit=2"
	for i, c := range []struct {
		query string
		want  []int
	}{
		{"", []int{7, 6, 5, 4, 3, 2, 1}},
		{"&q=orden:antiguas", []int{1, 2, 3, 4, 5, 6, 7}},
	} {
		got, next := f.follow(t, base+c.query, "", "")
		last := got[len(got)-1]
		add(8 + i)
		exec(`UPDATE proposals SET state = 'closed' WHERE id = $1`, ids[last])
		for next != "" {
			var page []int
			page, next = f.follow(t, base+c.query, "", next)
			got = append(got, page...)
		}
		want := c.want
		if c.query != "" { // en las más antiguas primero, lo nuevo sale al final
			want = append(slices.Clone(c.want), 8+i)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: salieron %v, quería %v", c.query, got, want)
		}
		exec(`UPDATE proposals SET state = 'open' WHERE id = $1`, ids[last])
		exec(`DELETE FROM proposals WHERE number >= 8`)
	}

	// Por actividad: la última entregada recibe actividad nueva y sube; lo que faltaba sigue saliendo una vez.
	for i := 1; i <= 7; i++ {
		exec(`UPDATE proposals SET updated_at = now() - make_interval(hours => $2) WHERE id = $1`, ids[i], i)
	}
	got, next := f.follow(t, base+"&q=orden:actividad", "", "")
	exec(`UPDATE proposals SET updated_at = now() WHERE id = $1`, ids[got[len(got)-1]])
	for next != "" {
		var page []int
		page, next = f.follow(t, base+"&q=orden:actividad", "", next)
		got = append(got, page...)
	}
	if !slices.Equal(got, []int{1, 2, 3, 4, 5, 6, 7}) {
		t.Errorf("por actividad: %v", got)
	}
}

// La cola de resúmenes pedidos se sigue entera por cursor, aunque pase de 5000 y entre una petición a media lectura.
func TestPeticionesDeResumenSeSiguenEnteras(t *testing.T) {
	const total = 5003
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	add := func(from, to int) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `INSERT INTO conversation_summary_requests (project_id, subject_kind, subject_key, user_id, created_at)
			SELECT $1, 'issue', n::text, $2, timestamptz '2026-01-01' + make_interval(secs => n / 3) FROM generate_series($3::int, $4::int) n`,
			f.pub.ID, f.ana.ID, from, to); err != nil {
			t.Fatal(err)
		}
	}
	add(1, total)
	token := f.token(t, f.ana, f.ana, "project.read")
	const url = "/api/v1/user/summary-requests?limit=100"
	seen, count := map[int]bool{}, 0
	got, next := f.follow(t, url, token, "")
	add(total+1, total+1)
	for {
		for _, n := range got {
			seen[n] = true
		}
		count += len(got)
		if next == "" {
			break
		}
		got, next = f.follow(t, url, token, next)
	}
	if len(seen) != total+1 || count != total+1 {
		t.Fatalf("salieron %d distintas en %d filas, quería %d", len(seen), count, total+1)
	}
}
