package boards

import (
	"strings"
	"testing"
)

func TestLimpiarInforme(t *testing.T) {
	for name, in := range map[string]StatusInput{
		"sin estado":       {},
		"estado inventado": {Status: "bien"},
		"texto largo":      {Status: StatusOnTrack, Body: strings.Repeat("a", MaxStatusBody+1)},
		"fecha mala":       {Status: StatusOnTrack, StartsOn: "ayer"},
		"fechas al revés":  {Status: StatusOnTrack, StartsOn: "2027-02-01", TargetOn: "2027-01-01"},
	} {
		if _, _, _, err := cleanStatus(in); err == nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
	body, starts, target, err := cleanStatus(StatusInput{Status: StatusAtRisk, Body: " uno\r\ndos ", TargetOn: "2027-01-01"})
	if err != nil || body != "uno\ndos" || starts.Valid || !target.Valid {
		t.Fatalf("%q %v %v %v", body, starts, target, err)
	}
	for _, s := range Statuses {
		if StatusLabel(s) == "" {
			t.Errorf("%s sin nombre", s)
		}
	}
}
