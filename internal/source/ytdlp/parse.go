package ytdlp

import (
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
)

type rawInfo struct {
	ID         string  `json:"id"`
	WebpageURL string  `json:"webpage_url"`
	Title      string  `json:"title"`
	Uploader   string  `json:"uploader"`
	Channel    string  `json:"channel"`
	Duration   float64 `json:"duration"`
	Artist     string  `json:"artist"`
	Album      string  `json:"album"`
	Track      string  `json:"track"`
	Genre      string  `json:"genre"`
	// A year yt-dlp reads as a number, though it is an integer.
	ReleaseYear float64 `json:"release_year"`
	UploadDate  string  `json:"upload_date"`
	Chapters    []struct {
		Start float64 `json:"start_time"`
		Title string  `json:"title"`
	} `json:"chapters"`
	Formats []struct {
		FormatID   string  `json:"format_id"`
		Ext        string  `json:"ext"`
		VCodec     string  `json:"vcodec"`
		ACodec     string  `json:"acodec"`
		Width      int     `json:"width"`
		Height     int     `json:"height"`
		FPS        float64 `json:"fps"`
		TBR        float64 `json:"tbr"`
		ABR        float64 `json:"abr"`
		VBR        float64 `json:"vbr"`
		Filesize   int64   `json:"filesize"`
		Approx     int64   `json:"filesize_approx"`
		DRM        bool    `json:"has_drm"`
		Dynamic    string  `json:"dynamic_range"`
		FormatNote string  `json:"format_note"`
		Language   string  `json:"language"`
	} `json:"formats"`
	Thumbnails []struct {
		URL        string `json:"url"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
		Preference *int   `json:"preference"`
	} `json:"thumbnails"`
}

// parseInfo reads the output of `yt-dlp -J`.
func parseInfo(raw []byte) (*media.Info, error) {
	var r rawInfo
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, errors.New("Could not read the video data.")
	}
	if r.ID == "" {
		return nil, errors.New("Could not read the video data.")
	}
	in := &media.Info{
		Source: "youtube", ID: r.ID, URL: r.WebpageURL, Title: r.Title,
		Uploader: r.Uploader, Raw: raw,
		Artist: r.Artist, Album: r.Album, Track: r.Track, Genre: r.Genre,
		ReleaseYear: int(r.ReleaseYear),
		Duration:    time.Duration(math.Round(r.Duration * float64(time.Second))),
	}
	if in.Uploader == "" {
		in.Uploader = r.Channel
	}
	for _, f := range r.Formats {
		none := func(s string) bool { return s == "" || s == "none" }
		if f.Ext == "mhtml" || f.DRM || (none(f.VCodec) && none(f.ACodec)) {
			continue
		}
		mf := media.Format{
			ID: f.FormatID, Ext: f.Ext, Width: f.Width, Height: f.Height, FPS: f.FPS,
			Note: f.FormatNote, Language: f.Language,
			HDR: f.Dynamic != "" && !strings.EqualFold(f.Dynamic, "SDR"),
		}
		if !none(f.VCodec) {
			mf.RawVCodec, mf.VCodec = f.VCodec, media.ParseCodec(f.VCodec)
		}
		if !none(f.ACodec) {
			mf.RawACodec, mf.ACodec = f.ACodec, media.ParseCodec(f.ACodec)
		}
		switch {
		case f.Filesize > 0:
			mf.Size = f.Filesize
		case f.Approx > 0:
			mf.Size, mf.Approx = f.Approx, true
		}
		mf.Bitrate = f.TBR
		if mf.Bitrate == 0 {
			mf.Bitrate = f.ABR + f.VBR
		}
		in.Formats = append(in.Formats, mf)
	}
	if len(r.UploadDate) == 8 && strings.Trim(r.UploadDate, "0123456789") == "" {
		in.UploadDate = r.UploadDate
	}
	last := time.Duration(-1)
	for _, c := range r.Chapters {
		start := time.Duration(math.Round(c.Start*1000)) * time.Millisecond
		if start <= last { // out of order or twice: not usable as chapters
			continue
		}
		last = start
		in.Chapters = append(in.Chapters, media.Chapter{Start: start, Title: strings.TrimSpace(c.Title)})
	}
	in.Cover = pickCover(r)
	in.Thumbnail = pickThumb(r.ID, func(yield func(string, int)) {
		for _, t := range r.Thumbnails {
			yield(t.URL, t.Width)
		}
	})
	if in.Cover == "" {
		in.Cover = in.Thumbnail // always a JPEG
	}
	return in, nil
}

func pickThumb(id string, each func(func(string, int))) string {
	best, bestD := "", math.MaxInt
	each(func(u string, w int) {
		pu, err := url.Parse(u)
		if err != nil || !strings.EqualFold(path.Ext(pu.Path), ".jpg") || w <= 0 {
			return
		}
		if d := max(w-480, 480-w); d < bestD {
			best, bestD = u, d
		}
	})
	if best == "" {
		return "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
	}
	return best
}

// pickCover chooses the picture to embed as cover art: of the JPEG ones,
// the one yt-dlp ranks best (it lists the largest last), then the largest
// of equals. A JPEG is the one form every container that takes a cover
// accepts as it is. Where the video has none the thumbnail will do.
func pickCover(r rawInfo) string {
	best, bestPref, bestArea := "", math.MinInt, -1
	for _, t := range r.Thumbnails {
		pu, err := url.Parse(t.URL)
		if err != nil || (pu.Scheme != "https" && pu.Scheme != "http") {
			continue
		}
		if ext := strings.ToLower(path.Ext(pu.Path)); ext != ".jpg" && ext != ".jpeg" {
			continue
		}
		pref := math.MinInt
		if t.Preference != nil {
			pref = *t.Preference
		}
		if area := t.Width * t.Height; pref > bestPref || pref == bestPref && area > bestArea {
			best, bestPref, bestArea = t.URL, pref, area
		}
	}
	return best
}
