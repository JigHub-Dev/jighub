package proposals

import "testing"

func TestListMark(t *testing.T) {
	for _, c := range []struct {
		states map[string]string
		want   ListMark
	}{
		{nil, ""},
		{map[string]string{"aplica": "ok"}, ""},
		{map[string]string{"aplica": "fail", "verde": "ok"}, MarkClash},
		{map[string]string{"aplica": "ok", "verde": "fail"}, MarkRed},
		{map[string]string{"aplica": "ok", "verde": "pending"}, MarkPending},
		{map[string]string{"aplica": "ok", "verde": "ok"}, MarkGreen},
		{map[string]string{"aplica": "ok", "verde": "info"}, ""},
	} {
		if got := listMark(c.states); got != c.want {
			t.Errorf("listMark(%v) = %q, quería %q", c.states, got, c.want)
		}
	}
}
