package automations

import "testing"

// El «no» a un horario dice qué parte no vale.
func TestElNoDeUnHorarioDiceElCampo(t *testing.T) {
	for _, c := range []struct {
		in    RecurringInput
		campo string
	}{
		{RecurringInput{Every: EveryDay, Hour: 24}, "hour"},
		{RecurringInput{Every: EveryWeek, Weekdays: []int{7}}, "weekdays"},
		{RecurringInput{Every: EveryWeek, Weekdays: []int{1}, EveryWeeks: 3}, "every_weeks"},
		{RecurringInput{Every: EveryMonth}, "day"},
		{RecurringInput{Every: "year"}, "every"},
	} {
		if d := scheduleField(c.in); d.Field != c.campo {
			t.Errorf("%+v: %+v, quería %s", c.in, d, c.campo)
		}
	}
}
