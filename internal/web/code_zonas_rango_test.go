package web

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vcodigo"
)

// rangoServer es un Server con un jigd de juguete: el rango tiene n archivos (f0..), y handler contesta antes que él lo que
// quiera cambiar (nil, nil: sigue el de por defecto). Las rutas bajo pagos/ caen en una zona.
func rangoServer(t *testing.T, files []map[string]any, handler func(op string, args map[string]any) (any, *jigd.Error)) *Server {
	t.Helper()
	dir, err := os.MkdirTemp("", "jz")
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
	answer := func(op string, args map[string]any) (any, *jigd.Error) {
		if handler != nil {
			if res, e := handler(op, args); res != nil || e != nil {
				return res, e
			}
		}
		switch op {
		case "approval_policy":
			return map[string]any{"enabled": true, "zones": []any{map[string]any{"name": "pagos", "paths": []string{"pagos/**"}}}}, nil
		case "diff":
			return map[string]any{"files": files, "matching": len(files)}, nil
		case "zone_for":
			path, _ := args["path"].(string)
			if strings.HasPrefix(path, "pagos/") {
				return map[string]any{"zones": []any{map[string]any{"zone": "pagos", "rule": []string{"pagos/**"}}}, "held": true}, nil
			}
			return map[string]any{"zones": []any{}, "held": false}, nil
		}
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				var req struct {
					ID   string
					Op   string
					Args map[string]any
				}
				_ = json.Unmarshal(line, &req)
				res, e := answer(req.Op, req.Args)
				resp := map[string]any{"id": req.ID, "ok": e == nil, "result": res}
				if e != nil {
					resp["error"] = map[string]any{"code": e.Code, "message": e.Message}
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return &Server{jd: jigd.New(sock), cache: newCache(100)}
}

func rangoArchivos(n int) []map[string]any {
	files := make([]map[string]any, n)
	for i := range files {
		files[i] = map[string]any{"path": "src/f" + strconv.Itoa(i), "op": "modify"}
	}
	return files
}

func franja(t *testing.T, z vcodigo.RangeZones) string {
	t.Helper()
	var b bytes.Buffer
	if err := vcodigo.ZonaFranja(z).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// La zona está en el archivo 200 (la página solo miraba los primeros 60) y en el origen de un renombre: salen las dos.
func TestZonasDelRangoMiranTodosLosArchivos(t *testing.T) {
	files := rangoArchivos(300)
	files[199]["path"] = "pagos/cobro.go"
	files[250] = map[string]any{"path": "src/fuera.go", "from": "pagos/antes.go", "op": "rename"}
	s := rangoServer(t, files, nil)
	st, err := s.compareStat(context.Background(), store.Project{JigdProject: "p"}, 1, 2, "", true)
	if err != nil {
		t.Fatal(err)
	}
	z := st.Zones
	if len(z.Groups) != 1 || z.Groups[0].Files != 2 || z.Unchecked != 0 || z.Note != "" || st.Matching != 300 {
		t.Fatalf("%+v matching=%d", z, st.Matching)
	}
	if html := franja(t, z); !strings.Contains(html, "Toca 1 zona protegida") || strings.Contains(html, "sin mirar") {
		t.Error(html)
	}
}

// Con zonas se pide la lista entera; sin ellas, solo la cabecera, y el total sigue siendo el de todo el rango.
func TestZonasDelRangoPidenLaListaEnteraSoloSiHacenFalta(t *testing.T) {
	for _, zonas := range []bool{true, false} {
		s := rangoServer(t, nil, func(op string, args map[string]any) (any, *jigd.Error) {
			if op != "diff" {
				return nil, nil
			}
			limit, conTope := args["limit"]
			if conTope == zonas || conTope && limit != float64(maxZoneChecks+1) {
				t.Errorf("zonas=%v: %v", zonas, args)
			}
			if conTope {
				return map[string]any{"files": rangoArchivos(maxZoneChecks + 1), "matching": 500, "files_total": 500}, nil
			}
			return map[string]any{"files": rangoArchivos(500), "matching": 500}, nil
		})
		st, err := s.compareStat(context.Background(), store.Project{JigdProject: "p"}, 1, 2, "", zonas)
		if err != nil || st.Matching != 500 || st.Zones.Unchecked != 0 {
			t.Errorf("zonas=%v: %v matching=%d %+v", zonas, err, st.Matching, st.Zones)
		}
	}
}

// Si jig recorta la lista de `stat`, el resto llega por páginas (`all`); si tampoco, se dice cuántos quedaron.
func TestZonasDelRangoConListaRecortada(t *testing.T) {
	files := rangoArchivos(100)
	files[90]["path"] = "pagos/cobro.go"
	for _, hayPaginas := range []bool{true, false} {
		s := rangoServer(t, files, func(op string, args map[string]any) (any, *jigd.Error) {
			if op != "diff" {
				return nil, nil
			}
			if args["all"] != true {
				return map[string]any{"files": files[:61], "matching": 100}, nil
			}
			if !hayPaginas {
				return nil, &jigd.Error{Code: "Internal", Message: "no"}
			}
			return map[string]any{"files": files, "matching": 100}, nil
		})
		st, err := s.compareStat(context.Background(), store.Project{JigdProject: "p"}, 1, 2, "", true)
		if err != nil {
			t.Fatal(err)
		}
		z := st.Zones
		if hayPaginas && (len(z.Groups) != 1 || z.Unchecked != 0) {
			t.Errorf("con páginas: %+v", z)
		}
		if !hayPaginas && (z.Unchecked != 39 || !strings.Contains(franja(t, z), "39 de 100 archivos quedaron sin mirar")) {
			t.Errorf("sin páginas: %+v", z)
		}
	}
}

// Sin puesto libre, un rango de más de 61 archivos no pregunta por zona y la página lo dice; hasta 61 no necesita puesto.
func TestZonasDelRangoSinPuesto(t *testing.T) {
	for range cap(zoneScanMidSlots) {
		zoneScanMidSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(zoneScanMidSlots) {
			<-zoneScanMidSlots
		}
	})
	for _, n := range []int{zoneScanFree, zoneScanFree + 1} {
		var asked atomic.Int64
		s := rangoServer(t, rangoArchivos(n), func(op string, _ map[string]any) (any, *jigd.Error) {
			if op == "zone_for" {
				asked.Add(1)
			}
			return nil, nil
		})
		st, err := s.compareStat(context.Background(), store.Project{JigdProject: "p"}, 1, 2, "", true)
		if err != nil {
			t.Fatal(err)
		}
		if n <= zoneScanFree {
			if asked.Load() != int64(n) || st.Zones.Unchecked != 0 {
				t.Errorf("%d archivos: %d preguntas, %+v", n, asked.Load(), st.Zones)
			}
		} else if asked.Load() != 0 || st.Zones.Unchecked != n || st.Lasts() != zoneScanRetry || !strings.Contains(franja(t, st.Zones), "sin mirar") {
			t.Errorf("%d archivos sin puesto: %d preguntas, %+v", n, asked.Load(), st.Zones)
		}
	}
}

// Lo que jig no contesta queda contado y dicho, y el resultado se guarda poco.
func TestZonasDelRangoSinRespuesta(t *testing.T) {
	s := rangoServer(t, rangoArchivos(100), func(op string, args map[string]any) (any, *jigd.Error) {
		if op == "zone_for" && args["path"] == "src/f70" {
			return nil, &jigd.Error{Code: "Internal", Message: "no"}
		}
		return nil, nil
	})
	st, err := s.compareStat(context.Background(), store.Project{JigdProject: "p"}, 1, 2, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if st.Zones.Unchecked != 1 || st.Lasts() != zoneScanRetry || !strings.Contains(franja(t, st.Zones), "1 de 100 archivos quedó sin mirar") {
		t.Errorf("%+v", st.Zones)
	}
}

// Sin poder leer la política, o en otro tronco, no se calla: se dice que no se miró.
func TestPlanDeZonasDelRango(t *testing.T) {
	p := store.Project{JigdProject: "p"}
	s := rangoServer(t, nil, nil)
	if key, note := s.rangeZonePlan(context.Background(), p); key == "" || note != "" {
		t.Errorf("principal con zonas: %q %q", key, note)
	}
	if key, note := s.rangeZonePlan(jigd.WithTrunk(context.Background(), "v1"), p); key != "" || note == "" {
		t.Errorf("otro tronco: %q %q", key, note)
	}
	s = rangoServer(t, nil, func(op string, _ map[string]any) (any, *jigd.Error) {
		return nil, &jigd.Error{Code: "Internal", Message: "no"}
	})
	if key, note := s.rangeZonePlan(context.Background(), p); key != "" || note == "" {
		t.Errorf("política ilegible: %q %q", key, note)
	}
	if html := franja(t, vcodigo.RangeZones{Pending: true}); !strings.Contains(html, "Todavía se están mirando") {
		t.Error(html)
	}
}
