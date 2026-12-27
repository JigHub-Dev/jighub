// Command terminal es el programa de terminal de jighub. El nombre con el que se instala está en internal/terminalid:
//
//	go build -o jh ./cmd/terminal
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"jighub/internal/terminal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	maquina, _ := os.Hostname()
	entrada, err := os.Stdin.Stat()
	code := terminal.Ejecutar(ctx, terminal.Entorno{
		Args: os.Args[1:], Entrada: os.Stdin, EntradaEsTerminal: err != nil || entrada.Mode()&os.ModeCharDevice != 0,
		Salida: os.Stdout, Errores: os.Stderr, Var: os.Getenv,
		Maquina: maquina, Sistema: runtime.GOOS + " " + runtime.GOARCH,
		InglesSiNoLoDice: true,
	})
	stop()
	os.Exit(code)
}
