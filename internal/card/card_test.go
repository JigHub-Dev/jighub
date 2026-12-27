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
		Kicker: "Proyecto público", Prefix: "equipo/", Title: "jig",
		Stats: []Stat{{"20", "agentes en las últimas 24 h"}, {"5503", "cambios en el tronco"}, {"26 dic", "último cambio"}},
		Kind:  KindOK, Headline: "Todo en verde",
		Footer: "jighub.dev/equipo/jig",
	}
}

func TestRenderEsUnPNGDe1200x630(t *testing.T) {
	for _, d := range []Data{
		sample(),
		{Kind: KindRed, Title: "x", Headline: "Tronco en rojo", Kicker: "Proyecto público"},
		{Kind: KindNeutro, Title: "Persona", Headline: "96 % en verde", Description: "日本語 y ñandú con acentos áéíóú"},
		{Kind: KindOK, Prefix: strings.Repeat("organizacion-", 8), Title: strings.Repeat("nombre-muy-largo", 10), Description: strings.Repeat("palabra ", 200), Headline: strings.Repeat("Titular larguísimo ", 10), Stats: []Stat{{"123456789012", "uno"}, {"2", strings.Repeat("largo ", 40)}, {"3", "tres"}, {"999999999999", "cuatro"}, {"5", "cinco"}}},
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
	b.Headline = "En rojo"
	if a.Key() == b.Key() {
		t.Fatal("otro estado debe dar otra clave")
	}
	b = sample()
	b.Stats[0].Value = "21"
	if a.Key() == b.Key() {
		t.Fatal("otra cifra debe dar otra clave")
	}
	b = sample()
	b.Day = "2026-12-27"
	if a.Key() == b.Key() {
		t.Fatal("otro día debe dar otra dirección")
	}
}
