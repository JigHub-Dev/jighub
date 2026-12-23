package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tope"
)

func pdfFiles() map[string][]byte {
	manyOutputs := strings.TrimSuffix(strings.Repeat(`{"output_type":"stream","name":"stdout","text":"linea"},`, 103), ",")
	return map[string][]byte{
		"doc.pdf":   []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n1 0 obj << >> endobj\n%%EOF\n"),
		"falso.pdf": []byte("<script>alert(1)</script>\n"),
		"ancha.csv": []byte(strings.TrimSuffix(strings.Repeat("c,", 1000), ",") + "\n" + strings.Repeat("1\n", 120)),
		"mucho.ipynb": []byte(`{"nbformat":4,"nbformat_minor":5,"metadata":{},"cells":[{"cell_type":"code","source":"x","outputs":[` +
			manyOutputs + `]}]}`),
	}
}

// Un PDF no se abre en la página: se ofrece para descargar. Con él van los topes de la tabla y del cuaderno, la memoria que
// apartan y que lo privado no se asoma.
func TestVisorPDFTopesYPermisos(t *testing.T) {
	e := newVisoresEnv(t, pdfFiles())

	b := expect(t, e.get(t, "/equipo/jig/archivo/doc.pdf"), 200, "Descargar el PDF", `href="/equipo/jig/crudo/@1/doc.pdf?descargar=1"`)
	mustNotContain(t, "pdf", b, "<iframe", "<embed", "<object", `aria-current="page">Vista`)
	// Ni pidiéndolo se entrega como PDF ni se deja enmarcar.
	for _, u := range []string{"/equipo/jig/crudo/@1/doc.pdf", "/equipo/jig/crudo/@1/doc.pdf?marco=1"} {
		h := e.get(t, u).Header()
		if h.Get("Content-Type") == "application/pdf" || h.Get("X-Frame-Options") != "DENY" || h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
			t.Errorf("%s: %v", u, h)
		}
	}
	mustNotContain(t, "nombre .pdf sin serlo", body(e.get(t, "/equipo/jig/archivo/falso.pdf")), "Descargar el PDF", "<script>alert")

	// Topes: con 1 000 columnas caben 50 filas por página; una celda de cuaderno enseña 100 salidas y dice cuántas quedan.
	expect(t, e.get(t, "/equipo/jig/archivo/ancha.csv"), 200, "Filas 1 a 50 de 120", "Página 1 de 3")
	expect(t, e.get(t, "/equipo/jig/archivo/mucho.ipynb"), 200, "Esta celda trae 3 salidas más, que no se muestran.")

	// La tabla y el cuaderno apartan memoria antes de leer.
	other := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	_, release, err := tope.Heavy.TryReserve(other, tope.Heavy.Max())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	t.Cleanup(tope.Heavy.SetWaitForTest(20 * time.Millisecond))
	for _, f := range []string{"ancha.csv", "mucho.ipynb"} {
		if w := e.get(t, "/equipo/jig/archivo/"+f); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s sin memoria: %d %q", f, w.Code, w.Header().Get("Retry-After"))
		}
	}
	expect(t, e.get(t, "/equipo/jig/archivo/doc.pdf"), 200, "Descargar el PDF") // no aparta memoria
	release()

	// Proyecto privado: sin cuenta no hay página ni archivo.
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"/equipo/jig/archivo/doc.pdf", "/equipo/jig/crudo/@1/doc.pdf?descargar=1", "/equipo/jig/archivo/ancha.csv"} {
		if w := e.anon(t, u); w.Code != http.StatusNotFound || strings.Contains(body(w), "%PDF-") {
			t.Errorf("%s sin cuenta en privado: %d", u, w.Code)
		}
	}
}
