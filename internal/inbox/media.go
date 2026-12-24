package inbox

import (
	"cmp"
	"regexp"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/richmsg"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	uploadLimit   = 20 * 1024 * 1024
	filenameLimit = 120
)

var (
	mediaKinds = []string{"document", "photo", "video", "audio", "voice", "animation"}
	extensions = map[string]string{"photo": ".jpg", "voice": ".ogg", "video": ".mp4", "animation": ".mp4"}
	unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

func media(message record.Record) *rows.QuestionFile {
	for _, kind := range mediaKinds {
		if !record.Truthy(message[kind]) {
			continue
		}
		item, mime := record.Map(message, kind), binaryType
		if kind == "photo" {
			item, mime = largest(record.List(message, kind)), "image/jpeg"
		}
		id := record.PyStr(message["message_id"])
		name := unsafeName.ReplaceAllString(stringOr(item, "file_name", kind+"-"+id+extensions[kind]), "_")
		name = cmp.Or(pytext.StripChars(name, "._"), "file-"+id)
		fileID := record.Str(item, "file_id")
		return &rows.QuestionFile{
			FileID: fileID, FileUniqueID: stringOr(item, "file_unique_id", fileID),
			Filename: pytext.Slice(name, 0, filenameLimit), MIME: stringOr(item, "mime_type", mime), Size: number(item, "file_size"),
		}
	}
	return nil
}

func largest(sizes []any) (best record.Record) {
	for _, value := range sizes {
		size, _ := value.(record.Record)
		if best == nil || cmp.Or(
			cmp.Compare(number(size, "file_size"), number(best, "file_size")),
			cmp.Compare(number(size, "width")*number(size, "height"), number(best, "width")*number(best, "height")),
		) > 0 {
			best = size
		}
	}
	return best
}

func stringOr(r record.Record, key, fallback string) string {
	return cmp.Or(record.Str(r, key), fallback)
}

func number(r record.Record, key string) int64 {
	n, _ := record.Int(r, key)
	return n
}

func messageLabel(message record.Record) string {
	if text := richmsg.MessageText(message); text != "" {
		return text
	}
	if file := media(message); file != nil {
		return file.Filename
	}
	return ""
}

func tooLarge(message record.Record) bool {
	file := media(message)
	return file != nil && file.Size > uploadLimit
}

func asksInReply(message record.Record) bool {
	return !record.Truthy(message["forward_origin"]) && record.Truthy(message["reply_to_message"]) &&
		(richmsg.MessageText(message) != "" || media(message) != nil)
}
