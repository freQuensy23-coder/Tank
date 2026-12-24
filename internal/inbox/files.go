package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	tooLargeKind = "FileTooLarge"

	stateSent   = "SENT"
	stateQueued = "QUEUED"
	stateFailed = "FAILED"

	privateFolder = 0o700
	sharedFolder  = 0o755
	privateFile   = 0o600
	sharedFile    = 0o644

	activeInputSQL = `SELECT dedup_key FROM tank.agent_messages
WHERE session_id = @session AND kind = 'INPUT' AND seq IS NOT NULL ORDER BY seq DESC LIMIT 1`
)

func uploadFolder(question int64, index int) string {
	name := strconv.FormatInt(question, 10)
	if index > 0 {
		name += "-" + strconv.Itoa(index+1)
	}
	return name
}

func mountedPath(question int64, index int, filename string) string {
	return path.Join(mountedUploads, uploadFolder(question, index), filename)
}

func (s *Service) uploadPath(sessionID string, question int64, index int, filename string) string {
	return filepath.Join(s.folder, sessionID, uploadsFolder, uploadFolder(question, index), filename)
}

func (s *Service) place(asked question, index int) string {
	file := asked.content.Files[index]
	if file.Path != "" {
		return file.Path
	}
	return s.uploadPath(value(asked.row.SessionID), asked.row.ID, index, file.Filename)
}

func fileSize(place string) (size int64, found bool) {
	info, err := os.Stat(place)
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	return info.Size(), true
}

func (s *Service) Attachments(ctx context.Context, question int64) ([]contracts.Attachment, error) {
	asked, err := s.question(ctx, question)
	if err != nil {
		return nil, err
	}
	found := make([]contracts.Attachment, len(asked.content.Files))
	for i, file := range asked.content.Files {
		place := s.place(asked, i)
		found[i] = contracts.Attachment{Filename: file.Filename, MIME: file.MIME, Path: place, Size: file.Size}
		if size, kept := fileSize(place); kept {
			found[i].Size = size
			continue
		}
		size, err := s.fetch(ctx, file.FileID, place)
		switch {
		case gone(err):
			s.Log.WarnContext(ctx, "Telegram no longer has a file of a question", "row", question, "class", fault.KindOf(err))
			found[i].Path, found[i].Unavailable = "", true
		case err != nil:
			return nil, err
		default:
			found[i].Size = size
		}
	}
	return found, nil
}

func (s *Service) fetch(ctx context.Context, fileID, place string) (int64, error) {
	if s.Client == nil {
		return 0, fault.Value("Telegram token and destination must be configured")
	}
	content, err := s.Client.Download(ctx, fileID, uploadLimit)
	if err != nil {
		return 0, err
	}
	folder := filepath.Dir(place)
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(folder)), privateFolder); err != nil {
		return 0, err
	}
	for _, shared := range []string{filepath.Dir(folder), folder} {
		if err := makeFolder(shared, sharedFolder); err != nil {
			return 0, err
		}
	}
	return int64(len(content)), replaceFile(place, content, sharedFile)
}

func makeFolder(folder string, mode os.FileMode) error {
	if err := os.Mkdir(folder, mode); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		return err
	}
	return os.Chmod(folder, mode)
}

func replaceFile(place string, content []byte, mode os.FileMode) error {
	part, err := os.CreateTemp(filepath.Dir(place), ".part-*")
	if err != nil {
		return err
	}
	_, err = part.Write(content)
	err = errors.Join(err, part.Chmod(mode), part.Sync(), part.Close())
	if err == nil {
		err = os.Rename(part.Name(), place)
	}
	if err != nil {
		return errors.Join(err, os.Remove(part.Name()))
	}
	return nil
}

func gone(err error) bool {
	if fault.KindOf(err) == tooLargeKind {
		return true
	}
	var refused *contracts.TelegramAPIError
	return errors.As(err, &refused) && refused.HTTPStatus/100 == 4 &&
		refused.HTTPStatus != http.StatusTooManyRequests && refused.HTTPStatus != http.StatusUnauthorized
}

func (s *Service) Send(
	ctx context.Context, sessionID, callID, filename string, content []byte, caption string,
) (contracts.FileResult, error) {
	result := contracts.FileResult{Filename: filename, Bytes: int64(len(content))}
	key := rows.TelegramKeyFile(sessionID, callID)
	row, err := telegramdb.ByKey(ctx, s.Store, key)
	if err != nil {
		return result, err
	}
	if row != nil {
		result.Duplicate = row.Status == rows.TelegramSent
		return s.await(ctx, row.ID, result)
	}
	asked, err := s.activeQuestion(ctx, sessionID)
	if err != nil {
		return result, err
	}
	sum := sha256.Sum256([]byte(callID))
	folder := filepath.Join(s.folder, sessionID, outboxFolder)
	place := filepath.Join(folder, hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(folder, privateFolder); err != nil {
		return result, err
	}
	if err := replaceFile(place, content, privateFile); err != nil {
		return result, err
	}
	digest := sha256.Sum256(content)
	var id int64
	err = s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		id, _, err = s.Outbox.Enqueue(ctx, tx, contracts.OutMessage{
			Kind: rows.TelegramFile, Key: key, ChatID: asked.ChatID, ReplyTo: asked.MessageID,
			SessionID: sessionID, EventID: value(asked.EventID), ItemID: value(asked.ItemID),
			Content: rows.FileContent{
				Path: place, Filename: filename, MIME: contentType(filename), Bytes: result.Bytes,
				SHA256: hex.EncodeToString(digest[:]), Caption: caption,
			},
		})
		return err
	})
	if err != nil {
		return result, err
	}
	return s.await(ctx, id, result)
}

func (s *Service) activeQuestion(ctx context.Context, sessionID string) (*rows.TelegramMessage, error) {
	key, _, err := store.One[string](ctx, s.Store, activeInputSQL, pgx.NamedArgs{"session": sessionID})
	if err != nil {
		return nil, err
	}
	number, isQuestion := strings.CutPrefix(key, strings.TrimSuffix(contracts.KeyQuestion(0), "0"))
	id, malformed := strconv.ParseInt(number, 10, 64)
	if !isQuestion || malformed != nil {
		return nil, errNoQuestion
	}
	row, err := telegramdb.Get(ctx, s.Store, id)
	if err == nil && (row == nil || row.Direction != rows.In) {
		err = errNoQuestion
	}
	return row, err
}

func (s *Service) await(ctx context.Context, id int64, result contracts.FileResult) (contracts.FileResult, error) {
	waiting, stop := context.WithTimeout(ctx, s.wait)
	defer stop()
	state, err := s.Outbox.Await(waiting, id)
	switch {
	case ctx.Err() != nil:
		return result, ctx.Err()
	case waiting.Err() != nil && state.Status == rows.TelegramPending:
		result.State = stateQueued
		return result, nil
	case err != nil:
		return result, err
	}
	result.State, result.MessageID = stateFailed, state.MessageID
	if state.Status == rows.TelegramSent {
		result.State = stateSent
	}
	return result, nil
}
