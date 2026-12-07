// Package youtube searches YouTube the way its own website does (the
// "InnerTube" calls): no API key, no account. It finds videos, across YouTube
// or on one channel; playing one is the TV's job.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type Video struct {
	ID      string
	Title   string
	Channel string
	Length  string // "12:34"; "LIVE" for a live stream
}

// Base is where the InnerTube calls live; tests point it at a fake.
var Base = "https://www.youtube.com/youtubei/v1/"

var client = &http.Client{Timeout: 20 * time.Second}

// call posts one InnerTube request and returns the raw answer.
func call(ctx context.Context, what, path string, in map[string]any) ([]byte, error) {
	in["context"] = map[string]any{"client": map[string]string{"clientName": "WEB", "clientVersion": "2.20240101.00.00", "hl": "en"}}
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, "POST", Base+path+"?prettyPrint=false", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("youtube %s: %w", what, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("youtube %s: %w", what, ErrNoChannel)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("youtube %s: HTTP %d", what, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("youtube %s: %w", what, err)
	}
	return raw, nil
}

// Search returns up to n videos for query, in YouTube's own order.
func Search(ctx context.Context, query string, n int) ([]Video, error) {
	raw, err := call(ctx, "search", "search", map[string]any{
		"query":  query,
		"params": "EgIQAQ==", // videos only: no channels, playlists or Shorts shelves
	})
	if err != nil {
		return nil, err
	}
	doc, err := decode(raw)
	if err != nil {
		return nil, err
	}
	return collect(doc, n, "", "contents", "twoColumnSearchResultsRenderer", "primaryContents", "sectionListRenderer", "contents"), nil
}

// ErrNoChannel: the handle or link names no YouTube channel.
var ErrNoChannel = errors.New("no such channel")

// handleRe is a YouTube handle: 3-30 letters, digits, "_", "-" and ".".
var handleRe = regexp.MustCompile(`^@[\p{L}\p{N}_.-]{3,30}$`)

var channelURLRe = regexp.MustCompile(`^(?:https?://)?(?:www\.|m\.)?youtube\.com/(@[\p{L}\p{N}_.-]{3,30}|channel/UC[A-Za-z0-9_-]{22}|c/[\p{L}\p{N}_.-]{1,100}|user/[A-Za-z0-9_.-]{1,100})(?:[/?#].*)?$`)

// ChannelRef reads a channel from what the user typed: "@handle" or a channel
// link (youtube.com/@handle, /channel/UC…, /c/name, /user/name). It returns
// the channel's address, or false for anything else (search words, a video).
func ChannelRef(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if handleRe.MatchString(s) {
		return "https://www.youtube.com/" + s, true
	}
	if m := channelURLRe.FindStringSubmatch(s); m != nil {
		return "https://www.youtube.com/" + m[1], true
	}
	return "", false
}

// Find is Search, or Channel when q starts with a channel ("@handle",
// "@handle words", or a channel link). channel is then the channel's name
// (never empty); it is empty for a plain search.
func Find(ctx context.Context, q string, n int) (channel string, vs []Video, err error) {
	q = strings.TrimSpace(q)
	first, rest, _ := strings.Cut(q, " ")
	ref, ok := ChannelRef(first)
	if !ok {
		vs, err = Search(ctx, q, n)
		return "", vs, err
	}
	name, vs, err := Channel(ctx, ref, strings.TrimSpace(rest), n)
	if name == "" {
		name = first
	}
	return name, vs, err
}

// Channel lists up to n videos of the channel at ref (an address from
// ChannelRef): its newest uploads, or, with query, the channel's own search
// for it. It also returns the channel's name.
func Channel(ctx context.Context, ref, query string, n int) (string, []Video, error) {
	raw, err := call(ctx, "channel", "navigation/resolve_url", map[string]any{"url": ref})
	if err != nil {
		return "", nil, err
	}
	doc, err := decode(raw)
	if err != nil {
		return "", nil, err
	}
	id, _ := dig(doc, "endpoint", "browseEndpoint", "browseId").(string)
	if !strings.HasPrefix(id, "UC") {
		return "", nil, fmt.Errorf("youtube channel: %w", ErrNoChannel)
	}
	in := map[string]any{"browseId": id, "params": "EgZ2aWRlb3PyBgQKAjoA"} // the Videos tab, newest first
	if query != "" {
		in = map[string]any{"browseId": id, "params": "EgZzZWFyY2jyBgQKAloA", "query": query} // the channel's search tab
	}
	if raw, err = call(ctx, "channel", "browse", in); err != nil {
		return "", nil, err
	}
	if doc, err = decode(raw); err != nil {
		return "", nil, err
	}
	name, _ := dig(doc, "metadata", "channelMetadataRenderer", "title").(string)
	name = strings.TrimSpace(name)
	return name, collect(doc, n, name, "contents", "twoColumnBrowseResultsRenderer", "tabs"), nil
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

func decode(raw []byte) (any, error) {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("youtube: unreadable answer: %w", err)
	}
	return doc, nil
}

// collect finds every video entry wherever it sits: YouTube moves the
// surrounding layout around, the entries themselves have been stable. Search
// uses "videoRenderer"; a channel's Videos tab uses "lockupViewModel", which
// carries no channel name, so owner fills it in.
func collect(doc any, n int, owner string, path ...string) []Video {
	var out []Video
	seen := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		if len(out) >= n {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			if r, ok := x["videoRenderer"].(map[string]any); ok {
				id, _ := r["videoId"].(string)
				title := text(r["title"])
				if idRe.MatchString(id) && title != "" && !seen[id] {
					seen[id] = true
					length := text(r["lengthText"])
					if length == "" {
						length = "LIVE"
					}
					out = append(out, Video{ID: id, Title: title, Channel: text(r["ownerText"]), Length: length})
				}
				return
			}
			if r, ok := x["lockupViewModel"].(map[string]any); ok {
				id, _ := r["contentId"].(string)
				kind, _ := r["contentType"].(string)
				title, _ := dig(r, "metadata", "lockupMetadataViewModel", "title", "content").(string)
				if kind == "LOCKUP_CONTENT_TYPE_VIDEO" && idRe.MatchString(id) && title != "" && !seen[id] {
					seen[id] = true
					length := badge(r["contentImage"])
					if length == "" {
						length = "LIVE"
					}
					out = append(out, Video{ID: id, Title: title, Channel: owner, Length: length})
				}
				return
			}
			for _, e := range x {
				walk(e)
			}
		}
	}
	// Results are in order inside arrays, but Go maps are not ordered, so walk
	// the known path first and fall back to the whole document.
	walk(dig(doc, path...))
	if len(out) == 0 {
		walk(doc)
	}
	return out
}

// badge is the first text badge on a thumbnail: the video's length.
func badge(v any) string {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s := badge(e); s != "" {
				return s
			}
		}
	case map[string]any:
		if b, ok := x["thumbnailBadgeViewModel"].(map[string]any); ok {
			s, _ := b["text"].(string)
			return s
		}
		for _, k := range []string{"thumbnailViewModel", "overlays", "thumbnailBottomOverlayViewModel", "thumbnailOverlayBadgeViewModel", "thumbnailBadges", "badges"} {
			if s := badge(x[k]); s != "" {
				return s
			}
		}
	}
	return ""
}

func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// text reads YouTube's two text shapes: {"simpleText": …} and {"runs": [{"text": …}]}.
func text(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["simpleText"].(string); ok {
		return s
	}
	var s string
	runs, _ := m["runs"].([]any)
	for _, r := range runs {
		if rm, ok := r.(map[string]any); ok {
			t, _ := rm["text"].(string)
			s += t
		}
	}
	return s
}
