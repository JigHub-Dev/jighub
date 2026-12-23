package vbase

type SavedSearchesVMV struct {
	Page
	Rows []SavedSearchRow
	Max  int
}

type SavedSearchRow struct {
	ID, Title, Href, Note, Warning string
}
