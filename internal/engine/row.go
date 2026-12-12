package engine

import (
	"path/filepath"
	"strings"

	"github.com/ast3rrr/vidego/internal/media"
)

// Row is how a download reads in a list: where it is, in words and as a
// fraction, kept up to date from its Status values.
type Row struct {
	Phase  Phase
	Frac   float64 // -1 when unknown
	Speed  float64 // bytes per second while downloading
	Word   string  // the finished state in a word: "Done", "Failed", "Canceled"
	Detail string  // "12.3 / 45.1 MB · 3.4 MB/s", "Processing…", or the error
	First  string  // first output, once done
	Names  string  // output file names, once done: "a.mp4 + a.m4a"
}

// Apply takes the newest Status.
func (r *Row) Apply(st Status) {
	r.Phase, r.Frac, r.Speed = st.Phase, st.Fraction, st.Speed
	switch st.Phase {
	case Queued:
		r.Detail = "Waiting for a free slot…"
	case Downloading:
		r.Detail = ProgressText(st)
	case Processing:
		r.Detail = "Processing…"
	case Done:
		r.Word, r.Detail = "Done", ""
		if st.Total > 0 {
			r.Detail = media.HumanSize(st.Total)
		}
		if len(st.Outputs) > 0 {
			r.First = st.Outputs[0]
			names := make([]string, len(st.Outputs))
			for i, o := range st.Outputs {
				names[i] = filepath.Base(o)
			}
			r.Names = strings.Join(names, " + ")
		}
	case Failed:
		r.Word, r.Detail = "Failed", "Failed."
		if st.Err != nil {
			r.Detail = st.Err.Error()
		}
	case Canceled:
		r.Word, r.Detail = "Canceled", ""
	}
}

// Running reports whether the download still goes on or waits.
func (r *Row) Running() bool { return !r.Phase.Finished() }

// ProgressText is "12.3 / 45.1 MB · 3.4 MB/s".
func ProgressText(st Status) string {
	s := media.HumanSize(st.Done)
	if st.Total > 0 {
		total := media.HumanSize(st.Total)
		if du, tu := unitOf(s), unitOf(total); du == tu {
			s = strings.TrimSuffix(s, " "+du)
		}
		s += " / " + total
	}
	if st.Speed > 0 {
		s += " · " + media.HumanSize(int64(st.Speed)) + "/s"
	}
	return s
}

func unitOf(size string) string {
	if i := strings.LastIndexByte(size, ' '); i >= 0 {
		return size[i+1:]
	}
	return ""
}
