package autoria_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// La hora de un land la pone jig (truncada al milisegundo, quizá en otra máquina) y desde cuándo tiene alguien un nombre, PostgreSQL.
// Aquí las dos se fijan a mano.

var cero = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func (e *env) nombreDesde(t *testing.T, user uuid.UUID, handle string, at time.Time) {
	t.Helper()
	e.sql(t, "UPDATE user_handles SET desde = $3 WHERE user_id = $1 AND handle = $2", user, handle, at)
}

// landConToken indexa un land de `agent` con el responsable verificado, a la hora que dice jig.
func (e *env) landConToken(t *testing.T, tx uint64, agent string, responsible uuid.UUID, at time.Time) {
	t.Helper()
	e.land(t, int64(tx), agent, "")
	r := jigd.Record{Tx: tx, Agent: agent, Kind: jigd.Kind{Type: "land"}, TimeUnixMs: at.UnixMilli(),
		Responsible: &jigd.Responsibility{Kind: "user", ID: "user:" + responsible.String(), Verified: true}}
	if err := autoria.Observar(e.ctx, e.q, e.proj.ID, r); err != nil {
		t.Fatal(err)
	}
}

func TestHorasDeDosRelojes(t *testing.T) {
	e := newEnv(t)
	born := cero.Add(400 * time.Microsecond)
	e.nombreDesde(t, e.robot.ID, "robot", born)

	// Justo tras crear la cuenta: el milisegundo truncado, o un jigd atrasado, dan una hora anterior a la de su nombre.
	e.landConToken(t, 1, "robot", e.ana.ID, born.Truncate(time.Millisecond))
	e.landConToken(t, 2, "robot", e.ana.ID, born.Add(-90*time.Second))
	e.wantAuthor(t, 1, e.robot.ID, autoria.Token)
	e.wantAuthor(t, 2, e.robot.ID, autoria.Token)
	// Más allá del desfase admitido, la cuenta no existía.
	e.landConToken(t, 3, "robot", e.ana.ID, born.Add(-time.Hour))
	e.wantAuthor(t, 3, uuid.Nil, "")
}

func TestUnNombreReutilizadoNuncaVaAOtraCuenta(t *testing.T) {
	e := newEnv(t)
	e.nombreDesde(t, e.robot.ID, "robot", cero)
	// El agente cambia de nombre y la misma responsable crea otro con el que dejó: el token de los dos dice lo mismo.
	rename := cero.Add(30 * 24 * time.Hour)
	e.sql(t, "UPDATE users SET handle = 'robot-viejo' WHERE id = $1", e.robot.ID)
	e.sql(t, "UPDATE user_handles SET hasta = $2 WHERE user_id = $1 AND handle = 'robot'", e.robot.ID, rename)
	nuevo, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.nombreDesde(t, nuevo.ID, "robot", rename)

	// Antes de que el nuevo existiera solo pudo ser el viejo.
	e.landConToken(t, 1, "robot", e.ana.ID, rename.Add(-24*time.Hour))
	e.wantAuthor(t, 1, e.robot.ID, autoria.Token)
	// Después, la hora no dice quién fue: el viejo con un jigd adelantado, con un token aún vigente o con un cambio que esperó
	// su aprobación llega con hora posterior al cambio de nombre. Sin prueba no se enlaza.
	for tx, at := range map[uint64]time.Time{2: rename.Add(time.Second), 3: rename.Add(4 * time.Minute), 4: rename.Add(72 * time.Hour), 5: rename.Add(-time.Second)} {
		e.landConToken(t, tx, "robot", e.ana.ID, at)
		e.wantAuthor(t, tx, uuid.Nil, "")
	}
	// Con otro responsable no hay duda: el nombre lo tiene un solo agente suyo.
	ajeno, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "de-beto", DisplayName: "de-beto", ResponsibleUserID: &e.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, "UPDATE users SET handle = 'robot-nuevo' WHERE id = $1", nuevo.ID)
	e.sql(t, "UPDATE users SET handle = 'robot' WHERE id = $1", ajeno.ID)
	e.nombreDesde(t, ajeno.ID, "robot", rename.Add(96*time.Hour))
	e.landConToken(t, 6, "robot", e.beto.ID, rename.Add(96*time.Hour))
	e.wantAuthor(t, 6, ajeno.ID, autoria.Token)
}
