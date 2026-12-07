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
 {"videoRenderer":{"videoId":"aaaaaaaaaa1","title":{"runs":[{"text":"First "},{"text":"video"}]},"ownerText":{"runs":[{"text":"Chan A"}]},"lengthText":{"simpleText":"12:34"}}},
 {"videoRenderer":{"videoId":"bbbbbbbbbb2","title":{"runs":[{"text":"A live one"}]},"ownerText":{"runs":[{"text":"Chan B"}]}}},
 {"videoRenderer":{"videoId":"aaaaaaaaaa1","title":{"runs":[{"text":"Duplicate"}]}}},
 {"videoRenderer":{"videoId":"bad id","title":{"runs":[{"text":"Bad"}]}}},
 {"videoRenderer":{"videoId":"cccccccccc3","title":{"simpleText":"Third"},"lengthText":{"simpleText":"1:00:00"}}}
]}}]}}}}}`

func TestSearch(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1024)
		n, _ := r.Body.Read(b)
		got = string(b[:n])
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	old := Base
	Base = srv.URL + "/"
	defer func() { Base = old }()

	vs, err := Search(context.Background(), `lofi "music"`, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []Video{
		{"aaaaaaaaaa1", "First video", "Chan A", "12:34"},
		{"bbbbbbbbbb2", "A live one", "Chan B", "LIVE"},
		{"cccccccccc3", "Third", "", "1:00:00"},
	}
	if len(vs) != len(want) {
		t.Fatalf("got %d videos: %+v", len(vs), vs)
	}
	for i := range want {
		if vs[i] != want[i] {
			t.Errorf("video %d = %+v, want %+v", i, vs[i], want[i])
		}
	}
	if want := `"query":"lofi \"music\""`; !contains(got, want) {
		t.Errorf("request %s lacks %s", got, want)
	}
	if vs, _ := Search(context.Background(), "x", 2); len(vs) != 2 {
		t.Errorf("limit 2 gave %d", len(vs))
	}
}

const resolved = `{"endpoint":{"browseEndpoint":{"browseId":"UCxxxxxxxxxxxxxxxxxxxxxx"}}}`

// A channel's Videos tab: lockups, the channel name only in the metadata.
const videosTab = `{"metadata":{"channelMetadataRenderer":{"title":"Chan A"}},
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
  {"continuationItemRenderer":{}}
 ]}}}}
]}}}`

func TestChannel(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 2048)
		n, _ := r.Body.Read(b)
		calls = append(calls, r.URL.Path+" "+string(b[:n]))
		switch {
		case strings.Contains(string(b[:n]), "@nobody"):
			w.WriteHeader(http.StatusNotFound)
		case strings.HasSuffix(r.URL.Path, "/navigation/resolve_url"):
			_, _ = w.Write([]byte(resolved))
		case strings.Contains(string(b[:n]), `"query"`):
			_, _ = w.Write([]byte(`{"metadata":{"channelMetadataRenderer":{"title":"Chan A"}},` + answer[1:]))
		default:
			_, _ = w.Write([]byte(videosTab))
		}
	}))
	defer srv.Close()
	old := Base
	Base = srv.URL + "/"
	defer func() { Base = old }()

	name, vs, err := Channel(context.Background(), "https://www.youtube.com/@chana", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []Video{{"aaaaaaaaaa1", "Newest", "Chan A", "15:17"}, {"bbbbbbbbbb2", "Streaming now", "Chan A", "LIVE"}}
	if name != "Chan A" || len(vs) != 2 || vs[0] != want[0] || vs[1] != want[1] {
		t.Errorf("got %q %+v", name, vs)
	}
	if len(calls) != 2 || !strings.Contains(calls[0], `"url":"https://www.youtube.com/@chana"`) || !strings.Contains(calls[1], `"browseId":"UCxxxxxxxxxxxxxxxxxxxxxx"`) {
		t.Errorf("calls = %q", calls)
	}

	if _, vs, err := Channel(context.Background(), "https://www.youtube.com/@chana", "first", 5); err != nil || len(vs) != 3 || vs[0].Title != "First video" {
		t.Errorf("channel search: %+v %v", vs, err)
	}
	if _, _, err := Channel(context.Background(), "https://www.youtube.com/@nobody", "", 5); !errors.Is(err, ErrNoChannel) {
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

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
