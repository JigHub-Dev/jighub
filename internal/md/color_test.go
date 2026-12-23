package md

import (
	"strings"
	"testing"
)

func TestMuestraDeColor(t *testing.T) {
	out, err := RenderRich([]byte("`#0969da` y `rgb(9, 105, 218)`; no: `#123` `url(x)` `#0969da\"` #0969da"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, `class="md-color"`) != 2 || !strings.Contains(out, `fill="#0969da"`) || !strings.Contains(out, `<code>#0969da</code><svg`) {
		t.Error(out)
	}
}
