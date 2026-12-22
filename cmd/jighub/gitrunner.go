package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"jighub/internal/config"
	"jighub/internal/gitsandbox"
	"jighub/internal/onboarding"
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

// probarClon hace con una dirección lo mismo que una importación antes de llegar a jig (clonar, mirar y medir), por el mismo
// servicio aislado, y borra el clon. Es para los ensayos de ataque: admite http y la red interna, así que solo se corre a mano en
// el servidor. El segundo argumento son los segundos sin datos tras los que se corta (0: el plazo normal).
func probarClon(args []string) error {
	if len(args) < 1 {
		return errors.New("uso: jighub git-probar clonar <url> [segundos sin datos]")
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	u, err := url.Parse(args[0])
	if err != nil {
		return err
	}
	var idle time.Duration
	if len(args) > 1 {
		n, err := strconv.Atoi(args[1])
		if err != nil {
			return err
		}
		idle = time.Duration(n) * time.Second
	}
	gitsandbox.Configure(cfg.GitSocket, true)
	job := filepath.Join(cfg.ImportDir, "importaciones", "prueba-"+strconv.Itoa(os.Getpid()))
	defer os.RemoveAll(job)
	dir := filepath.Join(job, "repo.git")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	start := time.Now()
	if err := onboarding.Clone(ctx, onboarding.CloneOpts{URL: u, Dir: dir, AllowHTTP: true, AllowPrivate: true, MaxBytes: cfg.ImportMaxMB << 20, Idle: idle}); err != nil {
		return fmt.Errorf("fallo tras %s: %w", time.Since(start).Round(time.Second), err)
	}
	an, err := onboarding.Analyze(ctx, dir, "", true, true)
	if err != nil {
		return fmt.Errorf("fallo tras %s: %w", time.Since(start).Round(time.Second), err)
	}
	fmt.Printf("ok: %d confirmaciones y %d bytes en %s\n", an.Info.Commits, an.Bytes, time.Since(start).Round(time.Second))
	return nil
}
