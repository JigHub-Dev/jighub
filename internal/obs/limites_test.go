package obs

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestRateLimitedAndBodyTooLargeFormat(t *testing.T) {
	r := NewRegistry()
	c := NewCounterVec("t_rate_limited_total", "h", "limiter")
	for _, l := range limiterNames {
		c.Init(l)
	}
	c.Inc(LimiterGlobal)
	c.Inc(LimiterGlobal)
	c.Inc(LimiterToken)
	b := &Counter{name: "t_body_too_large_total", help: "413"}
	b.Inc()
	r.Register(c)
	r.Register(b)
	var out bytes.Buffer
	r.Write(&out, "v", nil)
	got := out.String()
	for _, want := range []string{
		"# TYPE t_rate_limited_total counter\n",
		`t_rate_limited_total{limiter="global"} 2`,
		`t_rate_limited_total{limiter="token"} 1`,
		`t_rate_limited_total{limiter="api"} 0`, // sembrada: existe antes del primer rechazo
		`t_rate_limited_total{limiter="cuota_issues"} 0`,
		"# TYPE t_body_too_large_total counter\nt_body_too_large_total 1\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
}

func TestDefaultRegistryExposesLimitMetrics(t *testing.T) {
	var out bytes.Buffer
	Default.Write(&out, "v", nil)
	got := out.String()
	for _, l := range limiterNames {
		if want := `jighub_rate_limited_total{limiter="` + l + `"} `; !strings.Contains(got, want) {
			t.Errorf("falta la serie %q desde el arranque", want)
		}
	}
	if !strings.Contains(got, "\njighub_body_too_large_total ") {
		t.Errorf("falta jighub_body_too_large_total:\n%s", got)
	}
}

func TestCounterConcurrent(t *testing.T) {
	c := &Counter{name: "c_total", help: "c"}
	v := NewCounterVec("v_total", "v", "limiter")
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				c.Inc()
				v.Inc("global")
			}
		}()
	}
	wg.Wait()
	if c.Value() != 5000 {
		t.Fatalf("Counter: %d", c.Value())
	}
	var out bytes.Buffer
	v.WriteMetrics(&out)
	if !strings.Contains(out.String(), `v_total{limiter="global"} 5000`) {
		t.Fatalf("CounterVec:\n%s", out.String())
	}
}

func TestCounterVecInitDoesNotResetNorExceedLabels(t *testing.T) {
	v := NewCounterVec("w_total", "w", "limiter")
	v.Inc("a")
	v.Init("a")
	v.Init("a", "extra") // número de etiquetas equivocado: se ignora
	var out bytes.Buffer
	v.WriteMetrics(&out)
	if !strings.Contains(out.String(), `w_total{limiter="a"} 1`) || strings.Count(out.String(), "w_total{") != 1 {
		t.Fatalf("Init no debe borrar ni añadir series:\n%s", out.String())
	}
}
