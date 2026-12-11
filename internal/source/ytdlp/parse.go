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
	Formats    []struct {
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
		URL   string `json:"url"`
		Width int    `json:"width"`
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
		Duration: time.Duration(math.Round(r.Duration * float64(time.Second))),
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
	in.Thumbnail = pickThumb(r.ID, func(yield func(string, int)) {
		for _, t := range r.Thumbnails {
			yield(t.URL, t.Width)
		}
	})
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
