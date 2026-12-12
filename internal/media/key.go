package media

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Key names what a request downloads and writes: the video, the streams,
// the containers, the codecs, the tags and where the files go. Two requests
// with one key make the same files, so a program can tell the user they
// asked for a download they already have.
func (r Request) Key() string {
	if r.Info == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%q %q|%d|%q %q|%q %q|%q %q|%q|%q",
		r.Info.Source, r.Info.ID, r.Mode, r.Video, r.Audio,
		r.VideoContainer, r.AudioContainer, r.VideoCodec, r.AudioCodec,
		filepath.Clean(r.Dir), strings.TrimSpace(r.Name))
	if m := r.Meta; m != nil {
		fmt.Fprintf(&b, "|meta %q %q %q %q %q %q %q %q %t", m.Title, m.Artist, m.Album, m.AlbumArtist,
			m.Genre, m.Year, m.Track, m.Comment, m.Cover)
		for _, c := range m.Chapters {
			fmt.Fprintf(&b, "|%d %q", c.Start, c.Title)
		}
	}
	return b.String()
}
