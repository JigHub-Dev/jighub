package jigd

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"time"

	"golang.org/x/time/rate"
)

// Los trabajos masivos (una descarga, un recorrido de todos los archivos) leen por aquí, por grupos y a un ritmo común.

const (
	ritmoMasivo   = 150                       // llamadas por segundo entre todos los trabajos
	esperasMasivo = 5                         // veces que se espera lo que pida jig antes de rendirse
	esperaMaxima  = time.Minute + time.Second // lo que dura la ventana de jig
	// BlobsPerCall y BlobsBytesPerCall son lo que conviene juntar en cada Blobs: jig contesta como mucho 2 MiB por llamada.
	BlobsPerCall      = 500
	BlobsBytesPerCall = 2 << 20
)

var ritmo = rate.NewLimiter(ritmoMasivo, ritmoMasivo)

func init() { readOnlyOps["trunk_blobs"] = true }

// Tanda dice cuántos de los primeros n contenidos, de los tamaños que da size, conviene pedir en una llamada a Blobs: al
// menos uno.
func Tanda(n int, size func(int) int64) int {
	var total int64
	for i := range n {
		if total += size(i); i > 0 && (i == BlobsPerCall || total > BlobsBytesPerCall) {
			return i
		}
	}
	return n
}

// Turn espera el turno de una llamada de un trabajo masivo.
func Turn(ctx context.Context) error { return ritmo.Wait(ctx) }

// Paced corre una lectura de un trabajo masivo a su turno y, si jig está al tope, espera lo que pida y la repite. fn tiene que
// poder repetirse: no vale para lo que ya escribió parte de su resultado.
func Paced(ctx context.Context, fn func() error) error {
	for try := 0; ; try++ {
		if err := Turn(ctx); err != nil {
			return err
		}
		err := fn()
		after, limited := Limited(err)
		if !limited || try >= esperasMasivo {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(Jitter(min(max(after, time.Second), esperaMaxima))):
		}
	}
}

// Blobs da el contenido de archivos y enlaces del árbol de @tx por su huella (la de `tree`), en las menos llamadas posibles
// (`trunk_blobs`, lo que usa `jig clone`). El de un enlace es su destino.
func (c *Client) Blobs(ctx context.Context, project string, tx uint64, hashes []string) (map[string][]byte, error) {
	pending := slices.Compact(slices.Sorted(slices.Values(hashes)))
	got := make(map[string][]byte, len(pending))
	var part []byte // lo leído de pending[0], si no cupo en una respuesta
	for len(pending) > 0 {
		args := map[string]any{"project": project, "tx": tx, "hashes": pending[:min(len(pending), BlobsPerCall)]}
		if len(part) > 0 {
			args["offset"] = len(part)
		}
		var out struct {
			Blobs []struct {
				Hash string `json:"hash"`
				Data string `json:"data"`
				Next *int   `json:"next"`
			} `json:"blobs"`
		}
		if err := Paced(ctx, func() error { return c.Call(ctx, "trunk_blobs", args, &out) }); err != nil {
			return nil, err
		}
		before, had := len(pending), len(part)
		for _, b := range out.Blobs {
			if len(pending) == 0 || b.Hash != pending[0] {
				return nil, fmt.Errorf("jigd trunk_blobs: contestó un contenido que no se pidió") // idioma: no (error del protocolo con jigd)
			}
			data, err := base64.StdEncoding.DecodeString(b.Data)
			if err != nil {
				return nil, fmt.Errorf("jigd trunk_blobs: contenido ilegible: %w", err)
			}
			part = append(part, data...)
			if b.Next != nil {
				break
			}
			got[b.Hash], part, pending = part, nil, pending[1:]
		}
		if len(pending) == before && len(part) == had {
			return nil, fmt.Errorf("jigd trunk_blobs: no avanza") // idioma: no (error del protocolo con jigd)
		}
	}
	return got, nil
}
