package api

import (
	"testing"
	"time"
)

func TestAnnouncementSpan(t *testing.T) {
	now := time.Date(2030, 3, 1, 12, 0, 0, 0, time.UTC)
	later := now.Add(48 * time.Hour)
	starts, ends, problem := announcementSpan(instanceAnnouncementIn{}, now)
	if problem != "" || !starts.Equal(now) || !ends.Equal(now.Add(24*time.Hour)) {
		t.Errorf("por omisión: %v %v %q", starts, ends, problem)
	}
	starts, ends, problem = announcementSpan(instanceAnnouncementIn{Starts: &later, Hours: 2}, now)
	if problem != "" || !starts.Equal(later) || !ends.Equal(later.Add(2*time.Hour)) {
		t.Errorf("programado: %v %v %q", starts, ends, problem)
	}
	if _, _, problem = announcementSpan(instanceAnnouncementIn{Ends: &later, Hours: 2}, now); problem == "" {
		t.Error("horas y fin a la vez no van")
	}
	if _, _, problem = announcementSpan(instanceAnnouncementIn{Hours: -1}, now); problem == "" {
		t.Error("horas negativas no van")
	}
}
