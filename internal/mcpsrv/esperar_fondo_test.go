package mcpsrv

import (
	"context"
	"testing"
	"time"
)

const esperaID = "11111111-1111-1111-1111-111111111111"

func TestEsperarArchivosDeVersionPorMCP(t *testing.T) {
	preparing := `{"state":"published","assets":[{"name":"p-v1.zip","state":"pending"}]}`
	ready := `{"state":"published","assets":[{"name":"p-v1.zip","state":"ready"}]}`
	f, s := newWaitFake(map[string][]waitAnswer{"/releases/v1": oks(preparing, ready)})
	waitSays(t, s, waitForInput{For: "release", Tag: "v1"}, "Cumplido: los archivos de la versión están listos")
	checkNaps(t, f, 20*time.Second)
	_, s = newWaitFake(map[string][]waitAnswer{"/releases/v1": oks(`{"state":"published","assets":[{"name":"p-v1.zip","state":"failed","error":"sin sitio"}]}`)})
	waitSays(t, s, waitForInput{For: "release", Tag: "v1"}, "No se cumplirá: 1 archivos", "sin sitio")
	_, s = newWaitFake(map[string][]waitAnswer{"/releases/v1": oks(`{"state":"draft"}`)})
	waitSays(t, s, waitForInput{For: "release", Tag: "v1"}, "No se cumplirá: la versión es un borrador")
}

func TestEsperarExportacionesEImportacionesPorMCP(t *testing.T) {
	for kind, path := range map[string]string{"export": "/exports/", "issue_export": "/issue-exports/"} {
		f, s := newWaitFake(map[string][]waitAnswer{path + esperaID: oks(`{"state":"queued"}`, `{"state":"ready"}`)})
		waitSays(t, s, waitForInput{For: kind, ID: esperaID}, "Cumplido: la exportación está lista")
		checkNaps(t, f, 20*time.Second)
		_, s = newWaitFake(map[string][]waitAnswer{path + esperaID: oks(`{"state":"failed","error":"no cupo"}`)})
		waitSays(t, s, waitForInput{For: kind, ID: esperaID}, "No se cumplirá", "no cupo")
	}

	archive := "/issue-imports/" + esperaID
	_, s := newWaitFake(map[string][]waitAnswer{archive: oks(`{"state":"uploaded"}`, `{"state":"checked","issues":2}`)})
	waitSays(t, s, waitForInput{For: "issue_archive", ID: esperaID}, "Cumplido: el archivo está comprobado (2 issues")
	_, s = newWaitFake(map[string][]waitAnswer{archive: oks(`{"state":"confirmed"}`, `{"state":"done","issues":2}`)})
	waitSays(t, s, waitForInput{For: "issue_archive", ID: esperaID}, "Cumplido: la importación terminó: 2 issues")

	_, s = newWaitFake(map[string][]waitAnswer{"/issue-source-imports/latest": oks(`{"state":"running"}`, `{"state":"done","created":3}`)})
	waitSays(t, s, waitForInput{For: "issue_import"}, "Cumplido: la importación terminó: 3 issues")
	_, s = newWaitFake(map[string][]waitAnswer{"/issue-source-imports/abc": oks(`{"state":"rate_limited","message":"vuelve luego"}`)})
	waitSays(t, s, waitForInput{For: "issue_import", ID: "abc"}, "No se cumplirá: el origen cortó", "vuelve luego")

	_, s = newWaitFake(nil)
	for _, in := range []waitForInput{{For: "release"}, {For: "export"}, {For: "issue_export", ID: "x"}, {For: "issue_archive"}} {
		in.Project = "a/b"
		if _, err := s.waitFor(context.Background(), in); err == nil {
			t.Errorf("%+v: se aceptó", in)
		}
	}
}
