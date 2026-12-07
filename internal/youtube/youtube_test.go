package youtube

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const answer = `{"contents":{"twoColumnSearchResultsRenderer":{"primaryContents":{"sectionListRenderer":{"contents":[
{"itemSectionRenderer":{"contents":[
 {"adSlotRenderer":{}},
 {"videoRenderer":{"videoId":"aaaaaaaaaa1","title":{"runs":[{"text":"First "},{"text":"video"}]},"ownerText":{"runs":[{"text":"Chan A","navigationEndpoint":{"browseEndpoint":{"browseId":"UCaaaaaaaaaaaaaaaaaaaaaa"}}}]},"lengthText":{"simpleText":"12:34"}}},
 {"videoRenderer":{"videoId":"bbbbbbbbbb2","title":{"runs":[{"text":"A live one"}]},"ownerText":{"runs":[{"text":"Chan B","navigationEndpoint":{"browseEndpoint":{"browseId":"not a channel"}}}]}}},
 {"videoRenderer":{"videoId":"aaaaaaaaaa1","title":{"runs":[{"text":"Duplicate"}]}}},
 {"videoRenderer":{"videoId":"bad id","title":{"runs":[{"text":"Bad"}]}}},
 {"videoRenderer":{"videoId":"cccccccccc3","title":{"simpleText":"Third"},"lengthText":{"simpleText":"1:00:00"}}}
]}},
{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"SEARCH-PAGE-2"}}}}
]}}}}}`

// The next page of a search: appended items, and no further page.
const answer2 = `{"onResponseReceivedCommands":[{"appendContinuationItemsAction":{"continuationItems":[
{"itemSectionRenderer":{"contents":[
 {"videoRenderer":{"videoId":"dddddddddd4","title":{"simpleText":"Fourth"},"ownerText":{"runs":[{"text":"Chan D"}]},"lengthText":{"simpleText":"4:00"}}}
]}}]}}]}`

// fake answers InnerTube calls by path and keeps each request's body.
func fake(t *testing.T, answer func(path, body string) (int, string)) *[]string {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 4096)
		n, _ := r.Body.Read(b)
		calls = append(calls, r.URL.Path+" "+string(b[:n]))
		code, out := answer(r.URL.Path, string(b[:n]))
		w.WriteHeader(code)
		_, _ = w.Write([]byte(out))
	}))
	old := Base
	Base = srv.URL + "/"
	t.Cleanup(func() { Base = old; srv.Close() })
	return &calls
}

func TestSearch(t *testing.T) {
	calls := fake(t, func(path, body string) (int, string) {
		if strings.Contains(body, `"continuation":"SEARCH-PAGE-2"`) {
			return 200, answer2
		}
		return 200, answer
	})
	p, err := Search(context.Background(), `lofi "music"`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Video{
		{ID: "aaaaaaaaaa1", Title: "First video", Channel: "Chan A", ChannelID: "UCaaaaaaaaaaaaaaaaaaaaaa", Length: "12:34"},
		{ID: "bbbbbbbbbb2", Title: "A live one", Channel: "Chan B", Length: "LIVE"},
		{ID: "cccccccccc3", Title: "Third", Length: "1:00:00"},
	}
	if len(p.Videos) != len(want) || p.Channel != "" {
		t.Fatalf("got %+v", p)
	}
	for i := range want {
		if p.Videos[i] != want[i] {
			t.Errorf("video %d = %+v, want %+v", i, p.Videos[i], want[i])
		}
	}
	if want := `"query":"lofi \"music\""`; !strings.Contains((*calls)[0], want) {
		t.Errorf("request %s lacks %s", (*calls)[0], want)
	}
	if p.Next != "search:SEARCH-PAGE-2" {
		t.Errorf("next = %q", p.Next)
	}

	p, err = More(context.Background(), p)
	if err != nil || len(p.Videos) != 1 || p.Videos[0].Title != "Fourth" || p.Next != "" {
		t.Errorf("page 2 = %+v %v", p, err)
	}
	if !strings.HasSuffix(strings.Fields((*calls)[1])[0], "/search") {
		t.Errorf("page 2 asked %s", (*calls)[1])
	}
	if _, err := More(context.Background(), p); err == nil {
		t.Error("More past the last page should fail")
	}
}

const resolved = `{"endpoint":{"browseEndpoint":{"browseId":"UCxxxxxxxxxxxxxxxxxxxxxx"}}}`

// A channel's Videos tab: lockups, the channel name only in the metadata.
const videosTab = `{"metadata":{"channelMetadataRenderer":{"title":" Chan A "}},
"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[
 {"tabRenderer":{"title":"Home"}},
 {"tabRenderer":{"title":"Videos","selected":true,"content":{"richGridRenderer":{"contents":[
  {"richItemRenderer":{"content":{"lockupViewModel":{"contentId":"aaaaaaaaaa1","contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
   "contentImage":{"thumbnailViewModel":{"overlays":[{"thumbnailBottomOverlayViewModel":{"badges":[{"thumbnailBadgeViewModel":{"text":"15:17"}}]}}]}},
   "metadata":{"lockupMetadataViewModel":{"title":{"content":"Newest"}}}}}}},
  {"richItemRenderer":{"content":{"lockupViewModel":{"contentId":"PLxxxxxxxxx","contentType":"LOCKUP_CONTENT_TYPE_PLAYLIST",
   "metadata":{"lockupMetadataViewModel":{"title":{"content":"A playlist"}}}}}}},
  {"richItemRenderer":{"content":{"lockupViewModel":{"contentId":"bbbbbbbbbb2","contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
   "metadata":{"lockupMetadataViewModel":{"title":{"content":"Streaming now"}}}}}}},
  {"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"VIDEOS-PAGE-2"}}}}
 ]}}}}
]}}}`

const videosTab2 = `{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[
  {"richItemRenderer":{"content":{"lockupViewModel":{"contentId":"cccccccccc3","contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
   "metadata":{"lockupMetadataViewModel":{"title":{"content":"Older"}}}}}}},
  {"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"VIDEOS-PAGE-3"}}}}
]}}]}`

func TestChannel(t *testing.T) {
	calls := fake(t, func(path, body string) (int, string) {
		switch {
		case strings.Contains(body, "@nobody"):
			return http.StatusNotFound, "{}"
		case strings.HasSuffix(path, "/navigation/resolve_url"):
			return 200, resolved
		case strings.Contains(body, "VIDEOS-PAGE-2"):
			return 200, videosTab2
		case strings.Contains(body, `"query"`):
			return 200, `{"metadata":{"channelMetadataRenderer":{"title":"Chan A"}},` + answer[1:]
		}
		return 200, videosTab
	})

	p, err := Find(context.Background(), "https://www.youtube.com/@chana/videos")
	if err != nil {
		t.Fatal(err)
	}
	id := "UCxxxxxxxxxxxxxxxxxxxxxx"
	want := []Video{{"aaaaaaaaaa1", "Newest", "Chan A", id, "15:17"}, {"bbbbbbbbbb2", "Streaming now", "Chan A", id, "LIVE"}}
	if p.Channel != "Chan A" || p.ChannelID != id || len(p.Videos) != 2 || p.Videos[0] != want[0] || p.Videos[1] != want[1] || p.Next != "browse:VIDEOS-PAGE-2" {
		t.Errorf("got %+v", p)
	}
	if len(*calls) != 2 || !strings.Contains((*calls)[0], `"url":"https://www.youtube.com/@chana"`) || !strings.Contains((*calls)[1], `"browseId":"`+id+`"`) {
		t.Errorf("calls = %q", *calls)
	}

	p, err = More(context.Background(), p)
	if err != nil || len(p.Videos) != 1 || p.Videos[0] != (Video{"cccccccccc3", "Older", "Chan A", id, "LIVE"}) || p.Next != "browse:VIDEOS-PAGE-3" || p.Channel != "Chan A" {
		t.Errorf("page 2 = %+v %v", p, err)
	}
	if !strings.HasSuffix(strings.Fields((*calls)[2])[0], "/browse") {
		t.Errorf("page 2 asked %s", (*calls)[2])
	}

	if p, err := Find(context.Background(), "@chana first"); err != nil || len(p.Videos) != 3 || p.Videos[0].Title != "First video" || p.Channel != "Chan A" {
		t.Errorf("channel search: %+v %v", p, err)
	}
	if _, err := Find(context.Background(), "@nobody"); !errors.Is(err, ErrNoChannel) {
		t.Errorf("unknown channel: %v", err)
	}
}

func TestChannelRef(t *testing.T) {
	for in, want := range map[string]string{
		"@mkbhd":                                "https://www.youtube.com/@mkbhd",
		" @waitwhat.yt7 ":                       "https://www.youtube.com/@waitwhat.yt7",
		"https://www.youtube.com/@mkbhd/videos": "https://www.youtube.com/@mkbhd",
		"youtube.com/@Монгол_TV?si=x":           "https://www.youtube.com/@Монгол_TV",
		"https://m.youtube.com/channel/UCBJycsmduvYEL83R_U4JriQ": "https://www.youtube.com/channel/UCBJycsmduvYEL83R_U4JriQ",
		"https://www.youtube.com/c/LinusTechTips":                "https://www.youtube.com/c/LinusTechTips",
		"https://www.youtube.com/user/pewdiepie":                 "https://www.youtube.com/user/pewdiepie",
		"lofi music":                                             "",
		"@a":                                                     "",
		"https://youtu.be/dQw4w9WgXcQ":                           "",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":            "",
		"https://evil.example/@mkbhd":                            "",
		"https://www.youtube.com.evil.example/@x1":               "",
	} {
		got, _ := ChannelRef(in)
		if got != want {
			t.Errorf("ChannelRef(%q) = %q, want %q", in, got, want)
		}
	}
}
