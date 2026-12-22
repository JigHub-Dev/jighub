package issues_test

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
)

// El catálogo lo dispara cualquiera: con 20.000 plantillas se leen 50, config.yml cuenta, y 100 peticiones a la vez cuestan
// una sola lectura.
func TestTemplateCatalogIsBounded(t *testing.T) {
	jd := jigdtest.Start(t)
	const dir = ".jighub/ISSUE_TEMPLATE/"
	many := map[string]string{dir + "config.yml": "blank_issues_enabled: false\n"}
	for i := range 20000 {
		many[fmt.Sprintf(dir+"a%05d.md", i)] = strings.Repeat("a", 4<<10)
	}
	jd.Import("muchas", many)
	big := map[string]string{}
	for i := range 40 {
		big[fmt.Sprintf(dir+"g%02d.md", i)] = strings.Repeat("g", 60<<10)
	}
	jd.Import("grandes", big)
	client := jigd.New(jd.Socket)

	var before, after, held runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	cats := make([]issues.Catalog, 100)
	var wg sync.WaitGroup
	for i := range cats {
		wg.Go(func() {
			var err error
			if cats[i], err = issues.LoadCatalog(context.Background(), client, store.Project{JigdProject: "muchas"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	runtime.ReadMemStats(&after)
	runtime.GC()
	runtime.ReadMemStats(&held)
	asked := int64(after.TotalAlloc-before.TotalAlloc) >> 20
	stays := (int64(held.HeapAlloc) - int64(before.HeapAlloc)) >> 20
	t.Logf("100 peticiones sobre 20.000 plantillas: %d MiB pedidos, %d MiB que se quedan", asked, stays)
	if asked > 128 || stays > 8 {
		t.Errorf("memoria: %d MiB pedidos, %d MiB retenidos", asked, stays)
	}
	for _, cat := range cats {
		if cat.BlankEnabled || len(cat.Templates) != 49 || len(cat.Warnings) != 1 || cat.Templates[0].Slug != "a00000" {
			t.Fatalf("blanco %v, %d plantillas, avisos %v", cat.BlankEnabled, len(cat.Templates), cat.Warnings)
		}
	}

	cat, err := issues.LoadCatalog(context.Background(), client, store.Project{JigdProject: "grandes"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Templates) != 17 || len(cat.Warnings) != 1 {
		t.Errorf("por bytes: %d plantillas, avisos %v", len(cat.Templates), cat.Warnings)
	}
}
