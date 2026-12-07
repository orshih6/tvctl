package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/orshih6/tvctl/internal/youtube"
)

func TestPlain(t *testing.T) {
	if got := plain("🧹 Closed <b>Netflix</b> &amp; YouTube."); got != "🧹 Closed Netflix & YouTube." {
		t.Errorf("plain = %q", got)
	}
}

func TestKeyName(t *testing.T) {
	for _, k := range []string{"KEY_HOME", "KEY_VOLUP", "KEY_0"} {
		if !keyName.MatchString(k) {
			t.Errorf("%s should be a key", k)
		}
	}
	for _, k := range []string{"HOME", "KEY_home", "KEY_HOME; rm"} {
		if keyName.MatchString(k) {
			t.Errorf("%q should not be a key", k)
		}
	}
}

func TestIsSearch(t *testing.T) {
	for _, c := range []struct {
		name, args string
		want       bool
	}{
		{"yt", "lofi music", true},
		{"youtube", "монгол дуу", true},
		{"yt", "interstella", true}, // 11 lowercase letters: a word, not an id
		{"search", "dQw4w9WgXcQ", true},
		{"yt", "", false}, // opens the app
		{"yt", "dQw4w9WgXcQ", false},
		{"yt", "https://youtu.be/dQw4w9WgXcQ", false},
		{"yt", "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=3", false},
		{"vol", "10", false},
	} {
		if got := isSearch(c.name, c.args); got != c.want {
			t.Errorf("isSearch(%q, %q) = %v", c.name, c.args, got)
		}
	}
}

func TestSearchReply(t *testing.T) {
	b := &Bot{YT: findFunc(func(q string) (youtube.Page, error) {
		return youtube.Page{Videos: []youtube.Video{{ID: "aaaaaaaaaa1", Title: "Tom & <Jerry>", Channel: "WB", Length: "3:00"}, {ID: "bbbbbbbbbb2", Title: "Live", Length: "LIVE"}}}, nil
	})}
	text, rows := b.Text(context.Background(), "yt tom and jerry")
	if !strings.Contains(text, "Tom &amp; &lt;Jerry&gt;") || !strings.Contains(text, "WB · 3:00") {
		t.Errorf("reply = %q", text)
	}
	if len(rows) != 2 || rows[0][0].Data != "y:aaaaaaaaaa1" || rows[1][0].Data != "y:bbbbbbbbbb2" {
		t.Errorf("buttons = %+v", rows)
	}
	if !appAction("y:aaaaaaaaaa1") || appAction("y:https://youtu.be/aaaaaaaaaa1") || appAction("y:short") {
		t.Error("the Mini App plays a search result by id, nothing else")
	}
}

func TestChannelReply(t *testing.T) {
	var asked []string
	b := &Bot{YT: findFunc(func(q string) (youtube.Page, error) {
		asked = append(asked, q)
		if strings.HasPrefix(q, "@nobody") {
			return youtube.Page{}, youtube.ErrNoChannel
		}
		return youtube.Page{Channel: "Wait What", Videos: []youtube.Video{{ID: "aaaaaaaaaa1", Title: "A ring", Channel: "Wait What", Length: "0:32"}}}, nil
	})}
	for in, head := range map[string]string{
		"yt @waitwhat.yt7":                      "📺 <b>Wait What · newest</b>",
		"@waitwhat.yt7":                         "📺 <b>Wait What · newest</b>",
		"https://www.youtube.com/@waitwhat.yt7": "📺 <b>Wait What · newest</b>",
		"yt @waitwhat.yt7 ring":                 "📺 <b>ring · Wait What</b>",
	} {
		text, rows := b.Text(context.Background(), in)
		if !strings.HasPrefix(text, head) || strings.Contains(text, "Wait What · 0:32") || len(rows) != 1 || rows[0][0].Data != "y:aaaaaaaaaa1" {
			t.Errorf("%q: %q %+v", in, text, rows)
		}
	}
	if text, _ := b.Command(context.Background(), "yt", "@nobody"); !strings.Contains(text, "No YouTube channel") {
		t.Errorf("unknown channel: %q", text)
	}
}

// findFunc is a VideoSource with one page per search.
type findFunc func(q string) (youtube.Page, error)

func (f findFunc) Find(_ context.Context, q string) (youtube.Page, error) { return f(q) }

func (findFunc) More(context.Context, youtube.Page) (youtube.Page, error) {
	return youtube.Page{}, nil
}
