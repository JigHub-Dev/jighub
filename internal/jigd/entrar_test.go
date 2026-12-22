package jigd

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lukechampine.com/blake3"

	"jighub/internal/authz"
)

func blakeHex(b []byte) string {
	sum := blake3.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// landingJigd es un jigd de juguete que anuncia que `land` con `files` une contra `base`.
func landingJigd(t *testing.T, handler func(string, map[string]any) (any, *Error)) *Client {
	t.Helper()
	return fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op == "ping" {
			return map[string]any{"pid": 1, "capabilities": []string{CapLandFilesBase}}, nil
		}
		return handler(op, args)
	})
}

// blobJigd es un jigd que además recibe contenido grande.
func blobJigd(t *testing.T, handler func(string, map[string]any) (any, *Error)) *Client {
	t.Helper()
	return fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op == "ping" {
			return map[string]any{"pid": 1, "capabilities": []string{CapLandFilesBase, CapBlobPut}}, nil
		}
		return handler(op, args)
	})
}

// `land` manda los archivos dentro de la petición, sin carpeta: texto o base64 según lo que ocupe menos, borrados, `base` como
// `@N` y el tronco que pide la entrada, no el que traiga el contexto.
func TestLandSendsFilesInTheRequest(t *testing.T) {
	var got []map[string]any
	c := landingJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op != "land" {
			t.Errorf("op inesperada %s", op)
		}
		got = append(got, args)
		return map[string]any{"landed": true, "tx": 8}, nil
	})
	html := strings.Repeat("<&>", 100) // escapado en JSON ocupa seis veces más: va en base64
	in := LandInput{Project: "p", Base: 7, Task: "tarea", Motive: "motivo", Agent: "ana", IfUnchangedSince: 7, Files: []LandFile{
		{Path: "a.txt", Content: []byte("hola\n")},
		{Path: "b.html", Content: []byte(html), Exec: true},
		{Path: "c.bin", Content: []byte{0xff, 0x00}},
		{Path: "vacio", Content: nil},
		{Path: "d.txt", Delete: true},
	}}
	out, err := c.Land(WithTrunk(context.Background(), "otro"), in)
	if err != nil || out.Tx != 8 || out.IsPending() {
		t.Fatalf("land: %+v %v", out, err)
	}
	a := got[0]
	if a["project"] != "p" || a["base"] != "@7" || a["task"] != "tarea" || a["motive"] != "motivo" || a["agent"] != "ana" || a["if_unchanged_since"] != "@7" {
		t.Fatalf("argumentos: %v", a)
	}
	for _, no := range []string{"folder", "trunk", "notes", "author", "human", "links"} {
		if _, ok := a[no]; ok {
			t.Errorf("no debe mandar %q: %v", no, a[no])
		}
	}
	want := `[{"content":"hola\n","executable":false,"path":"a.txt"},` +
		`{"content_base64":"` + base64.StdEncoding.EncodeToString([]byte(html)) + `","executable":true,"path":"b.html"},` +
		`{"content_base64":"/wA=","executable":false,"path":"c.bin"},` +
		`{"content":"","executable":false,"path":"vacio"},` +
		`{"delete":true,"path":"d.txt"}]`
	if files, _ := json.Marshal(a["files"]); string(files) != want {
		t.Fatalf("files:\n%s\nse esperaba\n%s", files, want)
	}
	in.Trunk = "rev"
	if _, err := c.Land(context.Background(), in); err != nil || got[1]["trunk"] != "rev" {
		t.Fatalf("tronco: %v %v", got[1]["trunk"], err)
	}
}

// Lo que no cabe en la petición sube antes por `blob_put` en partes de 2 MiB, lo pequeño viaja dentro y solo sube lo que jig no tenga.
// El contenido puede estar en memoria o en un archivo del disco; en los dos casos es un solo `land`.
func TestLandUploadsWhatDoesNotFit(t *testing.T) {
	big := []byte(strings.Repeat("a", 5<<20+10))
	mid := []byte(strings.Repeat("b", 1<<20+512<<10))
	small := []byte("c\n")
	spooled, err := Spool(t.TempDir(), strings.NewReader(string(big)), int64(len(big)))
	if err != nil || spooled.Hash != blakeHex(big) || spooled.Size != int64(len(big)) {
		t.Fatalf("spool: %+v %v", spooled, err)
	}
	var order []string
	var uploaded []byte
	var files []any
	c := blobJigd(t, func(op string, args map[string]any) (any, *Error) {
		order = append(order, op)
		switch op {
		case "blob_missing":
			if h, _ := json.Marshal(args["hashes"]); string(h) != `["`+blakeHex(big)+`"]` {
				t.Errorf("hashes: %s", h)
			}
			return map[string]any{"missing": []string{blakeHex(big)}}, nil
		case "blob_put":
			if args["hash"] != blakeHex(big) || args["offset"] != float64(len(uploaded)) {
				t.Errorf("trozo: %v desde %v", args["hash"], args["offset"])
			}
			part, _ := base64.StdEncoding.DecodeString(args["data"].(string))
			if len(part) > 2<<20 {
				t.Errorf("parte de %d bytes", len(part))
			}
			uploaded = append(uploaded, part...)
			last := len(uploaded) == len(big)
			if args["last"] != last {
				t.Errorf("last: %v con %d bytes", args["last"], len(uploaded))
			}
			if last {
				return map[string]any{"stored": true}, nil
			}
			return map[string]any{"stored": false, "next": len(uploaded)}, nil
		}
		files = args["files"].([]any)
		return map[string]any{"landed": true, "tx": 2}, nil
	})
	_, err = c.Land(context.Background(), LandInput{Project: "p", Base: 1, Files: []LandFile{
		{Path: "small", Content: small}, {Path: "mid", Content: mid}, {Path: "big", Source: spooled, KeepMode: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"blob_missing", "blob_put", "blob_put", "blob_put", "land"}) || string(uploaded) != string(big) {
		t.Fatalf("orden %v, subidos %d", order, len(uploaded))
	}
	f := func(i int) map[string]any { return files[i].(map[string]any) }
	if f(2)["blob"] != blakeHex(big) || f(2)["content"] != nil || f(1)["content"] != string(mid) || f(0)["content"] != "c\n" {
		t.Fatalf("files: %v / %v", f(2), f(0)["content"])
	}
	if _, ok := f(2)["executable"]; ok {
		t.Fatalf("con KeepMode no se manda executable: %v", f(2))
	}
}

// Un hueco se sigue desde donde dice jig, y un contenido que caducó antes del `land` se vuelve a subir una vez.
func TestLandResumesAndRetriesBlobs(t *testing.T) {
	big := []byte(strings.Repeat("z", 4<<20))
	puts, lands := 0, 0
	c := blobJigd(t, func(op string, args map[string]any) (any, *Error) {
		switch op {
		case "blob_missing":
			return map[string]any{"missing": []string{blakeHex(big)}}, nil
		case "blob_put":
			puts++
			switch {
			case puts == 2: // jig perdió lo que tenía: pide empezar de cero
				return nil, &Error{Code: "InvalidArgument", Message: "hueco", Details: json.RawMessage(`{"reason":"offset","next":0}`)}
			case args["last"] == true:
				return map[string]any{"stored": true}, nil
			}
			return map[string]any{"stored": false, "next": 2 << 20}, nil
		}
		if lands++; lands == 1 {
			return nil, &Error{Code: "InvalidArgument", Message: "faltan", Details: json.RawMessage(`{"reason":"unknown_blob","missing":[]}`)}
		}
		return map[string]any{"landed": true, "tx": 3}, nil
	})
	out, err := c.Land(context.Background(), LandInput{Project: "p", Base: 1, Files: []LandFile{{Path: "z", Content: big}}})
	if err != nil || out.Tx != 3 || lands != 2 || puts != 6 {
		t.Fatalf("land: %+v %v (lands %d, partes %d)", out, err, lands, puts)
	}
}

// Los topes salen de lo que anuncia jigd.
func TestLandLimits(t *testing.T) {
	with, err := blobJigd(t, nil).LandLimits(context.Background())
	if err != nil || !with.Blobs || with.MaxBytes != 90<<20 || with.MaxFiles != 5000 || with.MaxFileBytes != 10<<20 {
		t.Fatalf("con blob_put: %+v %v", with, err)
	}
	without, err := landingJigd(t, nil).LandLimits(context.Background())
	if err != nil || without.Blobs || without.MaxBytes != 3<<20 || without.MaxFiles != 1000 {
		t.Fatalf("sin blob_put: %+v %v", without, err)
	}
	if _, err := Spool(t.TempDir(), strings.NewReader("1234"), 3); !errors.Is(err, ErrSpoolTooLarge) {
		t.Fatalf("spool pasado de tope: %v", err)
	}
}

// Un choque llega con los archivos; el ensayo no escribe (`dry_run`) y exige que jig conteste como a un ensayo.
func TestGraftConflictAndRehearsal(t *testing.T) {
	details := json.RawMessage(`{"reason":"merge","tip":9,"clashes_at":"rev@2","conflicts":[{"path":"a","base_hash":"h0","mine_hash":"h1","theirs_hash":null,"txs":[8,9]}]}`)
	dry := true
	var got []map[string]any
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		got = append(got, args)
		if args["dry_run"] == true {
			var d map[string]any
			_ = json.Unmarshal(details, &d)
			d["dry_run"], d["clean"] = dry, false
			return d, nil
		}
		if args["motive"] == "retenido" {
			return map[string]any{"landed": false, "pending": true, "approval": "A3"}, nil
		}
		return nil, &Error{Code: "Conflict", Message: "choca", Details: details}
	})
	ctx := context.Background()
	in := GraftInput{Project: "p", Source: "rev@2..rev@2", Motive: "m", Agent: "ana", Squash: true, Author: "Ana"}
	r, err := c.GraftRehearsal(ctx, in)
	if err != nil || r.Clean || r.Tip != 9 || r.ClashesAt != "rev@2" || len(r.Conflicts) != 1 || r.Conflicts[0].TheirsHash != "" || !slices.Equal(r.Conflicts[0].Txs, []uint64{8, 9}) {
		t.Fatalf("ensayo: %+v %v", r, err)
	}
	if a := got[0]; a["source"] != "rev@2..rev@2" || a["squash"] != true || a["author"] != "Ana" || a["folder"] != nil || a["trunk"] != nil {
		t.Fatalf("argumentos: %v", a)
	}
	_, err = c.Graft(ctx, in)
	if d, ok := ConflictOf(err); !ok || d.Tip != 9 || d.ClashesAt != "rev@2" || d.Conflicts[0].Path != "a" {
		t.Fatalf("choque: %+v %v", d, err)
	}
	if got[1]["dry_run"] != nil {
		t.Fatal("unir no es ensayar")
	}
	in.Motive = "retenido"
	if g, err := c.Graft(ctx, in); err != nil || !g.IsPending() || g.Approval != "A3" || g.Landed {
		t.Fatalf("retenido: %+v %v", g, err)
	}
	dry = false
	if _, err := c.GraftRehearsal(ctx, in); err == nil {
		t.Fatal("una respuesta sin dry_run no es un ensayo")
	}
}

// Un jigd que todavía pide carpeta rechaza sin escribir y se explica como un jigd viejo.
func TestFolderOnlyJigdIsOutdated(t *testing.T) {
	c := landingJigd(t, func(op string, args map[string]any) (any, *Error) {
		return nil, &Error{Code: "InvalidArgument", Message: "falta el argumento 'folder'"}
	})
	ctx := context.Background()
	_, errLand := c.Land(ctx, LandInput{Project: "p", Base: 1})
	_, errGraft := c.Graft(ctx, GraftInput{Project: "p"})
	for _, err := range []error{errLand, errGraft} {
		var je *Error
		if !errors.As(err, &je) || je.Code != CodeOutdated || !strings.Contains(err.Error(), "carpeta de trabajo") {
			t.Fatalf("error: %v", err)
		}
	}
}

// Un jigd que ignora `base` pisaría lo que hubiera entrado: no se le manda el `land`. Y uno sin `blob_put` dice que no cabe.
func TestLandNeedsWhatJigdAnnounces(t *testing.T) {
	old := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op != "ping" {
			t.Errorf("a un jigd sin la capacidad no se le manda %s", op)
		}
		return map[string]any{"pid": 1}, nil
	})
	_, err := old.Land(context.Background(), LandInput{Project: "p", Base: 1})
	var je *Error
	if !errors.As(err, &je) || je.Code != CodeOutdated || !strings.Contains(je.Message, "base") {
		t.Fatalf("jigd sin land_files_base: %v", err)
	}

	noBlobs := landingJigd(t, func(op string, args map[string]any) (any, *Error) {
		t.Errorf("sin blob_put no se manda %s", op)
		return nil, nil
	})
	_, err = noBlobs.Land(context.Background(), LandInput{Project: "p", Base: 1, Files: []LandFile{{Path: "g", Content: []byte(strings.Repeat("a", 4<<20))}}})
	if !errors.As(err, &je) || je.Code != "InvalidArgument" || !strings.Contains(je.Message, "3 MiB") || !strings.Contains(string(je.Details), "too_large") {
		t.Fatalf("archivo grande sin blob_put: %v", err)
	}

	// Lo que ya estaba en el tronco cuenta como «nada que entrar».
	same := landingJigd(t, func(string, map[string]any) (any, *Error) {
		return map[string]any{"landed": false, "already_in_trunk": true, "tx": 4}, nil
	})
	if out, err := same.Land(context.Background(), LandInput{Project: "p", Base: 1}); err != nil || !out.NothingToLand || out.Tx != 4 {
		t.Fatalf("ya en el tronco: %+v %v", out, err)
	}
}

// El permiso `act_as` se averigua con un `land` de ensayo sin archivos.
func TestActAsProbeIsADryRun(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		lands := 0
		c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
			switch op {
			case "ping":
				return map[string]any{"pid": 1}, nil
			case "log":
				return map[string]any{"tip": 4}, nil
			case "land":
				lands++
				if args["dry_run"] != true || len(args["files"].([]any)) != 0 || args["author"] == nil || args["base"] != "@4" {
					t.Errorf("sonda: %v", args)
				}
				if !allowed {
					return nil, &Error{Code: "Forbidden", Message: "no", Details: json.RawMessage(`{"permission":"act_as"}`)}
				}
				return map[string]any{"dry_run": true, "landed": false, "clean": true}, nil
			}
			t.Errorf("op inesperada %s", op)
			return nil, nil
		})
		for range 2 {
			if got, err := c.ActAsAllowed(context.Background(), "p"); err != nil || got != allowed {
				t.Fatalf("act_as: %v %v", got, err)
			}
		}
		if lands != 1 {
			t.Fatalf("se pregunta una vez por proceso de jigd: %d", lands)
		}
	}
}

// Por red, lo que uno escribe va firmado por su token sin declarar `author` (jig pediría `act_as`); lo de otra persona sí lo declara.
func TestOwnChangesAreSignedWithoutAuthor(t *testing.T) {
	ctx := WithIdentity(context.Background(), Identity{Handle: "ana"})
	own := map[string]any{"project": "p", "author": "ana"}
	if got := signedByToken(ctx, "land", own); got["author"] != nil || got["human"] != nil {
		t.Errorf("land propio: %v", got)
	}
	if got := signedByToken(ctx, "graft", own); got["author"] != nil || got["human"] != "ana" {
		t.Errorf("graft propio: %v", got)
	}
	if own["author"] != "ana" {
		t.Error("cambió los argumentos de quien llama")
	}
	for name, got := range map[string]map[string]any{
		"lo de otra persona": signedByToken(ctx, "graft", map[string]any{"author": "beto"}),
		"sin persona":        signedByToken(context.Background(), "graft", map[string]any{"author": "ana"}),
		"otra operación":     signedByToken(ctx, "mark_create", map[string]any{"author": "ana"}),
	} {
		if got["author"] == nil || got["human"] != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Gate corta el envío por partes (disco casi lleno): no se manda la parte siguiente ni el `land`.
func TestLandGateStopsBlobs(t *testing.T) {
	var ops []string
	c := blobJigd(t, func(op string, args map[string]any) (any, *Error) {
		ops = append(ops, op)
		switch op {
		case "blob_missing":
			return map[string]any{"missing": args["hashes"]}, nil
		case "blob_put":
			off, _ := args["offset"].(float64)
			return map[string]any{"stored": false, "next": int(off) + blobPart}, nil
		}
		t.Errorf("op inesperada %s", op)
		return nil, &Error{Code: "InvalidArgument", Message: op}
	})
	full := errors.New("disco lleno")
	asked := 0
	_, err := c.Land(context.Background(), LandInput{Project: "p", Base: 1, Task: "t", Motive: "m", Agent: "ana",
		Files: []LandFile{{Path: "grande.bin", Content: []byte(strings.Repeat("a", 5<<20))}},
		Gate: func() error {
			if asked++; asked > 1 {
				return full
			}
			return nil
		}})
	if !errors.Is(err, full) || strings.Join(ops, " ") != "blob_missing blob_put" {
		t.Fatalf("%v %v", err, ops)
	}
}

// Con el disco casi lleno no entra un `land` que meta contenido; el que solo borra pasa.
func TestLandConElDiscoLleno(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "lleno")
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag)
	t.Cleanup(func() { authz.WatchDiskFile("") })
	lands := 0
	c := landingJigd(t, func(op string, args map[string]any) (any, *Error) {
		lands++
		return map[string]any{"landed": true, "tx": 8}, nil
	})
	in := LandInput{Project: "p", Base: 7, Task: "t", Motive: "m", Agent: "ana", Files: []LandFile{{Path: "a.txt", Content: []byte("x")}}}
	var je *Error
	if _, err := c.Land(context.Background(), in); !errors.As(err, &je) || je.Code != "DiskFull" || lands != 0 {
		t.Fatalf("con contenido: %v, lands %d", err, lands)
	}
	in.Files = []LandFile{{Path: "a.txt", Delete: true}}
	if _, err := c.Land(context.Background(), in); err != nil || lands != 1 {
		t.Fatalf("solo borrar: %v, lands %d", err, lands)
	}
}
