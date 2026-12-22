package migrate

import (
	"errors"
	"strings"
	"testing"

	"jighub/internal/issueimport"
)

// Lo que hay que juntar antes de guardarlo (versiones y conversaciones) tiene tope de cantidad y de bytes.
func TestAccumulatedListsAreBounded(t *testing.T) {
	var rel releaseList
	body := strings.Repeat("x", 1<<20)
	var err error
	for n := 0; err == nil && n < 1000; n++ {
		err = rel.add(Release{Tag: "v1", Body: body})
	}
	if !errors.Is(err, issueimport.ErrLimit) || rel.bytes > maxReleaseBytes || len(rel.all[0].Body) > maxBodyText {
		t.Fatalf("versiones: %d, %d bytes, %v", len(rel.all), rel.bytes, err)
	}
	conv := conversation{max: issueimport.DefaultLimits}
	err = nil
	for n := 0; err == nil && n < 100_000; n++ {
		err = conv.add(Comment{Body: "hola"})
	}
	if !errors.Is(err, issueimport.ErrLimit) || len(conv.all) != issueimport.DefaultLimits.Comments {
		t.Fatalf("conversación: %d, %v", len(conv.all), err)
	}
}
