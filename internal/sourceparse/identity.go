package sourceparse

import (
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
)

const samePublicationWindow = 24 * time.Hour

func (*Parser) ContentHash(row record.Record) string {
	title, body, quoted := record.Str(row, "title"), record.Str(row, "text"), record.Str(row, "quoted")
	if text := pytext.CollapseSpace(title + " " + body + " " + quoted); text != "" {
		return record.SHA256Bytes([]byte(text))
	}
	media, ok := row["media"]
	if !ok {
		media = []any{}
	}
	digest, err := record.SHA256(record.Record{
		"source_id": row["source_id"], "external_id": row["external_id"], "media": media,
	})
	if err != nil {
		return ""
	}
	return digest
}

type publicationAddress struct {
	host, path string
}

func publicationURL(raw *string) (address publicationAddress, ok bool) {
	if raw == nil {
		return publicationAddress{}, false
	}
	parts, err := pyurl.Split(pytext.Strip(*raw))
	if err != nil {
		return publicationAddress{}, false
	}
	host := strings.TrimPrefix(parts.Hostname(), "www.")
	return publicationAddress{host, strings.TrimRight(parts.Path, "/")}, host != ""
}

func (*Parser) SamePublication(a, b rows.Item) bool {
	first, ok := publicationURL(b.URL)
	if second, known := publicationURL(a.URL); ok && known && first == second {
		return true
	}
	if a.PublishedAt == nil || b.PublishedAt == nil {
		return true
	}
	return b.PublishedAt.Sub(*a.PublishedAt).Abs() <= samePublicationWindow
}
