package media

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// NewPlan checks a request and says how to carry it out. Its errors are
// written for the user.
func NewPlan(r Request) (Plan, error) {
	if r.Info == nil {
		return Plan{}, errors.New("Nothing loaded yet.")
	}
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return Plan{}, errors.New("Enter a file name.")
	}
	if name != SafeName(name) {
		return Plan{}, errors.New(`The file name can't contain / \ : * ? " < > |.`)
	}
	if r.Dir == "" {
		return Plan{}, errors.New("Choose a folder.")
	}

	var v, a Format
	var ok bool
	if r.Mode.WantsVideo() {
		if v, ok = r.Info.Format(r.Video); !ok || !v.HasVideo() {
			return Plan{}, errors.New("Choose a video quality.")
		}
	}
	if r.Mode.WantsAudio() {
		if r.Mode == Muxed && r.Audio == "" && v.HasAudio() {
			a = v // the video's own sound
		} else if a, ok = r.Info.Format(r.Audio); !ok || !a.HasAudio() {
			return Plan{}, errors.New("Choose an audio quality.")
		}
	}

	vcodec, acodec := r.VideoCodec, r.AudioCodec
	if vcodec == "" {
		vcodec = Copy
	}
	if acodec == "" {
		acodec = Copy
	}
	base := filepath.Join(r.Dir, name)

	var p Plan
	switch r.Mode {
	case Muxed, VideoOnly, Separate:
		c := r.VideoContainer
		if !c.IsVideo() {
			return Plan{}, errors.New("Choose a video container.")
		}
		out := Output{Path: base + "." + c.Ext(), Container: c,
			Video: &Track{Format: v.ID, From: v.VCodec, Codec: vcodec}}
		if r.Mode == Muxed {
			out.Audio = &Track{Format: a.ID, From: a.ACodec, Codec: acodec}
		}
		if err := check(out); err != nil {
			return Plan{}, err
		}
		p.Fetch = append(p.Fetch, v.ID)
		p.Outputs = append(p.Outputs, out)
	}
	switch r.Mode {
	case Separate, AudioOnly:
		c := r.AudioContainer
		if !c.IsAudio() {
			return Plan{}, errors.New("Choose an audio container.")
		}
		path := base + "." + c.Ext()
		if len(p.Outputs) > 0 && p.Outputs[0].Path == path { // video and audio both WebM
			path = base + " (audio)." + c.Ext()
		}
		out := Output{Path: path, Container: c,
			Audio: &Track{Format: a.ID, From: a.ACodec, Codec: acodec}}
		if err := check(out); err != nil {
			return Plan{}, err
		}
		p.Outputs = append(p.Outputs, out)
	}
	if r.Mode.WantsAudio() && (len(p.Fetch) == 0 || p.Fetch[0] != a.ID) {
		p.Fetch = append(p.Fetch, a.ID)
	}
	if r.Meta != nil {
		var union Support
		for _, o := range p.Outputs {
			s := o.Container.MetaSupport()
			union.fields |= s.fields
			union.Chapters = union.Chapters || s.Chapters
		}
		m, err := r.Meta.normalize(r.Info.Duration, union)
		if err != nil {
			return Plan{}, err
		}
		for i := range p.Outputs {
			f := m.For(p.Outputs[i].Container)
			p.Outputs[i].Meta = &f
		}
	}
	return p, nil
}

// Direct reports whether the output is one downloaded stream saved as it
// is, which needs no ffmpeg: every track is copied from the same format,
// the format holds nothing else, the container is the one it comes in, and
// there are no tags to write.
func (o Output) Direct(in *Info) bool { return o.Meta == nil && o.asServed(in) }

// asServed is Direct without regard to what is to be written into the file.
func (o Output) asServed(in *Info) bool {
	var id string
	for _, t := range []*Track{o.Video, o.Audio} {
		if t == nil {
			continue
		}
		if t.NeedsEncode() || id != "" && t.Format != id {
			return false
		}
		id = t.Format
	}
	f, ok := in.Format(id)
	return ok && f.HasVideo() == (o.Video != nil) && f.HasAudio() == (o.Audio != nil) &&
		strings.EqualFold(f.Ext, o.Container.Ext())
}

// NeedsFFmpeg reports whether writing the plan's files needs ffmpeg and,
// if it does, why, in a sentence for the user.
func (p Plan) NeedsFFmpeg(in *Info) (bool, string) {
	for _, o := range p.Outputs {
		if o.Direct(in) {
			continue
		}
		v, a := o.Video, o.Audio
		switch {
		case v != nil && a != nil && v.Format != a.Format:
			return true, "Combining video and audio into one file needs ffmpeg."
		case v.NeedsEncode() || a.NeedsEncode():
			t := v
			if !t.NeedsEncode() {
				t = a
			}
			return true, "Converting to " + t.Codec.Label() + " needs ffmpeg."
		}
		t := v
		if t == nil {
			t = a
		}
		f, _ := in.Format(t.Format)
		if v != nil && a == nil && f.HasAudio() {
			return true, "Removing the sound from this format needs ffmpeg."
		}
		if o.asServed(in) {
			return true, "Writing tags needs ffmpeg."
		}
		return true, "Saving as " + o.Container.Label() + " needs ffmpeg. This stream comes as " +
			strings.ToUpper(f.Ext) + "."
	}
	return false, ""
}

// check reports a track the container cannot hold.
func check(o Output) error {
	for _, t := range []*Track{o.Video, o.Audio} {
		if t == nil {
			continue
		}
		if !o.Container.Accepts(t.Result()) {
			if t.Codec == Copy {
				return fmt.Errorf("%s can't hold %s without re-encoding. Pick another container, or a codec to convert to.",
					o.Container.Label(), t.From.Label())
			}
			return fmt.Errorf("%s can't hold %s.", o.Container.Label(), t.Codec.Label())
		}
	}
	return nil
}

// VideoChoices lists the formats with video worth offering, best first:
// by height, then frame rate, then codec (AV1, VP9, H.265, H.264), then
// bitrate. Of formats alike in all but bitrate and protocol it keeps one,
// preferring a direct download over a segmented stream and a known size.
func VideoChoices(in *Info) []Format {
	return choose(in, Format.HasVideo, videoKey, videoLess)
}

// AudioChoices lists the audio-only formats worth offering, best first by
// bitrate; formats with video are left out.
func AudioChoices(in *Info) []Format {
	audio := func(f Format) bool { return f.HasAudio() && !f.HasVideo() }
	return choose(in, audio, audioKey, audioLess)
}

func choose(in *Info, keep func(Format) bool, key func(Format) string, less func(a, b Format) bool) []Format {
	if in == nil {
		return nil
	}
	best := map[string]int{}
	var out []Format
	for _, f := range in.Formats {
		if !keep(f) {
			continue
		}
		k := key(f)
		if i, ok := best[k]; ok {
			if better(f, out[i]) {
				out[i] = f
			}
			continue
		}
		best[k] = len(out)
		out = append(out, f)
	}
	// Insertion sort: lists are short and it keeps the order stable.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && less(out[j], out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// better picks between two formats that show the same choice.
func better(f, cur Format) bool {
	if (f.Size > 0) != (cur.Size > 0) {
		return f.Size > 0
	}
	drc := func(x Format) bool { return strings.Contains(strings.ToLower(x.Note), "drc") }
	if drc(f) != drc(cur) {
		return !drc(f)
	}
	return f.Bitrate > cur.Bitrate
}

func videoKey(f Format) string {
	return fmt.Sprintf("%d|%d|%s|%t|%t", f.Height, int(f.FPS+0.5), f.VCodec, f.HDR, f.HasAudio())
}

func audioKey(f Format) string {
	return fmt.Sprintf("%d|%s|%s", int(f.Bitrate/16+0.5), f.ACodec, f.Language)
}

var codecRank = map[Codec]int{AV1: 4, VP9: 3, H265: 2, H264: 1, Opus: 2, AAC: 1}

func videoLess(a, b Format) bool {
	if a.Height != b.Height {
		return a.Height > b.Height
	}
	if int(a.FPS+0.5) != int(b.FPS+0.5) {
		return a.FPS > b.FPS
	}
	if a.HasAudio() != b.HasAudio() {
		return !a.HasAudio()
	}
	if codecRank[a.VCodec] != codecRank[b.VCodec] {
		return codecRank[a.VCodec] > codecRank[b.VCodec]
	}
	return a.Bitrate > b.Bitrate
}

func audioLess(a, b Format) bool {
	if int(a.Bitrate+0.5) != int(b.Bitrate+0.5) {
		return a.Bitrate > b.Bitrate
	}
	return codecRank[a.ACodec] > codecRank[b.ACodec]
}

// Label describes a format for a picker: "1080p60 · AV1 · 45.1 MB" or
// "128 kbps · AAC · 3.2 MB".
func Label(f Format) string {
	var parts []string
	if f.HasVideo() {
		q := fmt.Sprintf("%dp", f.Height)
		if f.Height == 0 {
			q = fmt.Sprintf("%d×?", f.Width)
		}
		if fps := int(f.FPS + 0.5); fps > 30 {
			q += fmt.Sprint(fps)
		}
		if f.HDR {
			q += " HDR"
		}
		parts = append(parts, q, f.VCodec.Label())
		if f.HasAudio() {
			parts = append(parts, "with audio")
		}
	} else {
		parts = append(parts, fmt.Sprintf("%d kbps", int(f.Bitrate+0.5)), f.ACodec.Label())
		if f.Language != "" {
			parts = append(parts, f.Language)
		}
	}
	if f.Size > 0 {
		s := HumanSize(f.Size)
		if f.Approx {
			s = "≈" + s
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " · ")
}

// HumanSize writes a byte count in decimal units: "812 KB", "45.1 MB".
func HumanSize(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	if v >= 100 {
		return fmt.Sprintf("%.0f %cB", v, "KMGTPE"[exp])
	}
	return fmt.Sprintf("%.1f %cB", v, "KMGTPE"[exp])
}

// SafeName turns a title into a file name every desktop accepts: it
// replaces characters Windows or macOS forbid, drops control characters,
// collapses spaces, trims dots and spaces from the ends and keeps it under
// 180 bytes at a rune boundary.
func SafeName(title string) string {
	var b strings.Builder
	space := false
	for _, r := range title {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`/\:*?"<>|`, r):
			r = '-'
		}
		if r == ' ' || r == '\t' {
			if space {
				continue
			}
			space = true
			r = ' '
		} else {
			space = false
		}
		if b.Len()+len(string(r)) > 180 {
			break
		}
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), " .")
}

// Defaults picks what a freshly loaded video starts with: the best video
// and audio, in MP4 and M4A, kept as they are when those containers can
// hold them.
func Defaults(in *Info) Request {
	r := Request{Info: in, Mode: Muxed, VideoContainer: MP4, AudioContainer: M4A,
		VideoCodec: Copy, AudioCodec: Copy, Name: SafeName(in.Title)}
	if vs := VideoChoices(in); len(vs) > 0 {
		// The best video-only format, and at its height and frame rate an
		// H.264 one when there is: MP4 holds every codec, but players such
		// as QuickTime play only H.264 and H.265 everywhere.
		best := -1
		for i, f := range vs {
			if f.HasAudio() {
				continue
			}
			if best < 0 {
				best = i
			} else if f.Height != vs[best].Height || int(f.FPS+0.5) != int(vs[best].FPS+0.5) {
				break
			}
			if f.VCodec == H264 || f.VCodec == H265 {
				best = i
				break
			}
		}
		if best < 0 {
			best = 0
		}
		r.Video = vs[best].ID
	}
	as := AudioChoices(in)
	if len(as) > 0 {
		r.Audio = as[0].ID
		for _, f := range as { // M4A holds AAC as it is; prefer it at a tie in quality class
			if f.ACodec == AAC && f.Bitrate >= as[0].Bitrate*0.75 {
				r.Audio = f.ID
				break
			}
		}
	}
	if r.Name == "" {
		r.Name = "video"
	}
	return r
}
