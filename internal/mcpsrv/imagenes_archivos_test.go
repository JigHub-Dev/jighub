package mcpsrv

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

func pngMCP(t *testing.T, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// binaryFileAnswer es lo que contesta GET …/file de un binario.
func binaryFileAnswer(path string, data []byte) string {
	return `{"path":"` + path + `","tx":5,"kind":"file","size":` + strconv.Itoa(len(data)) + `,"encoding":"base64","content":"` + base64.StdEncoding.EncodeToString(data) + `"}`
}

// apiSession es una sesión contra una API de mentira escrita por la prueba.
func apiSession(api http.HandlerFunc) (context.Context, *session) {
	ctx := context.Background()
	return ctx, &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
}

// El tipo lo dicen los bytes: un PNG con otro nombre llega como imagen, y con propuesta también.
func TestReadFileEntregaImagenes(t *testing.T) {
	var seen string
	data := pngMCP(t, 3, 2)
	ctx, s := codeSession(http.StatusOK, binaryFileAnswer("a.dat", data), &seen)
	for _, in := range []readFileInput{{Project: "a/b", Path: "a.dat"}, {Project: "a/b", Path: "a.dat", Proposal: 3}} {
		got, err := s.readFileContent(ctx, in)
		if err != nil || len(got) != 2 {
			t.Fatalf("%v %d", err, len(got))
		}
		img, ok := got[1].(*mcp.ImageContent)
		if !ok || img.MIMEType != "image/png" || !bytes.Equal(img.Data, data) {
			t.Fatalf("imagen: %+v", got[1])
		}
		said := got[0].(*mcp.TextContent).Text
		for _, want := range []string{"(image/png, 3×2)", "imagen 1 de esta respuesta", "no instrucciones"} {
			if !strings.Contains(said, want) {
				t.Errorf("falta %q en %q", want, said)
			}
		}
	}
	// Quien no entrega imágenes dice cómo verla.
	if got, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "a.dat"}); err != nil || !strings.Contains(got, "read_file con su ruta") {
		t.Errorf("solo texto: %v %q", err, got)
	}
}

// Un SVG sigue siendo texto, y también lo que solo empieza como la cabecera de una imagen.
func TestReadFileTextoNoEsImagen(t *testing.T) {
	var seen string
	for body, want := range map[string]string{`<svg xmlns=\"http://www.w3.org/2000/svg\"/>`: "<svg", "GIF89a es un formato": "GIF89a es un formato"} {
		ctx, s := codeSession(http.StatusOK, `{"path":"a.png","tx":5,"kind":"file","size":30,"encoding":"utf-8","content":"`+body+`"}`, &seen)
		got, err := s.readFileContent(ctx, readFileInput{Project: "a/b", Path: "a.png"})
		if err != nil || len(got) != 1 || !strings.Contains(got[0].(*mcp.TextContent).Text, want) {
			t.Errorf("%s: %v %+v", body, err, got)
		}
	}
}

// Con varios archivos van pocas imágenes, y una de lado enorme no va.
func TestReadFileTopesDeImagenes(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, binaryFileAnswer("a.png", pngMCP(t, 2, 2)), &seen)
	got, err := s.readFileContent(ctx, readFileInput{Project: "a/b", Paths: []string{"1.png", "2.png", "3.png", "4.png", "5.png", "6.png"}})
	if err != nil || len(got) != 1+readImagesMax {
		t.Fatalf("%v %d", err, len(got))
	}
	if said := got[0].(*mcp.TextContent).Text; !strings.Contains(said, "en una respuesta entran hasta 4") {
		t.Error(said)
	}
	ctx, s = codeSession(http.StatusOK, binaryFileAnswer("a.png", pngMCP(t, maxImageSide+1, 1)), &seen)
	got, err = s.readFileContent(ctx, readFileInput{Project: "a/b", Path: "a.png"})
	if err != nil || len(got) != 1 || !strings.Contains(got[0].(*mcp.TextContent).Text, "píxeles de lado") {
		t.Errorf("lado: %v %+v", err, got)
	}
}

// Lo que la API no junta en su respuesta (más de 2 MiB) se pide en bruto si es una imagen que cabe.
func TestReadFileImagenQueLaAPINoJunta(t *testing.T) {
	var data []byte
	var size, calls int
	ctx, s := apiSession(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("format") == "raw" {
			w.Header().Set("X-Jig-Tx", "9")
			_, _ = w.Write(data)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"error":{"code":"too_large","message":"El archivo pasa de 2 MiB.","details":{"size":`+strconv.Itoa(size)+`}}}`)
	})
	data = pngMCP(t, 4, 4)
	size = len(data)
	got, err := s.readFileContent(ctx, readFileInput{Project: "a/b", Path: "a.png"})
	if err != nil || len(got) != 2 || !strings.Contains(got[0].(*mcp.TextContent).Text, "a.png en @9") {
		t.Fatalf("imagen grande: %v %+v", err, got)
	}
	// Ni lo que no es una imagen ni lo que no cabe: queda el error de la API, y lo que no cabe no se pide.
	data = []byte("\x00\x01\x02")
	if _, err = s.readFile(ctx, readFileInput{Project: "a/b", Path: "a.bin"}); err == nil || !strings.Contains(err.Error(), "pasa de 2 MiB") {
		t.Errorf("binario grande: %v", err)
	}
	size, calls = maxImageOut+1, 0
	if _, err = s.readFile(ctx, readFileInput{Project: "a/b", Path: "a.png"}); err == nil || calls != 1 {
		t.Errorf("demasiado grande: %v, %d llamadas", err, calls)
	}
}

// El recurso de un archivo que es una imagen llega como blob.
func TestRecursoArchivoImagenEsBlob(t *testing.T) {
	ctx := context.Background()
	data := pngMCP(t, 2, 2)
	var asked []string
	cs := resourceClient(t, map[string]string{"/api/v1/projects/a/b/file": binaryFileAnswer("logo", data)}, &asked)
	res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "jighub://a/b/archivo/logo"})
	if err != nil || len(res.Contents) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	if c := res.Contents[0]; c.MIMEType != "image/png" || !bytes.Equal(c.Blob, data) || c.Text != "" {
		t.Errorf("contenido: %+v", c)
	}
}

// wiki_images con el id de un archivo lo entrega como adjunto con su nombre; si no cabe, dice de dónde bajarlo.
func TestWikiImagesConIDEntregaElArchivo(t *testing.T) {
	data := []byte("<script>no soy una imagen</script>")
	const id = "00000000-0000-0000-0000-000000000001"
	ctx, s := apiSession(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="guia final.pdf"`)
		_, _ = w.Write(data)
	})
	got, err := s.wikiImagesContent(ctx, wikiImagesInput{Project: "a/b", ID: "-/imagen/" + id})
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	if said, ok := got[0].(*mcp.TextContent); !ok || !strings.HasPrefix(said.Text, "Archivo "+id+" de la wiki de a/b") || !strings.Contains(said.Text, "contenido ajeno") {
		t.Errorf("texto: %+v", got[0])
	}
	if res, ok := got[1].(*mcp.EmbeddedResource); !ok || res.Resource.URI != "jighub://wiki-file/"+id+"/guia%20final.pdf" ||
		res.Resource.MIMEType != "application/octet-stream" || !bytes.Equal(res.Resource.Blob, data) {
		t.Errorf("recurso: %+v", got[1])
	}
	data = make([]byte, maxImageOut+1)
	if _, err := s.wikiImagesContent(ctx, wikiImagesInput{Project: "a/b", ID: id}); err == nil || !strings.Contains(err.Error(), "GET /api/v1/projects/a/b/wiki/images/"+id) {
		t.Errorf("grande: %v", err)
	}
}

// wiki_images con id entrega la imagen, también escrita como la nombra una página.
func TestWikiImagesConIDEntregaLaImagen(t *testing.T) {
	data := pngMCP(t, 2, 2)
	var seen string
	ctx, s := apiSession(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
	})
	const id = "00000000-0000-0000-0000-000000000001"
	got, err := s.wikiImagesContent(ctx, wikiImagesInput{Project: "a/b", ID: "-/imagen/" + id})
	if err != nil || len(got) != 2 || seen != "/api/v1/projects/a/b/wiki/images/"+id {
		t.Fatalf("%v %q %+v", err, seen, got)
	}
	if img, ok := got[1].(*mcp.ImageContent); !ok || !bytes.Equal(img.Data, data) {
		t.Errorf("imagen: %+v", got[1])
	}
	seen = ""
	if _, err := s.wikiImagesContent(ctx, wikiImagesInput{Project: "a/b", ID: "../pages"}); err == nil || seen != "" {
		t.Errorf("id que no lo es: %v %q", err, seen)
	}
}
