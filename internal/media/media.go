// Package media holds the source-independent model of vidego: what a video
// offers (Info, Format), what the user asked for (Request), and the plan
// that turns one into files (Plan). It does no I/O.
package media

import (
	"strings"
	"time"
)

// Codec names a codec family, independent of the profile string a source
// reports ("avc1.4D401F" and "avc1.64002A" are both H264). Copy is not a
// codec but a target: keep the stream as it is.
type Codec string

const (
	Copy Codec = "copy"

	H264 Codec = "h264"
	H265 Codec = "h265"
	VP8  Codec = "vp8"
	VP9  Codec = "vp9"
	AV1  Codec = "av1"

	AAC    Codec = "aac"
	Opus   Codec = "opus"
	Vorbis Codec = "vorbis"
	MP3    Codec = "mp3"
	FLAC   Codec = "flac"
	AC3    Codec = "ac3"
	EAC3   Codec = "eac3"
	PCM    Codec = "pcm"
)

// ParseCodec normalizes a codec string as sources report it (RFC 6381
// names such as "avc1.4D400B", "vp09.00.10.08", "mp4a.40.2", or plain
// names such as "opus"). It returns "" for "none", "" and unknown codecs.
func ParseCodec(raw string) Codec {
	s := strings.ToLower(strings.TrimSpace(raw))
	family, _, _ := strings.Cut(s, ".")
	switch family {
	case "avc1", "avc3", "h264", "avc":
		return H264
	case "hev1", "hvc1", "h265", "hevc":
		return H265
	case "vp8", "vp08":
		return VP8
	case "vp9", "vp09":
		return VP9
	case "av01", "av1":
		return AV1
	case "mp4a", "aac":
		if s == "mp4a.40.34" || s == "mp4a.6b" || s == "mp4a.69" {
			return MP3
		}
		return AAC
	case "opus":
		return Opus
	case "vorbis":
		return Vorbis
	case "mp3":
		return MP3
	case "flac", "fla":
		return FLAC
	case "ac-3", "ac3":
		return AC3
	case "ec-3", "eac3":
		return EAC3
	case "pcm", "lpcm":
		return PCM
	}
	return ""
}

// IsVideo reports whether c is a video codec family.
func (c Codec) IsVideo() bool {
	switch c {
	case H264, H265, VP8, VP9, AV1:
		return true
	}
	return false
}

// IsAudio reports whether c is an audio codec family.
func (c Codec) IsAudio() bool {
	switch c {
	case AAC, Opus, Vorbis, MP3, FLAC, AC3, EAC3, PCM:
		return true
	}
	return false
}

// Label is the codec's name as the UI shows it.
func (c Codec) Label() string {
	switch c {
	case Copy:
		return "Original (no re-encode)"
	case H264:
		return "H.264"
	case H265:
		return "H.265 / HEVC"
	case VP8:
		return "VP8"
	case VP9:
		return "VP9"
	case AV1:
		return "AV1"
	case AAC:
		return "AAC"
	case Opus:
		return "Opus"
	case Vorbis:
		return "Vorbis"
	case MP3:
		return "MP3"
	case FLAC:
		return "FLAC"
	case AC3:
		return "AC-3"
	case EAC3:
		return "E-AC-3"
	case PCM:
		return "PCM (WAV)"
	}
	return string(c)
}

// VideoTargets are the codecs a video stream can be encoded to, Copy first.
func VideoTargets() []Codec { return []Codec{Copy, H264, H265, VP9, AV1} }

// AudioTargets are the codecs an audio stream can be encoded to, Copy first.
func AudioTargets() []Codec { return []Codec{Copy, AAC, Opus, MP3, FLAC, Vorbis, PCM} }

// Container is an output file format, named by its extension.
type Container string

const (
	MP4  Container = "mp4"
	MKV  Container = "mkv"
	WebM Container = "webm"
	MOV  Container = "mov"

	M4A     Container = "m4a"
	MP3File Container = "mp3"
	OpusOgg Container = "opus"
	OGG     Container = "ogg"
	FLACF   Container = "flac"
	WAV     Container = "wav"
)

// Ext is the file extension, without the dot.
func (c Container) Ext() string { return string(c) }

// Label is the container's name as the UI shows it.
func (c Container) Label() string {
	switch c {
	case MP4:
		return "MP4"
	case MKV:
		return "MKV (Matroska)"
	case WebM:
		return "WebM"
	case MOV:
		return "MOV (QuickTime)"
	case M4A:
		return "M4A"
	case MP3File:
		return "MP3"
	case OpusOgg:
		return "Opus"
	case OGG:
		return "OGG"
	case FLACF:
		return "FLAC"
	case WAV:
		return "WAV"
	}
	return strings.ToUpper(string(c))
}

// IsVideo reports whether the container is offered for files with video.
func (c Container) IsVideo() bool {
	switch c {
	case MP4, MKV, WebM, MOV:
		return true
	}
	return false
}

// VideoContainers are the containers offered for a file with video.
func VideoContainers() []Container { return []Container{MP4, MKV, WebM, MOV} }

// AudioContainers are the containers offered for an audio-only file. WebM
// is there because YouTube serves Opus in it: saved so, it needs no ffmpeg.
func AudioContainers() []Container {
	return []Container{M4A, WebM, MP3File, OpusOgg, OGG, FLACF, WAV}
}

// IsAudio reports whether the container is offered for audio-only files.
func (c Container) IsAudio() bool {
	for _, x := range AudioContainers() {
		if x == c {
			return true
		}
	}
	return false
}

// accepts lists the codec families each container can hold without
// re-encoding. MKV holds all of them.
var accepts = map[Container][]Codec{
	MP4:     {H264, H265, AV1, VP9, AAC, Opus, MP3, FLAC, AC3, EAC3},
	MOV:     {H264, H265, AAC, MP3, PCM, AC3},
	WebM:    {VP8, VP9, AV1, Opus, Vorbis},
	M4A:     {AAC, FLAC},
	MP3File: {MP3},
	OpusOgg: {Opus},
	OGG:     {Opus, Vorbis, FLAC},
	FLACF:   {FLAC},
	WAV:     {PCM},
}

// Accepts reports whether container c can hold a stream of codec family
// codec as it is.
func (c Container) Accepts(codec Codec) bool {
	if c == MKV {
		return codec.IsVideo() || codec.IsAudio()
	}
	for _, x := range accepts[c] {
		if x == codec {
			return true
		}
	}
	return false
}

// Format is one stream (or pair of muxed streams) a source offers.
type Format struct {
	ID        string  // the source's format ID, e.g. "137"
	Ext       string  // extension the source serves it in: "mp4", "webm", "m4a"
	VCodec    Codec   // "" when it has no video
	ACodec    Codec   // "" when it has no audio
	RawVCodec string  // as the source reports it, e.g. "avc1.640028"
	RawACodec string  // e.g. "mp4a.40.2"
	Width     int     // pixels; 0 for audio
	Height    int     // pixels; 0 for audio
	FPS       float64 // 0 for audio
	Bitrate   float64 // total kbit/s, 0 when unknown
	Size      int64   // bytes, 0 when unknown
	Approx    bool    // Size is an estimate
	HDR       bool
	Note      string // the source's note, e.g. "1080p60", "medium"
	Language  string // audio language tag, "" when unknown
}

// HasVideo reports whether the format carries video.
func (f Format) HasVideo() bool { return f.VCodec != "" }

// HasAudio reports whether the format carries audio.
func (f Format) HasAudio() bool { return f.ACodec != "" }

// Info is what a source knows about one video.
type Info struct {
	Source    string // provider name, e.g. "youtube"
	ID        string
	URL       string // the page URL the user gave
	Title     string
	Uploader  string
	Duration  time.Duration
	Thumbnail string // URL of a JPEG/PNG/WebP picture, about 480 px wide
	Cover     string // URL of the largest JPEG picture, for cover art; "" when none

	// What the source knows for tags; each is "" or 0 when it does not.
	Artist      string
	Album       string
	Track       string // the song's name, which tags call the title
	Genre       string
	ReleaseYear int
	UploadDate  string    // YYYYMMDD
	Chapters    []Chapter // in order, by start

	Formats []Format
	// Raw is provider data reused when fetching, so a download does not
	// ask the source again. Only the provider that made it reads it.
	Raw []byte
}

// Format returns the format with the given ID.
func (in *Info) Format(id string) (Format, bool) {
	for _, f := range in.Formats {
		if f.ID == id {
			return f, true
		}
	}
	return Format{}, false
}

// Mode says which streams the user wants and how they are written.
type Mode uint8

const (
	Muxed     Mode = iota // video and audio in one file
	Separate              // a video file and an audio file, downloaded together
	VideoOnly             // video without sound
	AudioOnly             // sound only
)

// Label is the mode's name as the UI shows it.
func (m Mode) Label() string {
	switch m {
	case Muxed:
		return "Video + Audio"
	case Separate:
		return "Separate files"
	case VideoOnly:
		return "Video only"
	case AudioOnly:
		return "Audio only"
	}
	return "?"
}

// Modes lists every mode in UI order.
func Modes() []Mode { return []Mode{Muxed, Separate, VideoOnly, AudioOnly} }

// WantsVideo reports whether the mode downloads a video stream.
func (m Mode) WantsVideo() bool { return m != AudioOnly }

// WantsAudio reports whether the mode downloads an audio stream.
func (m Mode) WantsAudio() bool { return m != VideoOnly }

// Request is what the user asked to download.
type Request struct {
	Info *Info
	Mode Mode

	Video string // format ID of the video stream; "" when !Mode.WantsVideo()
	// Audio is the format ID of the audio stream; "" when !Mode.WantsAudio(),
	// and in Muxed mode when Video is a format with sound of its own, which
	// then gives the file its audio.
	Audio string

	VideoContainer Container // file with video: Muxed, Separate, VideoOnly
	AudioContainer Container // audio file: Separate, AudioOnly

	VideoCodec Codec // Copy or a target from VideoTargets
	AudioCodec Codec // Copy or a target from AudioTargets

	Dir  string // folder the files go to
	Name string // file name without extension

	// Meta is what to write into the files besides the streams. Nil writes
	// nothing, and keeps a file that is a stream as served as it is.
	Meta *Meta
}

// Plan is how a Request becomes files: which formats to download (all at
// once) and which files to write from them.
type Plan struct {
	Fetch   []string // distinct format IDs, video first
	Outputs []Output
}

// Output is one file a plan writes.
type Output struct {
	Path      string // Dir/Name.ext, before resolving clashes with existing files
	Container Container
	Video     *Track // nil when the file has no video
	Audio     *Track // nil when the file has no audio
	// Meta is what to write into the file: the request's, cut to what
	// Container keeps, with the text trimmed and chapters named. Nil when
	// nothing is to be written.
	Meta *Meta
}

// Track is one stream of an output file.
type Track struct {
	Format string // format ID it is read from; one of Plan.Fetch
	From   Codec  // codec family of the source stream
	Codec  Codec  // Copy, or the codec to encode to
}

// NeedsEncode reports whether the track is re-encoded.
func (t *Track) NeedsEncode() bool { return t != nil && t.Codec != Copy && t.Codec != t.From }

// Result codec of the track, as written.
func (t *Track) Result() Codec {
	if t.Codec == Copy {
		return t.From
	}
	return t.Codec
}

// Summary is the line under a video's title: "jawed · 0:19 · youtube".
func (in *Info) Summary() string {
	var parts []string
	for _, p := range []string{in.Uploader, durationText(in.Duration), in.Source} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

func durationText(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return FormatClock(d.Round(time.Second))
}
