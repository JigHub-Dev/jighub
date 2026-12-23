package main

import (
	"context"
	"fmt"
	"net"
	"os"

	"jighub/internal/gitsandbox"
)

// gitRunner es el servicio `jighub-git@.service`: systemd lo arranca por cada conexión al socket, con ella en la entrada estándar,
// como el usuario aislado y sin la configuración de jighub (docs/DESPLIEGUE.md).
func gitRunner() error {
	srv, err := gitsandbox.NewServerFromEnv()
	if err != nil {
		return err
	}
	conn, err := net.FileConn(os.Stdin)
	if err != nil {
		return fmt.Errorf("git-runner: la entrada estándar tiene que ser el socket de la petición: %w", err)
	}
	defer conn.Close()
	return srv.Serve(context.Background(), conn)
}
