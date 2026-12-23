package mcpsrv

// Cómo se llamaba antes un archivo: GET …/former-names.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type formerNamesInput struct {
	textInput
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"ruta de un archivo de principal"`
	Ref     uint64 `json:"ref,omitempty" jsonschema:"N del cambio @N desde el que se mira hacia atrás; sin él, la punta"`
}

func registerFormerNames(srv *mcp.Server, s *session) {
	add(srv, "former_names", "Cómo se llamaba antes un archivo", "Los renombres que llevaron a una ruta, con el @N de cada uno. Úsalo cuando la historia de un archivo empieza antes de lo que esperabas.", true, s.formerNames)
}

func (s *session) formerNames(ctx context.Context, in formerNamesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path», la ruta del archivo")
	}
	q := url.Values{"path": {in.Path}}
	if in.Ref > 0 {
		q.Set("ref", strconv.FormatUint(in.Ref, 10))
	}
	var d struct {
		Tx    uint64 `json:"tx"`
		Names []struct {
			Tx   uint64 `json:"tx"`
			From string `json:"from"`
		} `json:"names"`
		Truncated bool `json:"truncated"`
	}
	if err := s.get(ctx, base+"/former-names?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Names) == 0 {
		t.line("En @%d no consta que ese archivo se llamara de otra forma.", d.Tx)
		return t.finish(), nil
	}
	t.line("Nombres de antes (del más nuevo al más viejo):")
	t.open()
	for _, n := range d.Names {
		t.line("- hasta @%d: %s", n.Tx-1, t.path(n.From))
	}
	t.close()
	if d.Truncated {
		last := d.Names[len(d.Names)-1]
		t.line("Puede haber más: se siguen %d renombres de una vez. Los anteriores: former_names con ref=%d y, como path, el último nombre de la lista.", len(d.Names), last.Tx-1)
	}
	return t.finish(), nil
}
