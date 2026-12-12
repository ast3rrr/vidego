package media

import (
	"testing"
	"time"
)

func TestRequestKey(t *testing.T) {
	in := &Info{Source: "youtube", ID: "abc"}
	base := Request{Info: in, Mode: Muxed, Video: "137", Audio: "140", VideoContainer: MP4,
		AudioContainer: M4A, VideoCodec: Copy, AudioCodec: Copy, Dir: "/tmp/dl", Name: "Me at the zoo"}
	if base.Key() != base.Key() || base.Key() == "" {
		t.Fatal("a request's key is not stable")
	}
	if (Request{}).Key() != "" {
		t.Error("a request without a video has a key")
	}
	// The same download, said differently.
	same := base
	same.Info = &Info{Source: "youtube", ID: "abc", Title: "another fetch"}
	same.Dir, same.Name = "/tmp/dl/", " Me at the zoo "
	if same.Key() != base.Key() {
		t.Errorf("the same download has another key:\n%s\n%s", same.Key(), base.Key())
	}
	// Anything that changes the files changes the key.
	meta := &Meta{Title: "x", Chapters: []Chapter{{Start: time.Second, Title: "a"}}}
	for name, change := range map[string]func(r *Request){
		"video":     func(r *Request) { r.Info = &Info{Source: "youtube", ID: "def"} },
		"mode":      func(r *Request) { r.Mode = Separate },
		"format":    func(r *Request) { r.Video = "248" },
		"audio":     func(r *Request) { r.Audio = "251" },
		"container": func(r *Request) { r.VideoContainer = MKV },
		"codec":     func(r *Request) { r.VideoCodec = H264 },
		"folder":    func(r *Request) { r.Dir = "/tmp/other" },
		"name":      func(r *Request) { r.Name = "zoo" },
		"tags":      func(r *Request) { r.Meta = meta },
		"chapter": func(r *Request) {
			m := *meta
			m.Chapters = []Chapter{{Start: 2 * time.Second, Title: "a"}}
			r.Meta = &m
		},
	} {
		r := base
		if name == "chapter" {
			r.Meta = meta
			base := r.Key()
			change(&r)
			if r.Key() == base {
				t.Errorf("%s: the key did not change", name)
			}
			continue
		}
		change(&r)
		if r.Key() == base.Key() {
			t.Errorf("%s: the key did not change", name)
		}
	}
}
