package comprobar

import (
	"testing"
	"time"
)

func TestRespaldos(t *testing.T) {
	hoy := time.Date(2026, 3, 2, 4, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		r      Resultado
		estado Estado
	}{
		{Respaldos(false, time.Time{}, false, false, false), Aviso},
		{Respaldos(true, time.Time{}, false, false, false), Aviso},
		{Respaldos(true, hoy, true, false, false), Aviso},
		{Respaldos(true, hoy, false, true, false), Mal},
		{Respaldos(true, hoy, false, false, true), Mal},
		{Respaldos(true, hoy, false, false, false), Bien},
	} {
		if c.r.Estado != c.estado || c.r.Estado != Bien && c.r.Remedio == "" {
			t.Errorf("%+v: quería %v con remedio", c.r, c.estado)
		}
	}
}

func TestClaveDescartadosYVersion(t *testing.T) {
	ahora := time.Now()
	if r := ClaveFirma(time.Time{}, ahora, time.Hour); r.Estado != Aviso {
		t.Errorf("sin clave: %+v", r)
	}
	if r := ClaveFirma(ahora.Add(-2*time.Hour), ahora, time.Hour); r.Estado != Aviso {
		t.Errorf("vieja: %+v", r)
	}
	if r := ClaveFirma(ahora.Add(-time.Minute), ahora, time.Hour); r.Estado != Bien {
		t.Errorf("nueva: %+v", r)
	}
	if Descartados(0).Estado != Bien || Descartados(2).Estado != Aviso {
		t.Error("descartados")
	}
	if r := Version("v1", "v2", "https://x", true); r.Estado != Aviso {
		t.Errorf("versión nueva: %+v", r)
	}
	if r := Version("v1", "", "", false); r.Estado != Bien || r.Detalle != "v1" {
		t.Errorf("versión sola: %+v", r)
	}
}
