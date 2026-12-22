package jigd

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"testing"
)

// OpenContent no junta el archivo: cada `cat` pide como mucho un trozo, y solo los que se leen.
func TestOpenContentPideSoloElTrozoQueSeLee(t *testing.T) {
	content := make([]byte, 2*StreamChunk+100)
	for i := range content {
		content[i] = byte(i % 251)
	}
	var offsets []int
	c := fakeJigd(t, func(_ string, args map[string]any) (any, *Error) {
		off, _ := args["offset"].(float64)
		ln, _ := args["length"].(float64)
		if int(ln) > StreamChunk {
			t.Errorf("se pidió más de un trozo: %v", ln)
		}
		offsets = append(offsets, int(off))
		end := min(int(off)+int(ln), len(content))
		return map[string]any{"tx": 7, "path": "big.bin", "kind": "file", "size": len(content), "hash": "h",
			"content_base64": base64.StdEncoding.EncodeToString(content[int(off):end]), "encoding": "base64",
			"offset": int(off), "length": end - int(off), "eof": end == len(content)}, nil
	})
	f, info, err := c.OpenContent(context.Background(), "jig", 7, "big.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n, err := f.Seek(0, io.SeekEnd); err != nil || n != int64(len(content)) || info.Size != n {
		t.Fatalf("tamaño: %d %d %v", n, info.Size, err)
	}
	if _, err := f.Seek(2*StreamChunk, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	tail, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(tail, content[2*StreamChunk:]) {
		t.Fatalf("final: %d bytes %v", len(tail), err)
	}
	if len(offsets) != 2 || offsets[1] != 2*StreamChunk {
		t.Errorf("un rango del final no debe pedir lo de en medio: %v", offsets)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(all, content) {
		t.Fatalf("entero: %d bytes %v", len(all), err)
	}
}
