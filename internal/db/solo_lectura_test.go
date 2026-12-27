package db_test

import (
	"context"
	"testing"

	"jighub/internal/db"
	"jighub/internal/dbtest"
)

// Una sentencia que escribe no llega a la base con un contexto de solo lectura, y la conexión sigue sirviendo.
func TestSoloLecturaNoEscribe(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `CREATE TABLE solo_lectura_prueba (n int)`); err != nil {
		t.Fatal(err)
	}
	ro, quiso := db.SoloLectura(ctx)
	tx, err := pool.Begin(ro) // abrir y cerrar una transacción no es escribir
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ro, `SELECT count(*) FROM solo_lectura_prueba`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ro); err != nil || quiso() {
		t.Fatalf("leer quedó anotado como escribir: %v %v", quiso(), err)
	}
	for _, sql := range []string{
		`INSERT INTO solo_lectura_prueba VALUES (1)`,
		`WITH x AS (INSERT INTO solo_lectura_prueba VALUES (2) RETURNING n) SELECT n FROM x`,
	} {
		if _, err := pool.Exec(ro, sql); err == nil {
			t.Errorf("salió: %s", sql)
		}
	}
	if _, err := pool.Exec(ro, `INSERT INTO solo_lectura_prueba VALUES ($1)`, 3); err == nil {
		t.Error("salió con argumentos")
	}
	if !quiso() {
		t.Error("no quedó anotado")
	}
	if err := pool.QueryRow(ro, `SELECT count(*) FROM solo_lectura_prueba`).Scan(&n); err != nil || n != 0 {
		t.Errorf("filas %d, %v", n, err)
	}
}
