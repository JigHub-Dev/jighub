package notebook

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Un campo de texto que trae un objeto se guarda como JSON, con sus bytes: recortarlo no depende de que sean UTF-8.
func TestRecorteConBytesSueltos(t *testing.T) {
	bad := `{"a":"` + strings.Repeat("x", MaxText/2) + "\xff" + strings.Repeat("y", MaxText) + `"}`
	nb, err := Parse([]byte(`{"nbformat":4,"cells":[{"cell_type":"code","outputs":[{"output_type":"stream","text":` + bad + `}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	o := nb.Cells[0].Outputs[0]
	if !o.Truncated || !utf8.ValidString(o.Text) || len(o.Text) > MaxText || len(o.Text) < MaxText-8 {
		t.Fatalf("recortada %v con %d bytes", o.Truncated, len(o.Text))
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"nbformat":4,"metadata":{"language_info":{"name":"python"}},"cells":[{"cell_type":"code","source":["a","b"],"outputs":[{"output_type":"display_data","data":{"text/html":"<table><tr><td colspan=999>a</td></tr></table>","text/plain":{"x":1},"image/png":"!!"}},{"output_type":"error","traceback":[1]}]}]}`))
	f.Add([]byte(`{"nbformat":4,"cells":[{"cell_type":"markdown","attachments":{"a":{"image/png":null}},"source":null}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		nb, err := Parse(data)
		if err != nil {
			return
		}
		if len(nb.Cells) > MaxCells {
			t.Fatalf("%d celdas", len(nb.Cells))
		}
	})
}
