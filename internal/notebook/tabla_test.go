package notebook

import (
	"strings"
	"testing"
)

func TestTablaDeUnaSalida(t *testing.T) {
	got := htmlTable(`<div><style>.x{}</style><table class="dataframe" onclick="x()"><thead><tr><th></th><th colspan="999">a &amp; b</th></tr></thead>` +
		`<tbody><tr><th>0</th><td><script>alert(1)</script><a href="javascript:x">uno</a><br>dos</td></tr></tbody></table></div>`)
	if got == nil || len(got.Rows) != 2 || got.Cut {
		t.Fatalf("%+v", got)
	}
	if c := got.Rows[0][1]; c.Text != "a & b" || !c.Head || c.Colspan != maxTableCols || c.Rowspan != 1 {
		t.Errorf("%+v", c)
	}
	if c := got.Rows[1][1]; c.Text != "uno dos" || c.Head {
		t.Errorf("%+v", c)
	}
	if htmlTable("<b>42</b>") != nil || htmlTable("<table></table><table></table>") != nil {
		t.Error("sin una sola tabla no hay tabla")
	}
	long := htmlTable("<table>" + strings.Repeat("<tr><td>x</td></tr>", maxTableRows+1) + "</table>")
	if long == nil || len(long.Rows) != maxTableRows || !long.Cut {
		t.Error("tope de filas")
	}
}
