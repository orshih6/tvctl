package claude

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	sdk "github.com/orshih6/claude-agent-sdk-go"
	"github.com/orshih6/claude-agent-sdk-go/claudetest"
)

func fake(reply ...map[string]any) *claudetest.FakeCLI {
	return claudetest.NewFakeCLI(func(string) []map[string]any { return reply })
}

func TestOptionsIsolateEachCall(t *testing.T) {
	o := (&Runner{Model: "sonnet", Bin: "/opt/claude", Tools: []string{"WebSearch", "WebFetch"}}).options()
	cmd, err := sdk.NewSubprocessTransport(o).BuildCommand()
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Join(cmd, " ") + " "
	for _, want := range []string{"--tools=WebSearch,WebFetch ", "--allowedTools=WebSearch,WebFetch ", "--setting-sources= ", "--strict-mcp-config", "--no-session-persistence", "--model=sonnet "} {
		if !strings.Contains(line, want) {
			t.Errorf("command lacks %q: %s", want, line)
		}
	}
	if strings.Contains(line, "--system-prompt") {
		t.Error("Claude Code's own system prompt must be kept, as `claude -p` gave")
	}
	if cmd[0] != "/opt/claude" {
		t.Errorf("binary = %s", cmd[0])
	}
	none := strings.Join(must(sdk.NewSubprocessTransport((&Runner{Bin: "claude"}).options()).BuildCommand()), " ") + " "
	if !strings.Contains(none, "--tools= ") || strings.Contains(none, "--allowedTools") {
		t.Errorf("no tools when Tools is empty: %s", none)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestJSONDecodesTheAnswer(t *testing.T) {
	var out struct {
		Score int    `json:"score"`
		Why   string `json:"why"`
	}
	f := fake(claudetest.StructuredResult(map[string]any{"score": 8, "why": "good fit"}))
	if err := (&Runner{transport: f}).JSON(context.Background(), "judge this", `{"type":"object"}`, &out); err != nil {
		t.Fatal(err)
	}
	if out.Score != 8 || out.Why != "good fit" || f.Prompts()[0] != "judge this" {
		t.Fatalf("out = %+v, prompts = %v", out, f.Prompts())
	}
	// an answer only in the text still counts (last JSON object)
	f = fake(claudetest.Result(`Thinking... {"score": 1} final: {"score": 3, "why": "x"}`))
	if err := (&Runner{transport: f}).JSON(context.Background(), "p", `{"type":"object"}`, &out); err != nil || out.Score != 3 {
		t.Fatalf("fallback: %+v %v", out, err)
	}
}

func TestJSONErrors(t *testing.T) {
	var out map[string]any
	errRun := func(text string) error {
		f := fake(claudetest.ErrorResult(text))
		f.ExitError = claudetest.Exit(1)
		return (&Runner{transport: f}).JSON(context.Background(), "p", `{"type":"object"}`, &out)
	}
	if err := errRun("Failed to authenticate. API Error: 401"); !errors.Is(err, ErrAuth) {
		t.Errorf("auth: %v", err)
	}
	var le *LimitError
	if err := errRun("Claude AI usage limit reached|1765000000"); !errors.As(err, &le) {
		t.Errorf("limit: %v", err)
	}
	if err := errRun("API Error: 500 overloaded"); err == nil || !strings.Contains(err.Error(), "overloaded") || errors.Is(err, ErrAuth) {
		t.Errorf("other: %v", err)
	}
	f := fake(claudetest.Result("no json at all"))
	if err := (&Runner{transport: f}).JSON(context.Background(), "p", `{"type":"object"}`, &out); err == nil || !strings.Contains(err.Error(), "no structured answer") {
		t.Errorf("no answer: %v", err)
	}
	var typed struct{ N int }
	f = fake(claudetest.StructuredResult(map[string]any{"N": "eight"}))
	if err := (&Runner{transport: f}).JSON(context.Background(), "p", `{"type":"object"}`, &typed); err == nil || !strings.Contains(err.Error(), "does not fit") {
		t.Errorf("wrong shape: %v", err)
	}
}

func TestJSONTimeout(t *testing.T) {
	f := claudetest.NewFakeCLI(nil) // never answers
	f.HoldOpen = true
	err := (&Runner{transport: f, Timeout: 50 * time.Millisecond}).JSON(context.Background(), "p", `{"type":"object"}`, &map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "timed out after 50ms") {
		t.Fatalf("err = %v", err)
	}
}
