package autoria_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Carmen propone, Ana une, Beto sube una versión y se aplica una sugerencia de Dani: se enseña Carmen como autora y los demás
// al lado; la autoría que cuenta (quién unió) y el registro de jig no cambian.
func TestFirmaDeUnaPropuestaUnida(t *testing.T) {
	e := newEnv(t)
	carmen := e.user(t, "carmen")
	e.land(t, 1, "beto", "beto")  // sin propuesta
	e.land(t, 2, "ana", "carmen") // la unión: jig anota como agente a quien pulsó «Unir»
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: 3, Parent: 2, Kind: "import", Agent: "de-origen",
		Motive: "m", LandedAt: now, DeclaredAt: now}); err != nil {
		t.Fatal(err)
	}

	merged := func(number int, tx int64) uuid.UUID {
		id := uuid.New()
		e.sql(t, `INSERT INTO proposals (id, project_id, number, title, state, base_tx, author_kind, author_id, author_name, merged_tx, merged_by_id, merged_by_name, contributors)
			VALUES ($1, $2, $3, 'x', 'merged', 0, 'user', $4, 'carmen', $5, $6, 'ana', ARRAY['carmen', 'beto', 'dani'])`,
			id, e.proj.ID, number, carmen.ID, tx, e.ana.ID)
		return id
	}
	id := merged(1, 2)
	merged(2, 3) // un @N subido con jig no se reatribuye aunque algo lo señale
	for i, v := range [][2]string{{"carmen", ""}, {"beto", "arreglo"}, {"ana", "Puesta al día sobre @1"}, {"ana", "Sugerencia de @dani en a.go"}} {
		e.sql(t, "INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name, note) VALUES ($1, $2, 0, $3, $4)", id, i+1, v[0], v[1])
	}

	signed, err := autoria.Firmas(e.ctx, e.q, e.proj.ID, []uint64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	f, ok := signed[2]
	if !ok || f.Autor != "carmen" || f.UnidaPor != "ana" || !slices.Equal(f.Con, []string{"beto", "dani"}) {
		t.Fatalf("firma de @2: %+v", f)
	}
	if got, want := f.Aparte(), "unida por @ana · con @beto, @dani"; got != want {
		t.Errorf("al lado de la autora: %q; quiero %q", got, want)
	}
	if len(signed) != 1 {
		t.Errorf("ni lo que no vino de una propuesta ni lo subido con jig se firman: %+v", signed)
	}

	// Lo que agrupa en la base enseña lo mismo.
	for tx, want := range map[int64]string{1: "beto", 2: "carmen", 3: "de-origen"} {
		var got string
		if err := e.pool.QueryRow(e.ctx, "SELECT "+autoria.AgenteSQL("t")+" FROM trunk_index t WHERE t.project_id = $1 AND t.tx = $2", e.proj.ID, tx).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("@%d en la base: %q; quiero %q", tx, got, want)
		}
	}

	// El filtro por agente encuentra lo unido por quien lo propuso y por quien lo unió.
	for agent, want := range map[string][]int64{"Carmen": {2}, "ana": {2}, "beto": {1}, "dani": nil, "de-origen": {3}} {
		rows, err := e.q.ListTrunkByAgent(e.ctx, store.ListTrunkByAgentParams{ProjectID: e.proj.ID, Tx: 3, Agent: agent, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, r := range rows {
			got = append(got, r.Tx)
		}
		if !slices.Equal(got, want) {
			t.Errorf("filtro agente=%s: %v; quiero %v", agent, got, want)
		}
	}
	if mine, err := autoria.Propuestos(e.ctx, e.q, e.proj.ID, "carmen"); err != nil || len(mine) != 1 || !mine[2] {
		t.Errorf("lo que propuso carmen: %v %v", mine, err)
	}

	// En otro tronco el mismo número es otro cambio.
	if other, err := autoria.Firmas(jigd.WithTrunk(e.ctx, "v1"), e.q, e.proj.ID, []uint64{2}); err != nil || len(other) != 0 {
		t.Errorf("otro tronco: %+v %v", other, err)
	}

	// Un derivado copió hasta @2: lo firma y lo titula su original, solo si es público, y sin número de propuesta.
	e.sql(t, "INSERT INTO change_marks (project_id, proposal, token) VALUES ($1, 1, '0123456789ab')", e.proj.ID)
	fork, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "copia", Name: "copia", JigdProject: "copia", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, "UPDATE projects SET origin_project_id = $2, origin_tx = 2 WHERE id = $1", fork.ID, e.proj.ID)
	for tx, agent := range map[int64]string{1: "beto", 2: "ana"} {
		if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: fork.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent,
			Motive: "m", LandedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, visibility := range []string{"private", "public"} {
		e.sql(t, "UPDATE projects SET visibility = $2 WHERE id = $1", e.proj.ID, visibility)
		copied, err := autoria.Firmas(e.ctx, e.q, fork.ID, []uint64{1, 2, 3})
		if err != nil {
			t.Fatal(err)
		}
		motive := "Unir [jh-0123456789ab] (propuesta #1 de @carmen)"
		if err := autoria.Titular(e.ctx, e.q, []autoria.Motivo{{ProjectV: fork.ID, Texto: &motive}}); err != nil {
			t.Fatal(err)
		}
		titled := strings.HasPrefix(motive, "x · ")
		if visibility == "private" {
			if len(copied) != 0 || titled {
				t.Errorf("de un original privado no se hereda: %+v %q", copied, motive)
			}
		} else if f := copied[2]; len(copied) != 1 || f.Autor != "carmen" || f.UnidaPor != "ana" || f.Propuesta != 0 || !titled {
			t.Errorf("copia de un original público: %+v %q", copied, motive)
		}

		// El filtro por quien propuso también encuentra lo copiado, con la misma condición.
		proposed, err := autoria.Propuestos(e.ctx, e.q, fork.ID, "Carmen")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := e.q.ListTrunkByAgent(e.ctx, store.ListTrunkByAgentParams{ProjectID: fork.ID, Tx: 2, Agent: "Carmen",
			Proposed: autoria.EnLista(proposed), Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if visibility == "private" {
			if len(proposed) != 0 || len(rows) != 0 {
				t.Errorf("filtro en el derivado de un original privado: %v %+v", proposed, rows)
			}
		} else if len(proposed) != 1 || !proposed[2] || len(rows) != 1 || rows[0].Tx != 2 {
			t.Errorf("filtro en el derivado de un original público: %v %+v", proposed, rows)
		}
	}

	// Firmar es solo para enseñar: quién unió sigue siendo quien cuenta y el índice conserva lo de jig.
	if c := e.authorOf(t, 2); c.Unio == nil || *c.Unio != e.ana.ID {
		t.Errorf("quien unió @2: %+v", c)
	}
	rec, err := e.q.GetTrunkRecord(e.ctx, store.GetTrunkRecordParams{ProjectID: e.proj.ID, Tx: 2})
	if err != nil || rec.Agent != "ana" {
		t.Errorf("registro de @2: %q %v", rec.Agent, err)
	}
}
