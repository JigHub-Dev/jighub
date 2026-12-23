package issues_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Transferir e importar toman el número y después el texto del proyecto. Crear sigue ese orden: mientras espera el número no
// tiene el texto, y los dos no se abrazan (40P01).
func TestCrearNoSeCruzaConQuienYaTomoElNumero(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.conv.Meter = &accounts.TextLimit{}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := store.New(tx).NextProjectNumber(ctx, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "A la vez", Body: "texto"})
		result <- err
	}()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting int
		err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`,
			int32(tx.Conn().PgConn().PID())).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting >= 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("crear no llegó a esperar el número")
		}
	}
	if _, err := store.New(tx).AddProjectText(ctx, store.AddProjectTextParams{ProjectID: e.proj.ID}); err != nil {
		t.Fatalf("crear no puede tener ya el texto del proyecto: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatalf("crea al soltar el número: %v", err)
	}
}

// Dos traslados en sentidos opuestos cogen las filas de texto de los dos proyectos en el mismo orden: mientras Move espera la
// primera no tiene la segunda.
func TestMoverTextoCogeLasDosFilasEnOrden(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	other, _ := e.second(t)
	low, high := e.proj.ID, other.ID
	if high.String() < low.String() {
		low, high = high, low
	}
	meter := &accounts.TextLimit{}
	for _, id := range []uuid.UUID{low, high} { // filas que ya existen, como en un proyecto con texto
		if _, err := e.q.AddProjectText(ctx, store.AddProjectTextParams{ProjectID: id, Bytes: 100, OutsideBytes: 100}); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := store.New(tx).AddProjectText(ctx, store.AddProjectTextParams{ProjectID: low}); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		moving, err := e.pool.Begin(ctx)
		if err != nil {
			result <- err
			return
		}
		defer func() { _ = moving.Rollback(ctx) }()
		if err := meter.Move(ctx, store.New(moving), high, low, e.ana.ID, 10, 10); err != nil {
			result <- err
			return
		}
		result <- moving.Commit(ctx)
	}()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting int
		err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`,
			int32(tx.Conn().PgConn().PID())).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting >= 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("mover no llegó a esperar la primera fila")
		}
	}
	if _, err := store.New(tx).AddProjectText(ctx, store.AddProjectTextParams{ProjectID: high}); err != nil {
		t.Fatalf("mover no puede tener ya la segunda fila: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatalf("mueve al soltar la primera: %v", err)
	}
}

// El mismo texto con enlaces, pegado una y otra vez por quien no tiene rol, se corta antes que el tope por hora.
func TestMismoTextoConEnlacesSeCorta(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	meter := &accounts.TextLimit{}
	e.conv.Meter = meter
	i, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno", Body: "texto"})
	if err != nil {
		t.Fatal(err)
	}
	sub := conv.Subject{Project: e.cp, Kind: "issue", Key: strconv.Itoa(i.Number)}
	say := func(actor conv.Actor, body string) error {
		_, err := e.conv.AddComment(ctx, sub, actor, conv.CommentInput{Body: body})
		return err
	}
	ana := conv.User(e.ana.ID, "ana")
	const ad = "Compra ya en https://ejemplo.test/oferta"
	for n := range accounts.RepeatedLinksPerDay {
		if err := say(ana, ad); err != nil {
			t.Fatalf("copia %d: %v", n+1, err)
		}
	}
	var limit *accounts.Error
	if err := say(ana, ad); !errors.As(err, &limit) || limit.Kind != accounts.KindRate {
		t.Fatalf("la siguiente copia se niega: %v", err)
	}
	// Lo de su agente cuenta con lo suyo.
	bot := conv.User(e.bot.ID, "robot")
	bot.Kind = "agent"
	if err := say(bot, ad); !errors.As(err, &limit) {
		t.Errorf("el agente no la repite por ella: %v", err)
	}
	for range accounts.RepeatedLinksPerDay + 1 {
		if err := say(ana, "+1"); err != nil {
			t.Fatalf("sin enlaces se puede repetir: %v", err)
		}
	}
	meter.HasRole = func(context.Context, store.User, uuid.UUID) bool { return true }
	if err := say(ana, ad); err != nil {
		t.Errorf("quien tiene rol no tiene este freno: %v", err)
	}
}
