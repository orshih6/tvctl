//go:build e2e

// A real Claude Code call (with web search) with the remote's plan schema.
// It only asks for a plan; nothing is sent to the TV:
// go test -tags e2e ./internal/bot/ -run E2E -v
package bot

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/orshih6/tvctl/internal/claude"
)

func TestE2EPlanWithRealClaude(t *testing.T) {
	var p plan
	prompt := `You control a TV. Plan the actions for the request below. Actions you can use:
- youtube: play a YouTube video on the TV. arg is its 11-character video id. Use web search to find one real, currently available, popular YouTube video that fits, and use its id. Never invent an id.
"reply" is one short sentence saying what you did.

The request:
play some calm piano music`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := (&claude.Runner{Model: "sonnet", Tools: []string{"WebSearch"}, Timeout: 5 * time.Minute}).JSON(ctx, prompt, planSchema, &p); err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", p)
	ok := false
	for _, a := range p.Actions {
		if a.Do == "youtube" && regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`).MatchString(a.Arg) {
			ok = true
		}
	}
	if !ok || p.Reply == "" {
		t.Fatalf("want a youtube action with a video id: %+v", p)
	}
}
