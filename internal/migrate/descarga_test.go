package migrate

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type saying string

func (s saying) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(s))), Request: r}, nil
}

// Sin token, el adjunto de una versión se baja por su dirección web, que no gasta una petición del cupo.
func TestSinTokenElAdjuntoDeUnaVersionNoGastaCupo(t *testing.T) {
	var files ghAssets
	if err := json.Unmarshal([]byte(`[{"id":7,"name":"app.zip","size":3,"state":"uploaded","browser_download_url":"https://github.com/acme/app/releases/download/v1/app.zip"}]`), &files); err != nil {
		t.Fatal(err)
	}
	p, err := Open("github", "acme/app", "", "")
	if err != nil {
		t.Fatal(err)
	}
	g := p.(*GitHub)
	g.gh.Hop, g.gh.HTTP.Transport = saying("web"), saying("api")
	var got []byte
	err = g.FetchFile(context.Background(), files.list[0], func(r io.Reader) (err error) { got, err = io.ReadAll(r); return err })
	if err != nil || string(got) != "web" {
		t.Errorf("%q %v", got, err)
	}
}
