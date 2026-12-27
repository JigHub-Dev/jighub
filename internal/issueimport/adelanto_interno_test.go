package issueimport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type hopFunc func(*http.Request) (*http.Response, error)

func (f hopFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPicturesDownloadedAheadAreTheSame(t *testing.T) {
	g := NewGitHub("", Repo{Owner: "acme", Name: "app"})
	var mu sync.Mutex
	asked := map[string]int{}
	g.Hop = hopFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		asked[r.URL.String()]++
		mu.Unlock()
		body := "datos de " + r.URL.Path
		if strings.HasSuffix(r.URL.Path, "grande.bin") {
			body = strings.Repeat("x", maxPictureDownload+10)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	const a, b, big = "https://github.com/user-attachments/files/1/a.png", "https://github.com/user-attachments/files/2/b.png",
		"https://github.com/user-attachments/files/3/grande.bin"
	texts := map[int][]ImportedText{7: {{Body: "![a](" + a + ") ![b](" + b + ")"}}, 8: {{Body: "[g](" + big + ") ![x](https://fuera.test/x.png)"}}}
	ctx := context.Background()
	g.warmPictures(ctx, texts, []int{7, 8})
	time.Sleep(100 * time.Millisecond)
	for link, size := range map[string]int{a: len("datos de /user-attachments/files/1/a.png"), b: len("datos de /user-attachments/files/2/b.png"), big: maxPictureDownload + 10} {
		var got []byte
		if err := g.picture(ctx, link, func(r io.Reader) (err error) { got, err = io.ReadAll(r); return err }); err != nil || len(got) != size {
			t.Fatalf("%s: %d bytes %v", link, len(got), err)
		}
	}
	g.stopAhead()
	// Lo que no cabe como imagen no se guarda: se vuelve a pedir, y entero.
	if asked[a] != 1 || asked[b] != 1 || asked[big] != 2 || len(asked) != 3 {
		t.Fatalf("pedidas %v", asked)
	}
}

func TestGitHubIsNotAskedFasterThanItAllows(t *testing.T) {
	g := NewGitHub("", Repo{Owner: "acme", Name: "app"})
	g.spec.perMinute = 2
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	for range 2 {
		if err := g.pace(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.pace(ctx); err == nil {
		t.Fatal("la tercera del minuto tenía que esperar")
	}
}

func TestGitHubSecondaryLimitAsksToWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "4000")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"You have exceeded a secondary rate limit. Please wait a few minutes."}`))
	}))
	defer srv.Close()
	g := NewGitHub("", Repo{Owner: "acme", Name: "app"})
	g.Base = srv.URL
	var out any
	_, err := g.get(context.Background(), srv.URL+"/repos/acme/app", &out)
	var rl *RateLimitError
	if !errors.As(err, &rl) || time.Until(rl.Reset) < 50*time.Second || time.Until(rl.Reset) > time.Minute {
		t.Fatalf("%v", err)
	}
}

func TestAFailureAheadIsAskedAgain(t *testing.T) {
	g := NewGitHub("", Repo{Owner: "acme", Name: "app"})
	var mu sync.Mutex
	asked := 0
	g.Hop = hopFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		if asked++; asked == 1 {
			return nil, errors.New("conexión cortada")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("a")), Request: r}, nil
	})
	const a = "https://github.com/user-attachments/files/1/a.png"
	ctx := context.Background()
	g.warmPictures(ctx, map[int][]ImportedText{1: {{Body: "![a](" + a + ")"}}}, []int{1})
	time.Sleep(100 * time.Millisecond)
	var got []byte
	err := g.picture(ctx, a, func(r io.Reader) (err error) { got, err = io.ReadAll(r); return err })
	g.stopAhead()
	if err != nil || string(got) != "a" || asked != 2 {
		t.Fatalf("%q %v, %d peticiones", got, err, asked)
	}
}

// Sin token, el adjunto de una versión se baja por la web, sin gastar cupo de la API.
func TestReleaseAssetsComeFromTheWebWithoutAToken(t *testing.T) {
	const web = "https://github.com/acme/app/releases/download/v1.0/app.zip"
	for name, c := range map[string]struct {
		token, link, want string
		missing           bool
	}{
		"web":               {link: web, want: "web"},
		"mayúsculas":        {link: "https://github.com/ACME/App/releases/download/v1/a.zip", want: "web"},
		"con token":         {token: "t", link: web, want: "api"},
		"otro repositorio":  {link: "https://github.com/acme/otra/releases/download/v1/a.zip", want: "api"},
		"otro sitio":        {link: "https://fuera.test/acme/app/releases/download/v1/a.zip", want: "api"},
		"sale de la ruta":   {link: "https://github.com/acme/app/releases/download/../../x", want: "api"},
		"la web no lo da":   {link: web, want: "api", missing: true},
		"sin dirección web": {want: "api"},
	} {
		g := NewGitHub(c.token, Repo{Owner: "acme", Name: "app"})
		answer := func(body string, status int) hopFunc {
			return func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			}
		}
		g.Hop, g.HTTP.Transport = answer("web", http.StatusOK), answer("api", http.StatusOK)
		if c.missing {
			g.Hop = answer("", http.StatusNotFound)
		}
		var got []byte
		err := g.ReleaseAsset(context.Background(), "7", c.link, func(r io.Reader) (err error) { got, err = io.ReadAll(r); return err })
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}
