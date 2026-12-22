package auditstream

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func dosHechos() []event {
	at := time.Date(2026, 12, 22, 10, 0, 0, 123_000_000, time.UTC)
	return []event{
		{ID: 7, At: at, Action: "org.created", Result: "ok", Record: map[string]any{"uid": "aud_7", "action": "org.created"}},
		{ID: 9, At: at.Add(time.Second), Action: "token.created", Result: "ok", Record: map[string]any{"uid": "aud_9", "action": "token.created"}},
	}
}

func TestFormatos(t *testing.T) {
	ev := dosHechos()

	body, ctype, err := encode(FormatJSONL, "hub.example.com", ev)
	if err != nil || ctype != "application/x-ndjson" {
		t.Fatal(ctype, err)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"uid":"aud_7"`) || !strings.Contains(lines[1], `"uid":"aud_9"`) {
		t.Fatalf("jsonl: %q", body)
	}

	body, _, err = encode(FormatSplunk, "hub.example.com", ev)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	var hec struct {
		Time       json.Number    `json:"time"`
		Host       string         `json:"host"`
		Sourcetype string         `json:"sourcetype"`
		Event      map[string]any `json:"event"`
	}
	if err := dec.Decode(&hec); err != nil {
		t.Fatal(err)
	}
	if hec.Time.String() != "1797933600.123" || hec.Host != "hub.example.com" || hec.Sourcetype != "jighub:audit" || hec.Event["uid"] != "aud_7" || !dec.More() {
		t.Fatalf("splunk: %q", body)
	}

	body, _, err = encode(FormatDatadog, "hub.example.com", ev)
	if err != nil {
		t.Fatal(err)
	}
	var logs []map[string]any
	if err := json.Unmarshal(body, &logs); err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 || logs[0]["ddsource"] != "jighub" || logs[0]["message"] != "org.created ok" || logs[0]["jighub"].(map[string]any)["uid"] != "aud_7" {
		t.Fatalf("datadog: %q", body)
	}
	for _, k := range []string{"date", "timestamp", "time"} {
		if _, hay := logs[0][k]; hay {
			t.Errorf("datadog no lleva %q: descartaría lo atrasado", k)
		}
	}

	if _, _, err := encode("otro", "h", ev); err == nil {
		t.Error("un formato desconocido debe fallar")
	}
	if got := objectKey("jighub/", ev[0], ev[1], 2); got != "jighub/audit/2026/12/22/7-9-2.jsonl" {
		t.Errorf("objeto: %q", got)
	}
}

func TestDatosDeUnDestino(t *testing.T) {
	s := New(nil, nil, Config{BaseURL: "https://hub.example.com"})
	https := Input{Kind: KindHTTPS, Format: FormatJSONL, Name: "  Mi   SIEM ", URL: "https://siem.example.com/logs"}
	s3 := Input{Kind: KindS3, Name: "cubo", URL: "https://s3.example.com/", Bucket: "auditoria", Prefix: "jighub", AccessKeyID: "AKIAIOSFODNN7EXAMPLE"}

	if got, err := s.clean(https); err != nil || got.Name != "Mi SIEM" {
		t.Fatal(got.Name, err)
	}
	if got, err := s.clean(s3); err != nil || got.Region != "us-east-1" || got.Prefix != "jighub/" || got.URL != "https://s3.example.com" || got.Format != FormatJSONL {
		t.Fatalf("%+v %v", got, err)
	}

	mal := map[string]func(Input) Input{
		"sin nombre":          func(in Input) Input { in.Name = " "; return in },
		"sin https":           func(in Input) Input { in.URL = "http://siem.example.com"; return in },
		"red interna":         func(in Input) Input { in.URL = "https://10.0.0.1/logs"; return in },
		"con parámetros":      func(in Input) Input { in.URL += "?token=abc"; return in },
		"con usuario":         func(in Input) Input { in.URL = "https://a:b@siem.example.com"; return in },
		"token con espacio":   func(in Input) Input { in.Token = "a b"; return in },
		"token con salto":     func(in Input) Input { in.Token = "a\r\nX-Otra: 1"; return in },
		"formato desconocido": func(in Input) Input { in.Format = "xml"; return in },
	}
	for name, cambia := range mal {
		if _, err := s.clean(cambia(https)); err == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
	for name, cambia := range map[string]func(Input) Input{
		"cubo":    func(in Input) Input { in.Bucket = "Mi_Cubo"; return in },
		"ruta":    func(in Input) Input { in.URL = "https://s3.example.com/cubo"; return in },
		"prefijo": func(in Input) Input { in.Prefix = "../otro"; return in },
		"región":  func(in Input) Input { in.Region = "eu west"; return in },
		"clave":   func(in Input) Input { in.AccessKeyID = ""; return in },
	} {
		if _, err := s.clean(cambia(s3)); err == nil {
			t.Errorf("s3 %s: debía rechazarse", name)
		}
	}
}
