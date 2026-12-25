package db

import (
	"context"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	pingTras   = time.Second      // lo que pgx deja pasar sin comprobar una conexión
	pingSeguro = 30 * time.Second // más parada que esto, se pregunta siempre a PostgreSQL
)

// hayQuePreguntar sustituye al ping con el que pgx comprueba toda conexión parada más de un segundo, que en reposo es una
// transacción de más por consulta. Que PostgreSQL cerró se ve en el propio socket sin escribir nada: solo se pregunta si ahí hay
// algo, si no se puede mirar (TLS) o si lleva parada lo bastante como para que un cortafuegos la haya olvidado.
func hayQuePreguntar(_ context.Context, p pgxpool.ShouldPingParams) bool {
	if p.IdleDuration <= pingTras {
		return false
	}
	return p.IdleDuration >= pingSeguro || !callada(p.Conn.PgConn().Conn())
}

// callada dice si la conexión sigue abierta y no hay nada por leer.
func callada(conn any) bool {
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return false
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return false
	}
	quiet := false
	err = raw.Read(func(fd uintptr) bool {
		var b [1]byte
		_, _, err := syscall.Recvfrom(int(fd), b[:], syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
		quiet = err == syscall.EAGAIN || err == syscall.EWOULDBLOCK
		return true
	})
	return err == nil && quiet
}
