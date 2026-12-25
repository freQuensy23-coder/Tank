package session

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"syscall"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	outputsFolder = "/mnt/session/outputs/"
	documentLimit = 45 * 1024 * 1024
	tooLargeKind  = "FileTooLarge"

	fileFailed = "FAILED"
	fileQueued = "QUEUED"
)

func (s *Service) Tools() []contracts.Tool {
	return []contracts.Tool{
		{Name: "send_telegram_file", Lock: contracts.NoLock, Prepare: s.sendFile},
		{Name: "post_finding", Lock: contracts.LockEvent, Handle: s.postFinding},
		{Name: "publish_research", Lock: contracts.LockEvent, Handle: s.publishResearch},
	}
}

func (s *Service) sendFile(ctx context.Context, call contracts.ToolCall, args record.Record) (any, error) {
	if call.Trigger != contracts.UserQuestion {
		return nil, fault.Value("send_telegram_file is available only while answering a Telegram follow-up")
	}
	filename, err := outputName(args)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	box, open := s.boxes[call.SessionID]
	s.mu.Unlock()
	if !open {
		return nil, fault.Runtime("Agent session %s runs no turn", call.SessionID)
	}
	content, err := box.ReadFile(ctx, outputsFolder+filename, documentLimit)
	switch {
	case fault.KindOf(err) == tooLargeKind || len(content) > documentLimit:
		return nil, fault.Value("File exceeds the 45 MB Telegram bot limit")
	case fault.KindOf(err) == string(fault.FileNotFoundError) || errors.Is(err, syscall.EISDIR):
		return nil, fault.Value("%s%s was not found in this session", outputsFolder, filename)
	case err != nil:
		return nil, err
	}
	sent, err := s.Files.Send(ctx, call.SessionID, call.CallID, filename, content, record.Str(args, "caption"))
	if err != nil {
		return nil, err
	}
	return fileAnswer(sent)
}

func (s *Service) postFinding(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	if s.replay {
		return nil, fault.Value("post_finding is not available in a replay")
	}
	parts, err := s.Answers.Finding(ctx, tx, call, record.Str(args, "text"))
	if err != nil {
		return nil, err
	}
	return record.Record{"posted": true, "parts": int64(parts), "delivery_status": fileQueued}, nil
}

func (s *Service) publishResearch(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	switch {
	case s.replay:
		return nil, fault.Value("publish_research is not available in a replay")
	case call.Trigger != contracts.Research:
		return nil, fault.Value("publish_research is available only in the RESEARCH turn after the first card; " +
			"send what you found in another turn with post_finding")
	}
	parts, err := s.Answers.Report(ctx, tx, call, args)
	if err != nil {
		return nil, err
	}
	return record.Record{"published": true, "parts": int64(parts), "delivery_status": fileQueued}, nil
}

func outputName(args record.Record) (string, error) {
	filename, given := args["filename"].(string)
	if !given || filename == "" || filename == "." || filename == ".." || strings.ContainsAny(filename, `/\`) {
		return "", fault.Value("filename must be a plain name inside /mnt/session/outputs")
	}
	return filename, nil
}

func fileAnswer(sent contracts.FileResult) (record.Record, error) {
	switch {
	case sent.State == fileFailed:
		return nil, fault.Runtime("Telegram did not accept the file %s", sent.Filename)
	case sent.State == fileQueued:
		return record.Record{"sent": fileQueued, "filename": sent.Filename, "bytes": sent.Bytes}, nil
	case sent.Duplicate:
		return record.Record{"sent": true, "message_id": strconv.FormatInt(sent.MessageID, 10), "duplicate": true}, nil
	}
	return record.Record{
		"sent": true, "message_id": strconv.FormatInt(sent.MessageID, 10), "filename": sent.Filename, "bytes": sent.Bytes,
	}, nil
}
