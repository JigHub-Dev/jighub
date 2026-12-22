package card

import (
	"bytes"
	"image/png"
	"os"
	"strings"
	"testing"
)

func sample() Data {
	return Data{
		Kicker: "Proyecto público", Prefix: "equipo /", Title: "jig",
		Description: "Control de versiones para enjambres de agentes de IA: tronco lineal, probar después de unir, culpable y reversión.",
		Topics:      []string{"agentes", "jig", "control-de-versiones"},
		Kind:        KindOK, Headline: "Tronco en verde hace 3 h",
		Facts:  []string{"2 agentes trabajando", "14 lands siguen"},
		Footer: "jighub.dev/equipo/jig",
	}
}

func TestRenderEsUnPNGDe1200x630(t *testing.T) {
	for _, d := range []Data{
		sample(),
		{Kind: KindRed, Title: "x", Headline: "Tronco en rojo", Kicker: "Proyecto público"},
		{Kind: KindNeutro, Title: "Persona", Headline: "Sin pruebas todavía", Description: "日本語 y ñandú con acentos áéíóú"},
		{Kind: KindOK, Prefix: strings.Repeat("organizacion-", 8), Title: strings.Repeat("nombre-muy-largo", 10), Description: strings.Repeat("palabra ", 200), Topics: strings.Fields("a b c d e f g h i j k l"), Headline: strings.Repeat("Titular larguísimo ", 10), Facts: []string{"uno", "dos"}},
	} {
		b, err := Render(d)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("no es un PNG: %v", err)
		}
		if got := img.Bounds(); got.Dx() != W || got.Dy() != H || W != 1200 || H != 630 {
			t.Errorf("tamaño %v", got)
		}
		if len(b) > 200<<10 {
			t.Errorf("la tarjeta pesa %d bytes", len(b))
		}
		if out := os.Getenv("CARD_OUT"); out != "" {
			_ = os.WriteFile(out+"/"+d.Kind+"-"+d.Title[:1]+".png", b, 0o644)
		}
	}
}

func TestKeyDependeDeLoQueSeDibuja(t *testing.T) {
	a, b := sample(), sample()
	if a.Key() != b.Key() {
		t.Fatal("la misma tarjeta debe dar la misma clave")
	}
	b.Headline = "Tronco en verde hace 4 h"
	if a.Key() == b.Key() {
		t.Fatal("otro estado debe dar otra clave")
	}
	b = sample()
	b.Topics = []string{"agentes", "jig"}
	if a.Key() == b.Key() {
		t.Fatal("otros temas deben dar otra clave")
	}
	b = sample()
	b.Facts = append(b.Facts, "extra")
	b.Topics = nil
	c := sample()
	c.Topics = []string{"|", "extra"}
	if b.Key() == c.Key() {
		t.Fatal("la frontera entre temas y datos no debe confundirse")
	}
}
