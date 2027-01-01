package db

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Una conexión parada unos segundos no se comprueba preguntando a PostgreSQL; una que él cerró, sí, y no llega a usarse.
func TestSoloSePreguntaPorLaConexionQueLoNecesita(t *testing.T) {
	url := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("sin JIGHUB_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	c, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(idle time.Duration) bool {
		return hayQuePreguntar(ctx, pgxpool.ShouldPingParams{Conn: c.Conn(), IdleDuration: idle})
	}
	if ask(5 * time.Second) {
		t.Error("pregunta por una conexión sana parada 5 segundos")
	}
	if !ask(time.Minute) {
		t.Error("no pregunta por una parada un minuto")
	}
	pid := c.Conn().PgConn().PID()
	if _, err := pool.Exec(ctx, "SELECT pg_terminate_backend($1)", pid); err != nil {
		t.Fatal(err)
	}
	for i := 0; !ask(5 * time.Second); i++ {
		if i > 300 {
			t.Fatal("no notó que PostgreSQL cerró la conexión")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.Release()
	time.Sleep(pingTras + 100*time.Millisecond) // como con el ping de pgx, la recién usada no se mira
	for range 5 {
		if err := pool.QueryRow(ctx, "SELECT 1").Scan(new(int)); err != nil {
			t.Fatalf("se usó una conexión cerrada: %v", err)
		}
	}
}

// Con una lectura esperando en la conexión, como la que pgx deja tras una escritura lenta, mirar no espera: si lo hiciera, la conexión no
// volvería nunca al grupo y acabaría por no quedar ninguna.
func TestMirarLaConexionNoEsperaALaLecturaPendiente(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	other, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	go func() { _, _ = c.Read(make([]byte, 1)) }()
	time.Sleep(50 * time.Millisecond) // la lectura ya espera
	said := make(chan bool, 1)
	go func() { said <- callada(c) }()
	select {
	case quiet := <-said:
		if !quiet {
			t.Error("una conexión sana y sin nada por leer no sale callada")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mirar la conexión se quedó esperando a la lectura pendiente")
	}
}
