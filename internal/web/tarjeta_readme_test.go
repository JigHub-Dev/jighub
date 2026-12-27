package web_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"jighub/internal/jigd"
)

// Sin imagen subida, al compartir sale la portada del README sin que el dueño haga nada: con la dirección de su huella, su
// texto alternativo y el color de sus bordes alrededor. El dueño puede volver a la de datos, y una subida manda.
func TestTarjetaPortadaDelReadme(t *testing.T) {
	e, jig, _ := seoEnv(t)
	setVis(t, e, jig, "public")
	navy := color.RGBA{R: 10, G: 20, B: 60, A: 255}
	img := image.NewRGBA(image.Rect(0, 0, 1200, 480))
	draw.Draw(img, img.Bounds(), image.NewUniform(navy), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	files := map[string][3]string{
		"README.md":   {"# jig\n\n![El roble](portada.png)\n\nControl de versiones.\n", "utf8", "content"},
		"portada.png": {base64.StdEncoding.EncodeToString(b.Bytes()), "base64", "content_base64"},
	}
	size := map[string]int{"README.md": len(files["README.md"][0]), "portada.png": b.Len()}
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		path, _ := args["path"].(string)
		switch op {
		case "cat":
			f, ok := files[path]
			if !ok {
				return nil, nil, false
			}
			return map[string]any{"tx": 3, "path": path, "kind": "file", "size": size[path], "hash": "h-" + path, "mode": "0644",
				f[2]: f[0], "encoding": f[1], "offset": 0, "length": size[path], "eof": true}, nil, true
		case "tree":
			if path != "" {
				return nil, nil, false
			}
			var list []any
			for name := range files {
				list = append(list, map[string]any{"name": name, "path": name, "kind": "file", "size": size[name], "mode": "0644", "hash": "h-" + name, "last_tx": 3, "files": 1})
			}
			return map[string]any{"project": "jig", "tx": 3, "path": "", "entries": list}, nil, true
		}
		return nil, nil, false
	}
	anon := &env{h: e.h, q: e.q}
	og := regexp.MustCompile(`property="og:image" content="http://localhost:8080(/equipo/jig/tarjeta\.png\?v=[0-9a-f]{24})"`)
	share := func() (string, string, color.Color) {
		t.Helper()
		e.srv.ClearCacheForTest()
		page := expect(t, anon.get(t, "/equipo/jig/"), http.StatusOK)
		m := og.FindStringSubmatch(page)
		if m == nil {
			t.Fatal("sin og:image con versión")
		}
		w := anon.get(t, m[1])
		out, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
		if w.Code != http.StatusOK || err != nil {
			t.Fatalf("tarjeta: %d %v", w.Code, err)
		}
		return m[1], page, color.RGBAModel.Convert(out.At(600, 5))
	}

	cover, page, edge := share()
	if edge != color.Color(navy) {
		t.Errorf("sobre la portada va el color de su borde: %v", edge)
	}
	if !regexp.MustCompile(`property="og:image:alt" content="El roble"`).MatchString(page) {
		t.Error("el texto alternativo es el de la imagen del README")
	}

	e.login(t)
	const settings, choose = "/equipo/jig/ajustes/presentacion", "/equipo/jig/ajustes/portada/tarjeta"
	expect(t, e.get(t, settings), http.StatusOK, "La portada de tu README.", "Usar nombre y datos")
	expect(t, e.follow(t, e.post(t, choose, url.Values{"tarjeta": {"datos"}}, nil), settings), http.StatusOK, "Usar la portada de mi README")
	data, _, edge := share()
	if data == cover || edge == color.Color(navy) {
		t.Errorf("con «nombre y datos» sale la de datos: %s %v", data, edge)
	}
	e.post(t, choose, url.Values{"tarjeta": {"readme"}}, nil)
	if again, _, _ := share(); again != cover {
		t.Errorf("la misma portada, la misma dirección: %s y %s", again, cover)
	}

	e.sql(t, `INSERT INTO project_covers (project_id, mime, data, version) VALUES ($1, 'image/png', $2, '0123456789abcdef')`, jig.ID, pngBytes(t, color.White))
	if uploaded, _, _ := share(); uploaded == cover {
		t.Error("la imagen subida manda, con su propia versión")
	}
	if _, err := e.pool(t).Exec(context.Background(), `DELETE FROM project_covers`); err != nil {
		t.Fatal(err)
	}
	setVis(t, e, jig, "private")
	e.srv.ClearCacheForTest()
	if w := anon.get(t, cover); w.Code != http.StatusNotFound {
		t.Errorf("de un privado no sale nada: %d", w.Code)
	}
}

func pngBytes(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 800, 420))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
