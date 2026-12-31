package replay

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	searchTool = "web_search"
	pageTool   = "fetch_page"
)

func isWebTool(tool string) bool { return tool == searchTool || tool == pageTool }

func toolStatus(row record.Record) (rows.ToolStatus, error) {
	switch status := record.Str(row, "status"); status {
	case "", "DONE", string(rows.ToolOK):
		return rows.ToolOK, nil
	case string(rows.ToolRefused), string(rows.ToolError):
		return rows.ToolStatus(status), nil
	default:
		return "", refuse("Unknown captured tool status: %s", status)
	}
}

func (c *Case) moment(row record.Record, list, key string) (time.Time, error) {
	at, err := requiredTime(row, list, key)
	if err == nil && at.After(c.cutoff) {
		err = refuse("packet contains post-cutoff observation")
	}
	return at, err
}

func arguments(row record.Record, list string) (record.Record, error) {
	given, ok := row["arguments"].(record.Record)
	if !ok || record.Str(row, "tool") == "" {
		return nil, refuse("An entry of %s needs a tool and its arguments", list)
	}
	return given, nil
}

func (c *Case) readCalls(given record.Record) error {
	list, err := entries(given, "calls")
	if err != nil {
		return err
	}
	for i, row := range list {
		read := call{n: i + 1, tool: record.Str(row, "tool"), result: row["result"]}
		if n, ok := record.Int(row, "n"); ok {
			read.n = int(n)
		}
		if read.at, err = c.moment(row, "calls", "at"); err != nil {
			return err
		}
		if read.arguments, err = arguments(row, "calls"); err != nil {
			return err
		}
		if read.status, err = toolStatus(row); err != nil {
			return err
		}
		if err := c.observations(read.result); err != nil {
			return err
		}
		c.calls = append(c.calls, read)
	}
	return nil
}

func (c *Case) readWeb(given record.Record) error {
	list, err := entries(given, "web")
	if err != nil {
		return err
	}
	for _, row := range list {
		read := capture{tool: record.Str(row, "tool"), result: row["result"]}
		if read.arguments, err = arguments(row, "web"); err != nil {
			return err
		}
		if !isWebTool(read.tool) {
			return refuse("%s is not a web tool", read.tool)
		}
		if read.status, err = toolStatus(row); err != nil {
			return err
		}
		if read.knownAt, err = requiredTime(row, "web", "known_at"); err != nil {
			return err
		}
		if read.knownAt.After(c.cutoff) && c.fixture == nil {
			return refuse("packet contains post-cutoff observation")
		}
		if read.validUntil, err = optionalTime(row, "valid_until"); err != nil {
			return err
		}
		if err := c.observations(read.result); err != nil {
			return err
		}
		c.web = append(c.web, read)
	}
	return nil
}

func (c *Case) readReceipts(given record.Record) error {
	list, err := entries(given, "receipts")
	if err != nil {
		return err
	}
	for _, row := range list {
		alert, numbered := record.Int(row, "alert")
		id, sent := record.Int(row, "message_id")
		if !numbered || !sent || alert < 1 {
			return refuse("insufficient_fixture: one captured SENT delivery receipt required")
		}
		if row["at"] == nil {
			return refuse("insufficient_fixture: captured delivery timestamp required")
		}
		at, err := c.moment(row, "receipts", "at")
		if err != nil {
			return err
		}
		c.receipts = append(c.receipts, receipt{alert: int(alert), messageID: id, at: at})
	}
	return nil
}
