package items

import (
	"crypto/sha256"
	"encoding/base32"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	webSource = "WEB"
	webPrefix = "web-"
	webDigits = 32

	idBytes = 16

	longestExternalID    = 1000
	longestExternalBytes = 2600
)

var idAlphabet = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

func ID(sourceID, externalID string) string {
	if sourceID == webSource {
		if strings.HasPrefix(externalID, webPrefix) {
			return externalID
		}
		return webPrefix + record.SHA256Bytes([]byte(externalID))[:webDigits]
	}
	sum := sha256.Sum256([]byte(sourceID + "\x00" + externalID))
	return rows.PrefixItem + idAlphabet.EncodeToString(sum[:idBytes])
}

func ExternalID(raw string) string {
	text := store.CleanText(raw)
	if pytext.Len(text) > longestExternalID || len(text) > longestExternalBytes {
		return record.SHA256Bytes([]byte(text))
	}
	return text
}

func ContentHash(row record.Record) (string, error) {
	title, err := textOf(row, "title")
	if err != nil {
		return "", err
	}
	text, err := textOf(row, "text")
	if err != nil {
		return "", err
	}
	body := pytext.CollapseSpace(title + " " + text + " " + record.Str(row, "quoted"))
	if body != "" {
		return record.SHA256(body)
	}
	media, ok := row["media"]
	if !ok {
		media = []any{}
	}
	return record.SHA256(record.Record{
		"source_id": row["source_id"], "external_id": row["external_id"], "media": media,
	})
}

func textOf(row record.Record, name string) (string, error) {
	value, ok := row[name]
	if !ok {
		return "", nil
	}
	text, ok := value.(string)
	if !ok {
		return "", fault.Type("The %s of a source entry is not text", name)
	}
	return text, nil
}
