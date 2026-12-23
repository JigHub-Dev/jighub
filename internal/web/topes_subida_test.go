package web_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Los primeros pasos y la ayuda dicen el tope por subida de esta instalación; si no se sabe, no prometen ninguno.
func TestTopesDeSubidaSalenDeLaInstalacion(t *testing.T) {
	for _, c := range []struct {
		name string
		mb   int64
		want string
	}{
		{"con tope", 128, "Admite hasta 128 MB por subida, 10 MB por archivo y 10 000 confirmaciones."},
		{"sin dato", 0, "Admite hasta 10 MB por archivo y 10 000 confirmaciones."},
	} {
		t.Run(c.name, func(t *testing.T) {
			jd := jigdtest.Start(t)
			jd.Create("vacio", map[string]string{})
			pool := dbtest.Pool(t)
			ctx := context.Background()
			cfg := config.Config{Mode: config.ModeCloud, BaseURL: "http://localhost:8080", JigdPublicURL: "https://jigd.ejemplo.dev", LandMaxMB: c.mb,
				OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
			srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
			if err != nil {
				t.Fatal(err)
			}
			srv.Bootstrap(ctx)
			q := store.New(pool)
			svc, _ := auth.New(pool, q, cfg.BaseURL, false)
			e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
			e.login(t)
			// Los primeros pasos dicen los topes que anuncia el jigd de la prueba; si no los anuncia (303), los de la
			// configuración, que es lo que dice siempre la ayuda.
			l, err := jigd.New(jd.Socket).UploadLimits(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"/equipo/vacio/", "/ayuda/traer-repositorio"} {
				wants := []string{c.want}
				if path == "/equipo/vacio/" && l != nil {
					wants = []string{fmt.Sprintf("%d MB por subida", l.LandMaxBytes>>20),
						fmt.Sprintf("Los archivos de más de %d MB no entran", l.MaxFileBytes>>20)}
					if l.FilesPerProject > 0 {
						wants = append(wants, milesTope(l.FilesPerProject)+" archivos por proyecto")
					}
				}
				b := expect(t, e.get(t, path), 200, wants[0])
				for _, want := range wants[1:] {
					if !strings.Contains(b, want) {
						t.Errorf("%s: no dice %q", path, want)
					}
				}
				if path == "/equipo/vacio/" {
					for _, want := range []string{"Si la subida falla", "git fetch --unshallow", "blocked by security rules", "no es un avance directo del tronco"} {
						if !strings.Contains(b, want) {
							t.Errorf("los primeros pasos no dicen %q", want)
						}
					}
				}
				announced := path == "/equipo/vacio/" && l != nil
				if (!announced && strings.Contains(b, "256 MB")) || strings.Contains(b, "{{topes}}") {
					t.Errorf("%s: queda un tope escrito a mano o sin rellenar", path)
				}
			}
		})
	}
}

// milesTope escribe 1000000 como la pantalla: «1 000 000».
func milesTope(n int64) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%s %03d", milesTope(n/1000), n%1000)
}
