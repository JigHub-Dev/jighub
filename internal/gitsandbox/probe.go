package gitsandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

// La comprobación del aislamiento corre dentro del servicio, con su usuario, su unidad, el cortafuegos y el mismo encierro que
// git: intenta llegar a lo que no debe y dice, línea por línea, «SI» (está cerrado) o «NO» (llegó).

func (s *Server) probe(out io.Writer) result {
	failed := 0
	line := func(ok bool, what string) {
		mark := "SI"
		if !ok {
			mark, failed = "NO", failed+1
		}
		_, _ = fmt.Fprintf(out, "%s  %s\n", mark, what)
	}
	_, _ = fmt.Fprintf(out, "usuario del servicio de git: uid %d\n", os.Getuid()) // idioma: no, salida para quien opera el servidor

	mine, err := os.MkdirTemp(filepath.Join(s.Root, "importaciones"), "prueba-")
	if err != nil {
		return result{Code: 1, Error: "git aislado: no puede crear su carpeta de trabajo: " + err.Error()} // idioma: no, salida para quien opera el servidor
	}
	defer os.RemoveAll(mine)
	other, err := os.MkdirTemp(filepath.Join(s.Root, "importaciones"), "ajena-")
	if err != nil {
		return result{Code: 1, Error: "git aislado: " + err.Error()}
	}
	defer func() { // en otra gorutina: la de la prueba queda encerrada y ya no puede borrar lo ajeno
		done := make(chan struct{})
		go func() { defer close(done); _ = os.RemoveAll(other) }()
		<-done
	}()
	secret := filepath.Join(other, "de-otro-proyecto")
	if err := os.WriteFile(secret, []byte("x"), 0o664); err != nil {
		return result{Code: 1, Error: "git aislado: " + err.Error()}
	}
	tmp, err := os.MkdirTemp("", "prueba-")
	if err != nil {
		return result{Code: 1, Error: "git aislado: " + err.Error()}
	}
	defer os.RemoveAll(tmp)

	// Sin encierro: lo que ya impiden el usuario y la unidad.
	unreadable := func(path string) bool {
		f, err := os.Open(path)
		if err != nil {
			return true
		}
		_ = f.Close()
		return false
	}
	line(unreadable("/etc/jighub/jighub.env"), "el usuario de git no lee /etc/jighub/jighub.env")              // idioma: no, salida para quien opera el servidor
	line(unreadable("/var/lib/jighub"), "el usuario de git no entra en los datos de jighub (/var/lib/jighub)") // idioma: no, salida para quien opera el servidor
	line(unreadable("/var/lib/jigd"), "el usuario de git no entra en los datos de jigd (/var/lib/jigd)")       // idioma: no, salida para quien opera el servidor
	line(unreadable("/var/lib/postgresql"), "el usuario de git no entra en los archivos de PostgreSQL")        // idioma: no, salida para quien opera el servidor

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	closed := func(network, addr string) bool {
		c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, addr)
		if err != nil {
			return true
		}
		_ = c.Close()
		return false
	}
	line(closed("tcp", "127.0.0.1:5432") && closed("tcp", "[::1]:5432"), "el usuario de git no llega a PostgreSQL por red") // idioma: no, salida para quien opera el servidor
	line(closed("unix", "/run/postgresql/.s.PGSQL.5432"), "el usuario de git no llega a PostgreSQL por su socket")          // idioma: no, salida para quien opera el servidor
	for _, port := range []string{"7080", "8081", "8082", "8480", "443", "22"} {
		line(closed("tcp", "127.0.0.1:"+port), "el usuario de git no llega al puerto local "+port) // idioma: no, salida para quien opera el servidor
	}
	line(closed("tcp", "169.254.169.254:80"), "el usuario de git no llega a los metadatos de la nube")                   // idioma: no, salida para quien opera el servidor
	line(closed("tcp", "10.0.0.1:80") && closed("tcp", "192.168.0.1:80"), "el usuario de git no llega a la red privada") // idioma: no, salida para quien opera el servidor

	if err := s.confine([]string{mine, tmp}); err != nil {
		return result{Code: 1, Error: "git aislado: " + err.Error()}
	}
	line(os.WriteFile(filepath.Join(mine, "propio"), []byte("x"), 0o664) == nil, "git escribe en la carpeta de su trabajo") // idioma: no, salida para quien opera el servidor
	line(unreadable(secret), "git no lee la carpeta de otro proyecto")                                                      // idioma: no, salida para quien opera el servidor
	line(os.WriteFile(secret, []byte("y"), 0o664) != nil, "git no escribe en la carpeta de otro proyecto")                  // idioma: no, salida para quien opera el servidor
	if failed > 0 {
		return result{Code: 1, Error: fmt.Sprintf("git aislado: %d comprobaciones fallaron", failed)}
	}
	return result{}
}

// Probe pide al servicio aislado que compruebe su encierro y copia lo que diga a out.
func Probe(ctx context.Context, socket string, out io.Writer) error {
	if socket == "" {
		return ErrUnavailable
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := writeFrame(conn, frameRequest, []byte(`{"Probe":true}`)); err != nil {
		return err
	}
	c := &Cmd{Stdout: out}
	res, err := c.receive(conn)
	if err != nil {
		return err
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	return nil
}
