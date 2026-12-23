package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/fragmentos"
	"jighub/internal/tope"
)

// fragmentoPublico crea un fragmento público de ana y da su dirección, su clave y su cuenta.
func fragmentoPublico(t *testing.T, e *env) (href, key string, ana uuid.UUID) {
	t.Helper()
	w := e.cpost(t, "/fragmentos", url.Values{"visibilidad": {"publico"}, "nombre": {"a.txt"}, "contenido": {"actual"}})
	href = w.Header().Get("Location")
	key = strings.TrimPrefix(href, "/fragmentos/")
	if err := e.pool(t).QueryRow(context.Background(), `SELECT owner_id FROM snippets WHERE key = $1`, key).Scan(&ana); err != nil {
		t.Fatalf("crear: %d %q: %v", w.Code, href, err)
	}
	return href, key, ana
}

// muchosComentarios mete n comentarios de 40 KiB, marcados <marca-N> en orden.
func muchosComentarios(t *testing.T, e *env, key string, author uuid.UUID, n int) {
	t.Helper()
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO snippet_comments (snippet_id, author_id, author_name, body, created_at)
		SELECT s.id, $2, 'ana', 'marca-' || g || '. ' || repeat('palabra ', 5100), now() + g * interval '1 millisecond'
		FROM snippets s, generate_series(1, $3) g WHERE s.key = $1`, key, author, n); err != nil {
		t.Fatal(err)
	}
}

func TestFragmentoConMuchosComentariosNoLosCargaTodosNiSinMemoria(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	href, key, ana := fragmentoPublico(t, e)
	muchosComentarios(t, e, key, ana, 180) // 7 MiB

	page := body(anon.get(t, href))
	if len(page) > 4<<20 {
		t.Errorf("la página sin sesión pinta %d bytes: todos los comentarios de una vez", len(page))
	}
	if !strings.Contains(page, "marca-1. ") || strings.Contains(page, "marca-180. ") {
		t.Error("la primera página lleva los primeros comentarios, no el último")
	}
	// Se llega al último siguiendo el enlace.
	next := regexp.MustCompile(`href="(` + regexp.QuoteMeta(href) + `\?pc=\d+)#comentarios"[^>]*>Comentarios siguientes`)
	for range 10 {
		m := next.FindStringSubmatch(page)
		if m == nil {
			break
		}
		page = body(anon.get(t, m[1]))
	}
	if !strings.Contains(page, "marca-180. ") {
		t.Error("el último comentario no se alcanza por las páginas")
	}

	// La API tampoco trae más de su página, y el cursor sigue hasta el final.
	seen, cursor := 0, ""
	for range 20 {
		w := e.get(t, "/api/v1/fragments/"+key+"/comments?limit=50&cursor="+url.QueryEscape(cursor))
		var got struct {
			Data []struct {
				Body string `json:"body"`
			} `json:"data"`
			Next *string `json:"next_cursor"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%d %.200s", w.Code, body(w))
		}
		for _, c := range got.Data {
			seen++
			if !strings.HasPrefix(c.Body, "marca-") {
				t.Fatalf("comentario %d sin texto", seen)
			}
		}
		if got.Next == nil {
			break
		}
		cursor = *got.Next
	}
	if seen != 180 {
		t.Errorf("por la API llegan %d de 180", seen)
	}

	// Sin memoria libre no se pinta: se contesta 503, como las demás lecturas caras.
	llenarMemoria(t)
	// La memoria sigue llena hasta el final: hacer cola los 2 s de producción no cambia la respuesta.
	t.Cleanup(tope.Heavy.SetWaitForTest(20 * time.Millisecond))
	for _, path := range []string{href, href + "/comparar", href + "/archivo/a.txt"} {
		if w := anon.get(t, path); w.Code != 503 {
			t.Errorf("%s sin memoria: %d", path, w.Code)
		}
	}
}

func TestDescargarDatosNoJuntaEnMemoriaTodaLaHistoriaDeLosFragmentos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	_, key, ana := fragmentoPublico(t, e)
	// 30 versiones de 1 MiB y 600 comentarios de 40 KiB: más de 50 MiB de una sola cuenta.
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO snippet_versions (snippet_id, rev, files, bytes, by_name, created_at)
		SELECT s.id, g, jsonb_build_array(jsonb_build_object('name', 'a.txt', 'content', repeat('x', 1048576))), 1048576, 'ana', now() + g * interval '1 second'
		FROM snippets s, generate_series(2, 31) g WHERE s.key = $1`, key); err != nil {
		t.Fatal(err)
	}
	muchosComentarios(t, e, key, ana, 600)

	raw, err := fragmentos.Export(ctx, e.pool(t), ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 20<<20 {
		t.Errorf("la sección de fragmentos junta %d MiB", len(raw)>>20)
	}
	var list []struct {
		Versions []struct {
			Version int               `json:"version"`
			Files   []json.RawMessage `json:"archivos"`
			Omitted string            `json:"contenido_omitido"`
		} `json:"versiones"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].Versions) != 31 {
		t.Fatalf("todas las versiones se nombran: %d fragmentos", len(list))
	}
	for _, v := range list[0].Versions {
		if v.Version == 1 && (len(v.Files) != 1 || !strings.Contains(string(v.Files[0]), "actual")) {
			t.Error("la versión de ahora va entera")
		}
		if len(v.Files) == 0 && v.Omitted == "" {
			t.Errorf("la versión %d no dice dónde está su contenido", v.Version)
		}
	}

	raw, err = fragmentos.ExportComments(ctx, e.pool(t), []uuid.UUID{ana})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 20<<20 {
		t.Errorf("los comentarios en fragmentos juntan %d MiB", len(raw)>>20)
	}
	var comments []map[string]any
	if err := json.Unmarshal(raw, &comments); err != nil || len(comments) != 600 {
		t.Errorf("todos los comentarios se nombran: %d (%v)", len(comments), err)
	}
}
