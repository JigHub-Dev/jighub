package issueimport_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/issueimport"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// keptFiles guarda lo que se copia, por nombre.
type keptFiles map[string]string

func (k keptFiles) sink() issueimport.Sink {
	return issueimport.Sink{
		Picture: func(_ context.Context, data []byte) (string, error) {
			if !strings.HasPrefix(string(data), "\x89PNG") {
				return "", issueimport.ErrPicture
			}
			return "-/imagen/i", nil
		},
		File: func(_ context.Context, name string, data []byte) (string, error) {
			k[name] = string(data)
			return "-/archivo/" + name, nil
		},
		Room: 10,
	}
}

// Los adjuntos que no son imágenes se copian, por cualquiera de las formas en que un texto los enlaza. Lo que no es del
// proyecto de origen no se pide nunca, y el token no sale del servidor de origen.
func TestCopyAssetsOnlyAsksTheOriginProject(t *testing.T) {
	evil := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("se pidió a otra máquina: %s", r.URL)
	}))
	t.Cleanup(evil.Close)
	got := &seen{}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.note(r)
		switch {
		case strings.HasSuffix(r.URL.Path, "/informe.pdf"):
			_, _ = io.WriteString(w, "%PDF-1.4 datos")
		case strings.HasSuffix(r.URL.Path, "/registro.log"):
			_, _ = io.WriteString(w, "linea")
		case strings.HasSuffix(r.URL.Path, "/dibujo.svg"):
			_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
		case strings.HasSuffix(r.URL.Path, "/entrada.zip"):
			_, _ = io.WriteString(w, "<!DOCTYPE html><html><body>Inicia sesión</body></html>")
		case strings.HasSuffix(r.URL.Path, "/enorme.bin"):
			_, _ = w.Write(make([]byte, 25<<20+1))
		case strings.HasSuffix(r.URL.Path, "/fuera.bin"):
			http.Redirect(w, r, evil.URL+"/robo", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(origin.Close)
	p, err := issueimport.ParseGitLab(origin.URL, "grupo/proyecto")
	if err != nil {
		t.Fatal(err)
	}
	up := func(name string) string { return origin.URL + "/grupo/proyecto/uploads/" + assetSecret + "/" + name }
	foreign := []string{
		evil.URL + "/grupo/proyecto/uploads/" + assetSecret + "/a.pdf",
		origin.URL + "/otro/proyecto/uploads/" + assetSecret + "/a.pdf",
		"http://169.254.169.254/latest/meta-data/",
	}
	body := "Mira [informe.pdf](" + up("informe.pdf") + ") y el registro " + up("registro.log") + ".\n" +
		"![dibujo](" + up("dibujo.svg") + ")\n[entrada](" + up("entrada.zip") + ")\n[enorme](" + up("enorme.bin") + ")\n" +
		"[fuera](" + up("fuera.bin") + ")\n" + strings.Join(foreign, " ") + "\n`" + up("informe.pdf") + "`"
	kept := keptFiles{}
	var tally issueimport.Tally
	out, res := issueimport.CopyAssets(context.Background(), issueimport.NewGitLab(assetToken, p), &tally, kept.sink(), body)
	if res.Files != 3 || res.Pictures != 0 {
		t.Fatalf("copiados %d archivos y %d imágenes: %v", res.Files, res.Pictures, res.Left)
	}
	for _, want := range []string{
		"[informe.pdf](-/archivo/informe.pdf)", "[registro.log](-/archivo/registro.log).",
		"\n[dibujo](-/archivo/dibujo.svg)\n", // un SVG no es una imagen: queda como descarga
		"[entrada](" + up("entrada.zip") + ")", "[enorme](" + up("enorme.bin") + ")", "[fuera](" + up("fuera.bin") + ")",
		foreign[0], foreign[1], foreign[2], "`" + up("informe.pdf") + "`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	why := map[string]string{}
	for _, l := range res.Left {
		why[l.Link] = l.Why
	}
	if len(why) != 3 || !strings.Contains(why[up("entrada.zip")], "página") || !strings.Contains(why[up("enorme.bin")], "tope") || why[up("fuera.bin")] == "" {
		t.Errorf("lo que no entró: %v", why)
	}
	for _, uri := range got.uris {
		if !strings.HasPrefix(uri, "/api/v4/projects/grupo%2Fproyecto/uploads/") {
			t.Errorf("fuera de los adjuntos del proyecto: %s", uri)
		}
	}
}

// Los archivos de GitHub se piden a su web sin ninguna credencial, y un parecido de su dirección no se pide.
func TestCopyAssetsGitHubFilesWithoutToken(t *testing.T) {
	g := issueimport.NewGitHub(assetToken, issueimport.Repo{Owner: "acme", Name: "app"})
	var asked []string
	g.Hop = roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("credencial hacia %s", r.URL.Host)
		}
		status := http.StatusOK
		if strings.Contains(r.URL.Path, "privado") {
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("zip")), Request: r}, nil
	})
	const file = "https://github.com/user-attachments/files/123/registros.zip"
	const private = "https://github.com/acme/app/files/9/privado.zip"
	body := "[registros.zip](" + file + ")\n[privado.zip](" + private + ")\n" +
		"[a](https://github.com.fuera.test/user-attachments/files/1/a.zip) [b](https://github.com/acme/app/raw/main/a.zip) " +
		"[c](http://github.com/user-attachments/files/1/a.zip)"
	kept := keptFiles{}
	var tally issueimport.Tally
	out, res := issueimport.CopyAssets(context.Background(), g, &tally, kept.sink(), body)
	if res.Files != 1 || !strings.HasPrefix(out, "[registros.zip](-/archivo/registros.zip)\n[privado.zip]("+private+")") {
		t.Fatalf("copiados %d: %s", res.Files, out)
	}
	if len(res.Left) != 1 || !strings.Contains(res.Left[0].Why, "privado") {
		t.Errorf("el porqué: %v", res.Left)
	}
	if strings.Join(asked, " ") != file+" "+private {
		t.Errorf("peticiones: %v", asked)
	}
}

// Una <img> de una imagen que no cabe como tal no queda rota: se guarda como archivo y en su sitio va el enlace.
func TestCopyAssetsBigPictureInTagBecomesALink(t *testing.T) {
	g := issueimport.NewGitHub(assetToken, issueimport.Repo{Owner: "acme", Name: "app"})
	g.Hop = roundTrip(func(r *http.Request) (*http.Response, error) {
		body := "GIF89a" + strings.Repeat("x", 5<<20)
		if strings.HasSuffix(r.URL.Path, "nada.gif") {
			body = "esto no es una imagen"
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	const big = "https://github.com/user-attachments/files/1/demo.gif"
	const not = "https://github.com/user-attachments/files/2/nada.gif"
	kept := keptFiles{}
	sink := kept.sink()
	sink.Picture = func(context.Context, []byte) (string, error) { return "", issueimport.ErrPicture }
	var tally issueimport.Tally
	out, res := issueimport.CopyAssets(context.Background(), g, &tally, sink,
		"antes <img width=\"600\" src=\""+big+"\" alt=\"demo\"> y <img src=\""+not+"\"> fin")
	if want := "antes [demo.gif](-/archivo/demo.gif) y <img src=\"" + not + "\"> fin"; out != want {
		t.Fatalf("texto = %q", out)
	}
	if res.Files != 1 || len(res.Left) != 1 || len(kept["demo.gif"]) != 6+5<<20 {
		t.Errorf("archivos %d, sin copiar %v", res.Files, res.Left)
	}
	// Dentro de un bloque de HTML el enlace se vería como texto: la etiqueta se queda.
	block := "<p align=\"center\">\n<img src=\"" + big + "\">\n</p>"
	if out, res := issueimport.CopyAssets(context.Background(), g, &tally, sink, block); out != block || res.Files != 0 {
		t.Errorf("texto = %q, archivos %d", out, res.Files)
	}
}
