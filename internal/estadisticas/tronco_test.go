package estadisticas

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"jighub/internal/jigd"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// De las entradas solo cuentan los lands del rango; lo revertido se marca y la persona declarada es cosa de miembros.
func TestReunir(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	who, of := "carla", int64(2)
	entradas := []entrada{
		{Tx: 4, Kind: "revert", OfTx: &of, At: now},
		{Tx: 3, Kind: "import", At: now},
		{Tx: 2, Kind: "land", Agent: "ana", Human: &who, At: now},
		{Tx: 1, Kind: "land", Agent: "ana", At: now.AddDate(0, 0, -40)},
	}
	c := Cifras{Desde: Desde(now, 7)}
	cambios, txs := c.reunir(entradas)
	if len(cambios) != 1 || len(txs) != 1 || !cambios[0].Revertido || cambios[0].Persona != "" || len(c.PorDia) != 1 {
		t.Errorf("no miembro: %+v %v %v", cambios, txs, c.PorDia)
	}
	c = Cifras{Desde: Desde(now, 7), Miembro: true, Tronco: "version/1"}
	cambios, _ = c.reunir(entradas)
	if cambios[0].Persona != "carla" {
		t.Errorf("miembro: %+v", cambios)
	}
	firmar(cambios, 2, "ana")
	if cambios[0].Persona != "@ana" || c.ConChoques() || c.Sufijo() != "-version~1" {
		t.Errorf("tronco: %+v %v %q", cambios, c.ConChoques(), c.Sufijo())
	}
}

// Un log que no avanza se corta a la segunda llamada como mucho y las cifras no se dan por completas.
func TestCargarTroncoSinAvance(t *testing.T) {
	dir, err := os.MkdirTemp("", "je")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var calls atomic.Int64
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID any
					Op string
				}
				_ = json.Unmarshal(line, &req)
				res := map[string]any{}
				if req.Op == "log" {
					// Tras veinte llamadas se acaba, para que un bucle sin salida no cuelgue la prueba.
					res = map[string]any{"records": []any{}, "more": calls.Add(1) < 20, "next_before": 9}
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": res})
			}()
		}
	}()
	tr := OtroTronco(jigd.New(sock), "p", jigd.TrunkInfo{Name: "v1"})
	_, err = CargarTronco(context.Background(), nil, uuid.Nil, *tr, time.Now().AddDate(0, 0, -7), false)
	if err == nil || !strings.Contains(err.Error(), "no avanza") || calls.Load() > 2 {
		t.Errorf("%d llamadas, %v", calls.Load(), err)
	}
}
