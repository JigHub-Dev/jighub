package osv

// Sin base de datos: que la ingesta quepa en un servicio pequeño.

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"net/url"
	"runtime"
	"strings"
	"testing"

	"jighub/internal/tope"
)

// Con el presupuesto mínimo (el de un servicio de 768 u 896 MB) lo que aparta la ingesta tiene que caber; si no, falla para
// todos los ecosistemas, pesen lo que pesen.
func TestLaIngestaCabeConElPresupuestoMinimo(t *testing.T) {
	release, ok := tope.NewMemory(tope.MinTotal).TryLend(syncMemory)
	if !ok {
		t.Fatalf("la ingesta aparta %d MB y con un presupuesto de %d MB no caben", syncMemory>>20, tope.MinTotal>>20)
	}
	release()
}

// bigZip arma un zip de n registros, sin comprimir (comprimir cien mil uno a uno tarda). Con más de 65535 lleva el final
// largo (zip64), como el de npm.
func bigZip(t *testing.T, n int) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := range n {
		body := []byte(record(fmt.Sprintf("MAL-2026-%06d", i), fmt.Sprintf("paquete-de-prueba-%06d", i), "1.0.0"))
		f, err := w.CreateRaw(&zip.FileHeader{Name: fmt.Sprintf("MAL-2026-%06d.json", i), Method: zip.Store,
			CRC32: crc32.ChecksumIEEE(body), CompressedSize64: uint64(len(body)), UncompressedSize64: uint64(len(body))})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func heap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// Lo que se tiene en memoria no crece con el directorio del zip: se lee por tramos. Con el directorio entero y los textos de
// todas las claves, cien mil entradas retienen más de 40 MB.
func TestLaDescargaSeLeePorTramos(t *testing.T) {
	const n = 100_000
	data := bigZip(t, n)
	s := NewSyncer(nil, Config{})
	before, most := heap(), uint64(0)
	rows, batches, names := 0, 0, map[byte]bool{}
	got, err := s.read(context.Background(), NPM, bytes.NewReader(data), int64(len(data)), s.max, func(batch []row) error {
		rows += len(batch)
		names[batch[0].Name[len(batch[0].Name)-1]] = true
		if batches++; batches%10 == 0 {
			most = max(most, heap())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if rows != n || got.entries != n || got.records != n || got.unreadable != 0 || len(got.seen) != n || len(names) == 0 {
		t.Fatalf("leído: %d filas, %d entradas, %d registros, %d ilegibles, %d claves", rows, got.entries, got.records, got.unreadable, len(got.seen))
	}
	held := int64(most) - int64(before)
	t.Logf("retiene %d MB como mucho", held>>20)
	if held > 20<<20 {
		t.Errorf("leyendo %d entradas se retienen %d MB", n, held>>20)
	}
	runtime.KeepAlive(data)
}

// Los tramos no cambian lo que se lee: cada entrada, una vez y en su orden, también con algo delante del zip.
func TestLosTramosDanTodasLasEntradas(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	var want []string
	for i := range 25 {
		name := fmt.Sprintf("%02d.json", i)
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
		want = append(want, name)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	s := NewSyncer(nil, Config{})
	for _, prefix := range []string{"", "algo delante"} {
		data := append([]byte(prefix), buf.Bytes()...)
		for _, size := range []int{1, 7, 25, 2000} {
			s.lim.partEntries = size
			var got []string
			var body bytes.Buffer
			err := s.parts(bytes.NewReader(data), int64(len(data)), func(files []*zip.File) error {
				if len(files) > size {
					t.Errorf("tramo de %d entradas, con un máximo de %d", len(files), size)
				}
				for _, f := range files {
					if err := readEntry(f, &body, 1<<10); err != nil {
						return err
					}
					if body.String() != f.Name {
						t.Errorf("%s trae %q", f.Name, body.String())
					}
					got = append(got, f.Name)
				}
				return nil
			})
			if err != nil || strings.Join(got, " ") != strings.Join(want, " ") {
				t.Errorf("tramos de %d con %q delante: %v %v", size, prefix, got, err)
			}
		}
	}
}

// El error que se enseña a quien administra no lleva la dirección pedida (un espejo propio puede llevar una clave en ella) y
// es corto.
func TestElErrorQueSeEnseña(t *testing.T) {
	err := fmt.Errorf("npm: %w", &url.Error{Op: "Get", URL: "https://espejo.example/clave-secreta/npm/all.zip", Err: errors.New("no responde")})
	if got := failureText(err); got != "no responde" {
		t.Errorf("error de red: %q", got)
	}
	if got := failureText(errors.New(strings.Repeat("á", 1000))); len([]rune(got)) != maxFailure {
		t.Errorf("sin recortar: %d runas", len([]rune(got)))
	}
}
