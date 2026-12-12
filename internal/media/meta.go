package media

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Field is one tag a file can carry.
type Field uint8

const (
	TagTitle Field = iota
	TagArtist
	TagAlbum
	TagAlbumArtist
	TagGenre
	TagYear
	TagTrack
	TagComment
	numFields
)

// Fields lists every tag field in the order the UI shows them.
func Fields() []Field {
	return []Field{TagTitle, TagArtist, TagAlbum, TagAlbumArtist, TagGenre, TagYear, TagTrack, TagComment}
}

// Label is the field's name as the UI shows it.
func (f Field) Label() string {
	switch f {
	case TagTitle:
		return "Title"
	case TagArtist:
		return "Artist"
	case TagAlbum:
		return "Album"
	case TagAlbumArtist:
		return "Album artist"
	case TagGenre:
		return "Genre"
	case TagYear:
		return "Year"
	case TagTrack:
		return "Track"
	case TagComment:
		return "Comment"
	}
	return "?"
}

// Key is the field's name in an ffmpeg metadata file.
func (f Field) Key() string {
	switch f {
	case TagTitle:
		return "title"
	case TagArtist:
		return "artist"
	case TagAlbum:
		return "album"
	case TagAlbumArtist:
		return "album_artist"
	case TagGenre:
		return "genre"
	case TagYear:
		return "date"
	case TagTrack:
		return "track"
	case TagComment:
		return "comment"
	}
	return ""
}

// Chapter is a named point in the video. It ends where the next chapter
// starts, and the last one at the end of the video.
type Chapter struct {
	Start time.Duration
	Title string
}

// Meta is what the user wants written into a file besides its streams.
type Meta struct {
	Title, Artist, Album, AlbumArtist, Genre string
	Year                                     string // YYYY or YYYY-MM-DD
	Track                                    string // N or N/M
	Comment                                  string

	Chapters []Chapter
	Cover    bool // embed the video's picture as cover art
}

// Ptr is the text of a tag field, to read or to edit.
func (m *Meta) Ptr(f Field) *string {
	switch f {
	case TagTitle:
		return &m.Title
	case TagArtist:
		return &m.Artist
	case TagAlbum:
		return &m.Album
	case TagAlbumArtist:
		return &m.AlbumArtist
	case TagGenre:
		return &m.Genre
	case TagYear:
		return &m.Year
	case TagTrack:
		return &m.Track
	case TagComment:
		return &m.Comment
	}
	return new(string)
}

// Get is the text of a tag field.
func (m Meta) Get(f Field) string { return *m.Ptr(f) }

// ChapterEnd is where chapter i ends: where the next one starts, or at the
// end of the video. Without a known duration the last chapter gets a second.
func (m Meta) ChapterEnd(i int, duration time.Duration) time.Duration {
	if i+1 < len(m.Chapters) {
		return m.Chapters[i+1].Start
	}
	if s := m.Chapters[i].Start; duration <= s {
		return s + time.Second
	}
	return duration
}

// Support is what a container can hold of a Meta. It is what ffmpeg
// really writes and ffprobe reads back (see the round-trip test of the
// engine), not what the format is said to allow.
type Support struct {
	fields   uint16
	Chapters bool
	Cover    bool
	// ChapterStep is the unit chapter starts are kept in when it is
	// coarser than a millisecond: ffmpeg writes the starts of Ogg chapters
	// with their seconds rounded up from half a second on, so they are
	// cut to whole seconds before they get there.
	ChapterStep time.Duration
}

// Has reports whether the container keeps tag field f.
func (s Support) Has(f Field) bool { return s.fields&(1<<f) != 0 }

// Any reports whether the container keeps anything of a Meta.
func (s Support) Any() bool { return s.fields != 0 || s.Chapters || s.Cover }

func support(chapters, cover bool, skip ...Field) Support {
	s := Support{fields: 1<<numFields - 1, Chapters: chapters, Cover: cover}
	for _, f := range skip {
		s.fields &^= 1 << f
	}
	return s
}

// MetaSupport says which tags, whether chapters and whether a cover the
// container keeps. WAV keeps its tags in a LIST chunk without album
// artist; QuickTime has no album artist or track number; WebM and the Ogg
// formats have nowhere to put a picture that ffmpeg writes; FLAC has no
// chapters; Matroska takes the cover as an attachment.
func (c Container) MetaSupport() Support {
	switch c {
	case MP4, MKV, M4A, MP3File:
		return support(true, true)
	case WebM:
		return support(true, false)
	case OpusOgg, OGG:
		s := support(true, false)
		s.ChapterStep = time.Second
		return s
	case MOV:
		return support(true, false, TagAlbumArtist, TagTrack)
	case FLACF:
		return support(false, true)
	case WAV:
		return support(false, false, TagAlbumArtist)
	}
	return Support{}
}

// shortName is the container's name in a sentence.
func (c Container) shortName() string {
	switch c {
	case WebM:
		return "WebM"
	case OpusOgg:
		return "Opus"
	}
	return strings.ToUpper(string(c))
}

// Drops says, in a sentence for the user, what the container leaves out
// of a Meta: "WAV keeps no album artist, chapters or cover." It is "" when
// the container keeps all of it.
func (c Container) Drops() string {
	s := c.MetaSupport()
	var lost []string
	for _, f := range Fields() {
		if !s.Has(f) {
			lost = append(lost, strings.ToLower(f.Label()))
		}
	}
	if !s.Chapters {
		lost = append(lost, "chapters")
	}
	if !s.Cover {
		lost = append(lost, "cover")
	}
	switch len(lost) {
	case 0:
		return ""
	case 1:
		return c.shortName() + " keeps no " + lost[0] + "."
	}
	return c.shortName() + " keeps no " + strings.Join(lost[:len(lost)-1], ", ") + " or " + lost[len(lost)-1] + "."
}

// For is the part of m container c keeps.
func (m Meta) For(c Container) Meta {
	s := c.MetaSupport()
	var out Meta
	for _, f := range Fields() {
		if s.Has(f) {
			*out.Ptr(f) = m.Get(f)
		}
	}
	if s.Chapters {
		out.Chapters = slices.Clone(m.Chapters)
		if s.ChapterStep > 0 {
			for i := range out.Chapters {
				out.Chapters[i].Start = out.Chapters[i].Start.Truncate(s.ChapterStep)
			}
		}
	}
	out.Cover = m.Cover && s.Cover
	return out
}

// DefaultMeta is what a video's tags start as: what the source knows.
func DefaultMeta(in *Info) Meta {
	if in == nil {
		return Meta{}
	}
	m := Meta{Title: in.Track, Artist: in.Artist, Album: in.Album, Genre: in.Genre,
		Comment: in.URL, Chapters: slices.Clone(in.Chapters), Cover: in.Cover != ""}
	if m.Title == "" {
		m.Title = in.Title
	}
	if m.Artist == "" {
		m.Artist = in.Uploader
	}
	switch {
	case in.ReleaseYear > 0:
		m.Year = strconv.Itoa(in.ReleaseYear)
	case len(in.UploadDate) >= 4:
		m.Year = in.UploadDate[:4]
	}
	return m
}

// normalize trims the text and names untitled chapters. It reports a
// problem with what the outputs (their support in union) can keep.
func (m Meta) normalize(duration time.Duration, union Support) (Meta, error) {
	for _, f := range Fields() {
		p := m.Ptr(f)
		*p = strings.TrimSpace(*p)
	}
	if union.Has(TagYear) && m.Year != "" && !validYear(m.Year) {
		return m, errors.New("The year must be like 2024 or 2024-05-17.")
	}
	if union.Has(TagTrack) && m.Track != "" && !validTrack(m.Track) {
		return m, errors.New("The track must be a number like 3, or 3/12.")
	}
	m.Chapters = slices.Clone(m.Chapters)
	for i := range m.Chapters {
		c := &m.Chapters[i]
		if c.Title = strings.TrimSpace(c.Title); c.Title == "" {
			c.Title = "Chapter " + strconv.Itoa(i+1)
		}
		if !union.Chapters {
			continue
		}
		switch {
		case c.Start < 0:
			return m, fmt.Errorf("Chapter %d can't start before the video does.", i+1)
		case i > 0 && c.Start <= m.Chapters[i-1].Start:
			return m, fmt.Errorf("Chapter %d must start after chapter %d (%s).", i+1, i, clockText(m.Chapters[i-1].Start))
		case duration > 0 && c.Start >= duration:
			return m, fmt.Errorf("Chapter %d starts at %s, but the video ends at %s.", i+1, clockText(c.Start), clockText(duration))
		}
	}
	return m, nil
}

func validYear(s string) bool {
	if len(s) == 4 {
		return allDigits(s)
	}
	if len(s) == 10 {
		_, err := time.Parse("2006-01-02", s)
		return err == nil
	}
	return false
}

func validTrack(s string) bool {
	n, total, slash := strings.Cut(s, "/")
	return allDigits(n) && (!slash || allDigits(total)) && len(s) <= 12
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ParseClock reads a time as people write it: "1:02:03", "2:03", "45" or
// "1:02.5" (hours, minutes and seconds, the seconds with a fraction).
func ParseClock(s string) (time.Duration, error) {
	bad := errors.New("Enter a time like 1:02:03, 2:03 or 45.")
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) > 3 {
		return 0, bad
	}
	var total float64
	for i, p := range parts {
		last := i == len(parts)-1
		digits := p
		if last {
			digits, _, _ = strings.Cut(p, ".")
		}
		if !allDigits(digits) || len(p) > 12 {
			return 0, bad
		}
		if !last && strings.Contains(p, ".") {
			return 0, bad
		}
		v, err := strconv.ParseFloat(p, 64)
		if err != nil || (i > 0 && v >= 60) {
			return 0, bad
		}
		total = total*60 + v
	}
	return time.Duration(math.Round(total*1000)) * time.Millisecond, nil
}

// clockText is a time in a sentence: FormatClock, with "0:" before
// seconds alone, as "0:19".
func clockText(d time.Duration) string {
	if d >= 0 && d < time.Minute {
		return "0:" + FormatClock(d + time.Minute)[2:] // "1:19" without its minute
	}
	return FormatClock(d)
}

// FormatClock writes a time in the shortest form ParseClock reads: "45",
// "2:03", "1:02:03", "1:02.5".
func FormatClock(d time.Duration) string {
	ms := max(d.Milliseconds(), 0)
	h, m, s, frac := ms/3600000, ms/60000%60, ms/1000%60, ms%1000
	sec := fmt.Sprintf("%02d", s)
	if frac != 0 {
		sec += strings.TrimRight(fmt.Sprintf(".%03d", frac), "0")
	}
	switch {
	case h > 0:
		return fmt.Sprintf("%d:%02d:%s", h, m, sec)
	case m > 0:
		return fmt.Sprintf("%d:%s", m, sec)
	}
	if sec[0] == '0' { // "05" is "5", and "00.5" is "0.5"
		sec = sec[1:]
		if sec == "" || sec[0] == '.' {
			sec = "0" + sec
		}
	}
	return sec
}
