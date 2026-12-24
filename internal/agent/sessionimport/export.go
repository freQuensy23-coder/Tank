package sessionimport

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	manifestFile    = "export.json"
	manifestVersion = 1
)

type exported struct {
	SessionID string `json:"session_id"`
	File      string `json:"file"`
	Events    int    `json:"events"`
	SHA256    string `json:"sha256"`
}

type manifest struct {
	Version  int        `json:"version"`
	Sessions []exported `json:"sessions"`
	Left     []Finding  `json:"left"`
	Failed   []Finding  `json:"failed"`
}

type event struct {
	ID              string          `json:"id"`
	Type            string          `json:"type"`
	ProcessedAt     string          `json:"processed_at"`
	ExecutionID     string          `json:"execution_id"`
	Thread          string          `json:"session_thread_id"`
	Name            string          `json:"name"`
	Server          string          `json:"mcp_server_name"`
	CustomToolUseID string          `json:"custom_tool_use_id"`
	ToolUseID       string          `json:"tool_use_id"`
	MCPToolUseID    string          `json:"mcp_tool_use_id"`
	IsError         bool            `json:"is_error"`
	Input           json.RawMessage `json:"input"`
	Content         json.RawMessage `json:"content"`
}

func readManifest(dir string) (found manifest, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if errors.Is(err, fs.ErrNotExist) {
		return found, fault.Value("%s has no %s; the export is not finished", dir, manifestFile)
	}
	if err != nil {
		return found, err
	}
	if json.Unmarshal(raw, &found) != nil || found.Version != manifestVersion {
		return found, fault.Value("%s is not a list of exported sessions", filepath.Join(dir, manifestFile))
	}
	return found, nil
}

func (e exported) read(dir string) ([]event, error) {
	if !filepath.IsLocal(e.File) {
		return nil, fault.Value("the export names a file outside its directory")
	}
	raw, err := os.ReadFile(filepath.Join(dir, e.File))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fault.Value("the file of the export is missing")
	}
	if err != nil {
		return nil, err
	}
	if record.SHA256Bytes(raw) != e.SHA256 {
		return nil, fault.Value("the file of the export is damaged")
	}
	var content struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
		Events []event `json:"events"`
	}
	if json.Unmarshal(raw, &content) != nil || content.Session.ID != e.SessionID || len(content.Events) != e.Events {
		return nil, fault.Value("the file of the export does not hold this session")
	}
	return content.Events, nil
}
