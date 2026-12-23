package rotarsecreto_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/rotarsecreto"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/twofactor"
)

var vieja, nueva, otra = bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), bytes.Repeat([]byte{3}, 32)

func TestRotar(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	alta, err := twofactor.New(pool, vieja).Begin(ctx, ana) // escrito por quien lo usa: el dato asociado es el de verdad
	if err != nil {
		t.Fatal(err)
	}

	hacer := func(de, a []byte) (rotarsecreto.Informe, error) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var in rotarsecreto.Informe
		if a == nil {
			return rotarsecreto.Comprobar(ctx, tx, de)
		}
		if in, err = rotarsecreto.Rotar(ctx, tx, de, a); err != nil {
			return in, err
		}
		return in, tx.Commit(ctx)
	}

	if _, err := hacer(otra, nueva); err == nil {
		t.Fatal("cambió con una clave actual equivocada")
	}
	if in, err := hacer(vieja, nil); err != nil || in.Secretos != 1 {
		t.Fatalf("comprobar: %+v %v", in, err)
	}
	if in, err := hacer(vieja, nueva); err != nil || in.Secretos != 1 {
		t.Fatalf("rotar: %+v %v", in, err)
	}
	despues, hay, err := twofactor.New(pool, nueva).Pending(ctx, ana)
	if err != nil || !hay || despues.Secret != alta.Secret {
		t.Fatalf("con la nueva: %v %v", hay, err)
	}
	if _, err := hacer(vieja, nueva); !errors.Is(err, rotarsecreto.ErrYaCambiada) {
		t.Fatalf("repetido: %v", err)
	}
}

func TestRotarNoCambiaNadaSiAlgoNoAbre(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	var usuarios []uuid.UUID
	for i, clave := range [][]byte{vieja, otra} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: []string{"ana", "eva"}[i], DisplayName: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := twofactor.New(pool, clave).Begin(ctx, u); err != nil {
			t.Fatal(err)
		}
		usuarios = append(usuarios, u.ID)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotarsecreto.Rotar(ctx, tx, vieja, nueva); err == nil {
		t.Fatal("no avisó de lo que no abre")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	row, err := q.GetUserTOTP(ctx, usuarios[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := secretbox.Open(vieja, "totp:"+usuarios[0].String(), row.SecretSealed); err != nil {
		t.Fatalf("lo que sí abría tiene que seguir con la vieja: %v", err)
	}
}

// Una columna cifrada que no esté en la lista para el cambio: se quedaría con la clave vieja y perdida.
func TestNoFaltaNingunaColumna(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := rotarsecreto.Comprobar(ctx, tx, vieja); err != nil {
		t.Fatal(err)
	}
}

// En marcha conviven valores de las dos claves: solo se vuelven a cifrar los de la anterior, y al acabar la actual abre todo.
func TestRotarEnMarcha(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	altas := map[string]string{}
	var usuarios []store.User
	for i, clave := range [][]byte{vieja, nueva} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: []string{"ana", "eva"}[i], DisplayName: "x"})
		if err != nil {
			t.Fatal(err)
		}
		alta, err := twofactor.New(pool, clave).Begin(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		altas[u.Handle], usuarios = alta.Secret, append(usuarios, u)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, err := rotarsecreto.RotarEnMarcha(ctx, tx, vieja, nueva)
	if err != nil || in.Secretos != 1 || in.YaNuevos != 1 {
		t.Fatalf("rotar: %+v %v", in, err)
	}
	if _, err := rotarsecreto.Comprobar(ctx, tx, nueva); err != nil {
		t.Fatalf("la actual sola: %v", err)
	}
	if in, err := rotarsecreto.RotarEnMarcha(ctx, tx, vieja, nueva); err != nil || in.Secretos != 0 || in.YaNuevos != 2 {
		t.Fatalf("repetido: %+v %v", in, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, u := range usuarios {
		despues, hay, err := twofactor.New(pool, nueva).Pending(ctx, u)
		if err != nil || !hay || despues.Secret != altas[u.Handle] {
			t.Fatalf("%s: %v %v", u.Handle, hay, err)
		}
	}
}
