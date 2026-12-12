package main

import (
	"path/filepath"
	"strings"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
)

// job is one row of the downloads list. Only the model's goroutine touches
// its fields.
type job struct {
	id     int
	h      jobHandle
	names  string // output file names, for the row's title
	phase  engine.Phase
	frac   float64 // -1 when unknown
	word   string  // the finished state in a word: "Done", "Failed", "Canceled"
	detail string  // "12.3 / 45.1 MB · 3.4 MB/s", "Processing…", or the error
	first  string  // first output, once done
	speed  float64
}

func (j *job) apply(st engine.Status) {
	j.phase = st.Phase
	j.frac = st.Fraction
	j.speed = st.Speed
	switch st.Phase {
	case engine.Queued:
		j.detail = "Waiting for a free slot…"
	case engine.Downloading:
		j.detail = progressText(st)
	case engine.Processing:
		j.detail = "Processing…"
	case engine.Done:
		j.word, j.detail = "Done", ""
		if st.Total > 0 {
			j.detail = media.HumanSize(st.Total)
		}
		if len(st.Outputs) > 0 {
			j.first = st.Outputs[0]
			names := make([]string, len(st.Outputs))
			for i, o := range st.Outputs {
				names[i] = filepath.Base(o)
			}
			j.names = strings.Join(names, " + ")
		}
	case engine.Failed:
		j.word, j.detail = "Failed", "Failed."
		if st.Err != nil {
			j.detail = st.Err.Error()
		}
	case engine.Canceled:
		j.word, j.detail = "Canceled", ""
	}
}

// progressText is "12.3 / 45.1 MB · 3.4 MB/s".
func progressText(st engine.Status) string {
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

// running reports whether the download still goes on or waits.
func (j *job) running() bool { return !j.phase.Finished() }
