// Package claude runs Claude Code headless for one judgement at a time,
// through the Claude Agent SDK for Go (github.com/orshih6/claude-agent-sdk-go):
// no session, a JSON Schema for the answer, and only the tools named in
// Tools (none when empty).
package claude

import (
	"context"
	"errors"
	"fmt"
	"time"

	sdk "github.com/orshih6/claude-agent-sdk-go"
)

// LLM is what the rest of the code needs: a structured answer.
type LLM interface {
	JSON(ctx context.Context, prompt, schema string, out any) error
}

type Runner struct {
	Bin     string // default "claude" on PATH
	Model   string // e.g. "sonnet"
	Timeout time.Duration
	Tools   []string // built-in tools the model may use; none when empty

	transport sdk.Transport // replaces the CLI in tests
}

// ErrAuth means the Claude credential was rejected; nothing works until a
// person replaces it.
var ErrAuth = errors.New("claude credential rejected")

// LimitError means the subscription's usage limit is reached.
type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return "claude usage limit: " + e.Msg }

// options keeps each call isolated: Claude Code's own system prompt (as
// `claude -p` gives), only the named tools and all of them pre-allowed, no
// settings files, no MCP servers, no saved session.
func (r *Runner) options() *sdk.Options {
	tools := append([]string{}, r.Tools...)
	o := &sdk.Options{
		SystemPrompt:    sdk.SystemPromptPreset{},
		Tools:           tools,
		AllowedTools:    tools,
		SettingSources:  []sdk.SettingSource{},
		StrictMCPConfig: true,
		PersistSession:  sdk.Bool(false),
		Model:           r.Model,
		CLIPath:         r.Bin,
		Transport:       r.transport,
	}
	return o
}

func (r *Runner) JSON(ctx context.Context, prompt, schema string, out any) error {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 4 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if schema == "" {
		schema = `{"type":"object"}`
	}
	res, err := sdk.RunJSON(ctx, prompt, schema, out, r.options())
	if ctx.Err() != nil {
		return fmt.Errorf("claude timed out after %s", timeout)
	}
	if err == nil {
		return nil
	}
	switch {
	case sdk.IsAuthError(err):
		return fmt.Errorf("%w: %s", ErrAuth, tail(resultText(res, err), 200))
	case sdk.IsUsageLimit(err):
		return &LimitError{Msg: tail(resultText(res, err), 200)}
	}
	var re *sdk.ResultError
	if errors.As(err, &re) {
		return fmt.Errorf("claude %s: %s", re.Subtype, tail(resultText(res, err), 300))
	}
	return fmt.Errorf("claude: %w", err)
}

func resultText(res *sdk.ResultMessage, err error) string {
	var re *sdk.ResultError
	if errors.As(err, &re) && re.Result != "" {
		return re.Result
	}
	if res != nil && res.Result != "" {
		return res.Result
	}
	return err.Error()
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
