package toolchain

import (
	"io"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// ---- Text mode (tools without a structured protocol) ----
//
// Such tools (e.g. ACP) have no structured protocol wired up: run once and emit plain text,
// pass the prompt as the last argument, treat each stdout line as assistant text,
// and finish the turn when the process exits.
// The capability matrix reports unsupported items honestly (see the ProtocolText branch in tools).

type textAdapter struct{ tool tools.Tool }

func (a textAdapter) Tool() tools.Tool  { return a.tool }
func (a textAdapter) stdinDriven() bool { return false }

func (a textAdapter) command(req Request, sessionID string, resume bool, binary string) ([]string, error) {
	args := make([]string, 0, len(req.ExtraArgs)+3)
	args = append(args, req.ExtraArgs...)
	if strings.TrimSpace(req.Model) != "" {
		args = append(args, "--model", strings.TrimSpace(req.Model))
	}
	args = append(args, req.Prompt)
	return append([]string{binary}, args...), nil
}

func (textAdapter) writeInitial(io.Writer, string) error { return ErrAppendUnsupported }

func (textAdapter) writeAppend(io.Writer, string) error { return ErrAppendUnsupported }

// parse treats one output line as assistant text; empty lines are ignored.
func (textAdapter) parse(line string, run *Run) []Event {
	text := strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	// No structured completion event in text mode: use the accumulated text as the result, shown line by line.
	run.setResult(text)
	return []Event{{At: time.Now().UTC(), Kind: EventAssistantMessage, RawType: "text", Text: text}}
}
