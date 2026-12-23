package vbase

import (
	"time"
)

type SavedLaterVM struct {
	Page Page
	Rows []SavedLaterRow
}

type SavedLaterRow struct {
	What, Title, Href, Project, Action, Field, Value string
	At                                               time.Time
}
