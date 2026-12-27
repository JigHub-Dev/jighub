package quota_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/quota"
)

// El rechazo por falta de espacio dice qué ocupa, de mayor a menor y con la copia de git aparte, y cómo bajar cada cosa.
func TestElRechazoDeEspacioDiceQueOcupaYComoBajarlo(t *testing.T) {
	full := &quota.Exceeded{Resource: quota.StorageMB, Limit: 1024, Used: 1700, Add: 1, Uses: []quota.Use{
		{Class: quota.Code, Bytes: 500 << 20}, {Class: quota.GitCopy, Bytes: 1200 << 20}, {Class: quota.Files, Bytes: 0},
	}}
	es := full.Error()
	for _, want := range []string{"No queda espacio", "copia para git clone 1,2 GB (solo se va al borrar el proyecto)",
		"código e historial 500 MB (solo baja al borrar el proyecto", "leyendo, clonando, descargando y borrando", "Ajustes → Tu trabajo → Espacio"} {
		if !strings.Contains(es, want) {
			t.Errorf("falta %q: %s", want, es)
		}
	}
	if strings.Index(es, "copia para git clone 1,2") > strings.Index(es, "código e historial 500") {
		t.Errorf("no va de mayor a menor: %s", es)
	}
	if strings.Contains(es, "adjuntos de versiones y paquetes") {
		t.Errorf("nombra una clase vacía: %s", es)
	}
	en := full.Mensaje(idioma.Con(context.Background(), string(idioma.EN)))
	if !strings.Contains(en, "copy for git clone 1.2 GB (only goes away by deleting the project)") {
		t.Errorf("en inglés: %s", en)
	}
}
