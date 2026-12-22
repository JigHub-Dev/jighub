package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"jighub/internal/config"
)

// conTope es una subida directa de size bytes con 2 MB de tope por dueño y used ya ocupados.
func conTope(t *testing.T, used int64) *subEnv {
	t.Helper()
	e := newSubEnv(t, func(c *config.Config) { c.OwnerStorageMB = 2 })
	e.toy.used = used
	return e
}

func subirPeso(t *testing.T, e *subEnv, name string, size int64) *httptest.ResponseRecorder {
	t.Helper()
	return e.upload(t, subForm("sube "+name), nil, subFile{name, strings.Repeat("x", int(size))})
}

// D94: entra lo que ocupa el 90 % del hueco libre; el 101 % no.
func TestSubirCasiTodoElHuecoLibre(t *testing.T) {
	const used, free = 512 << 10, 2<<20 - 512<<10
	e := conTope(t, used)
	e.toy.grows = free * 101 / 100
	if w := subirPeso(t, e, "grande.txt", e.toy.grows); w.Code != http.StatusPaymentRequired || e.toy.lands() != 0 {
		t.Fatalf("101 %%: %d, lands %d", w.Code, e.toy.lands())
	}
	e.toy.grows = free * 90 / 100
	if w := subirPeso(t, e, "cabe.txt", e.toy.grows); w.Code != http.StatusSeeOther || e.toy.lands() != 1 {
		t.Fatalf("90 %%: %d, lands %d, tope %d %.600s", w.Code, e.toy.lands(), e.toy.quota, body(w))
	}
	e.noLeftovers(t)
}

// Dos subidas a la vez que juntas no caben: entra una sola. Son de dos personas: la web ya admite una sola a la vez por persona.
func TestDosSubidasALaVezSoloEntraUna(t *testing.T) {
	const size = 1200 << 10
	e := conTope(t, 0)
	e.toy.grows = size
	e.addUser(t, "beto", "owner", false)
	beto := e.loginAs(t, "beto")
	hdrs := []map[string]string{nil, {"Cookie": beto.Name + "=" + beto.Value}}
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, name := range []string{"una.txt", "otra.txt"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.upload(t, subForm("sube "+name), hdrs[i], subFile{name, strings.Repeat("x", size)}).Code
		}()
	}
	wg.Wait()
	if e.toy.lands() != 1 || codes[0]+codes[1] != http.StatusSeeOther+http.StatusPaymentRequired {
		t.Fatalf("respuestas %v, lands %d", codes, e.toy.lands())
	}
}
