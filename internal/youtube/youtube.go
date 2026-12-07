// Package youtube searches YouTube the way its own website does (the
// "InnerTube" calls): no API key, no account. It finds videos, across YouTube
// or on one channel, a page at a time; playing one is the TV's job.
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
	ID        string
	Title     string
	Channel   string
	ChannelID string // "UC…"; empty when YouTube didn't say
	Length    string // "12:34"; "LIVE" for a live stream
}

// Page is one page of videos, in YouTube's order.
type Page struct {
	Channel   string // the channel's name, for a channel's videos; empty for a search
	ChannelID string
	Videos    []Video
	// Next is YouTube's token for the following page ("" at the end), prefixed
	// with the call it belongs to. It is long and opaque: keep it on the
	// server, never hand it to a client.
	Next string
}

// Base is where the InnerTube calls live; tests point it at a fake.
var Base = "https://www.youtube.com/youtubei/v1/"

var client = &http.Client{Timeout: 20 * time.Second}

// call posts one InnerTube request and decodes the answer.
func call(ctx context.Context, what, path string, in map[string]any) (any, error) {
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
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("youtube %s: unreadable answer: %w", what, err)
	}
	return doc, nil
}

const (
	nextSearch = "search:" // a token for the search call
	nextBrowse = "browse:" // a token for the browse call (a channel)
)

// Search returns the first page of videos for query.
func Search(ctx context.Context, query string) (Page, error) {
	doc, err := call(ctx, "search", "search", map[string]any{
		"query":  query,
		"params": "EgIQAQ==", // videos only: no channels, playlists or Shorts shelves
	})
	if err != nil {
		return Page{}, err
	}
	var p Page
	p.Videos, p.Next = collect(doc, "", "", dig(doc, "contents", "twoColumnSearchResultsRenderer", "primaryContents", "sectionListRenderer", "contents"))
	if p.Next != "" {
		p.Next = nextSearch + p.Next
	}
	return p, nil
}

// ErrNoChannel: the handle or link names no YouTube channel.
var ErrNoChannel = errors.New("no such channel")

// handleRe is a YouTube handle: 3-30 letters, digits, "_", "-" and ".".
var handleRe = regexp.MustCompile(`^@[\p{L}\p{N}_.-]{3,30}$`)

var channelURLRe = regexp.MustCompile(`^(?:https?://)?(?:www\.|m\.)?youtube\.com/(@[\p{L}\p{N}_.-]{3,30}|channel/UC[A-Za-z0-9_-]{22}|c/[\p{L}\p{N}_.-]{1,100}|user/[A-Za-z0-9_.-]{1,100})(?:[/?#].*)?$`)

// ChannelIDRe is a channel's id, as Video.ChannelID carries it.
var ChannelIDRe = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)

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
// "@handle words", or a channel link). For a channel, Page.Channel is never
// empty.
func Find(ctx context.Context, q string) (Page, error) {
	q = strings.TrimSpace(q)
	first, rest, _ := strings.Cut(q, " ")
	ref, ok := ChannelRef(first)
	if !ok {
		return Search(ctx, q)
	}
	p, err := Channel(ctx, ref, strings.TrimSpace(rest))
	if err == nil && p.Channel == "" {
		p.Channel = first
	}
	return p, err
}

// Channel returns the first page of the channel at ref (an address from
// ChannelRef): its newest uploads, or, with query, the channel's own search
// for it.
func Channel(ctx context.Context, ref, query string) (Page, error) {
	doc, err := call(ctx, "channel", "navigation/resolve_url", map[string]any{"url": ref})
	if err != nil {
		return Page{}, err
	}
	id, _ := dig(doc, "endpoint", "browseEndpoint", "browseId").(string)
	if !ChannelIDRe.MatchString(id) {
		return Page{}, fmt.Errorf("youtube channel: %w", ErrNoChannel)
	}
	in := map[string]any{"browseId": id, "params": "EgZ2aWRlb3PyBgQKAjoA"} // the Videos tab, newest first
	if query != "" {
		in = map[string]any{"browseId": id, "params": "EgZzZWFyY2jyBgQKAloA", "query": query} // the channel's search tab
	}
	if doc, err = call(ctx, "channel", "browse", in); err != nil {
		return Page{}, err
	}
	name, _ := dig(doc, "metadata", "channelMetadataRenderer", "title").(string)
	p := Page{Channel: strings.TrimSpace(name), ChannelID: id}
	p.Videos, p.Next = collect(doc, p.Channel, id, dig(doc, "contents", "twoColumnBrowseResultsRenderer", "tabs"))
	if p.Next != "" {
		p.Next = nextBrowse + p.Next
	}
	return p, nil
}

// More returns the page after p (p.Next must not be empty), keeping p's
// channel.
func More(ctx context.Context, p Page) (Page, error) {
	path, tok := "", ""
	switch {
	case strings.HasPrefix(p.Next, nextSearch):
		path, tok = "search", strings.TrimPrefix(p.Next, nextSearch)
	case strings.HasPrefix(p.Next, nextBrowse):
		path, tok = "browse", strings.TrimPrefix(p.Next, nextBrowse)
	default:
		return Page{}, errors.New("youtube: no next page")
	}
	doc, err := call(ctx, "more", path, map[string]any{"continuation": tok})
	if err != nil {
		return Page{}, err
	}
	// The new entries come as appended items, under one of two names.
	var items []any
	for _, k := range []string{"onResponseReceivedActions", "onResponseReceivedCommands"} {
		acts, _ := dig(doc, k).([]any)
		for _, a := range acts {
			if l, ok := dig(a, "appendContinuationItemsAction", "continuationItems").([]any); ok {
				items = append(items, l...)
			}
		}
	}
	next := Page{Channel: p.Channel, ChannelID: p.ChannelID}
	next.Videos, next.Next = collect(items, p.Channel, p.ChannelID, items)
	if next.Next != "" {
		next.Next = p.Next[:strings.Index(p.Next, ":")+1] + next.Next
	}
	return next, nil
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// collect finds every video entry, walking start first (arrays keep YouTube's
// order, Go maps don't) and the whole document only if start had none:
// YouTube moves the surrounding layout around, the entries themselves have
// been stable. Search uses "videoRenderer"; a channel's Videos tab uses
// "lockupViewModel", which carries no channel, so owner and ownerID fill it
// in. next is the last "load more" token in the list, "" if none.
func collect(doc any, owner, ownerID string, start any) (out []Video, next string) {
	seen := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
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
					ch, chID := text(r["ownerText"]), ""
					if s, _ := dig(firstRun(r["ownerText"]), "navigationEndpoint", "browseEndpoint", "browseId").(string); ChannelIDRe.MatchString(s) {
						chID = s
					}
					if ch == "" {
						ch, chID = owner, ownerID
					}
					out = append(out, Video{ID: id, Title: title, Channel: ch, ChannelID: chID, Length: length})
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
					out = append(out, Video{ID: id, Title: title, Channel: owner, ChannelID: ownerID, Length: length})
				}
				return
			}
			if r, ok := x["continuationItemRenderer"].(map[string]any); ok {
				if t, _ := dig(r, "continuationEndpoint", "continuationCommand", "token").(string); t != "" {
					next = t
				}
				return
			}
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(start)
	if len(out) == 0 {
		walk(doc)
		next = "" // a token found anywhere may belong to something else
	}
	return out, next
}

func firstRun(v any) any {
	runs, _ := dig(v, "runs").([]any)
	if len(runs) == 0 {
		return nil
	}
	return runs[0]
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
