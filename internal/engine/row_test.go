package engine

import (
	"errors"
	"testing"
)

func TestRowApply(t *testing.T) {
	var r Row
	r.Apply(Status{Phase: Downloading, Fraction: 0.5, Done: 5 << 20, Total: 10 << 20, Speed: 1 << 20})
	if r.Running() != true || r.Frac != 0.5 || r.Detail != "5.2 / 10.5 MB · 1.0 MB/s" {
		t.Errorf("downloading: %+v", r)
	}
	r.Apply(Status{Phase: Done, Total: 10 << 20, Outputs: []string{"/x/a.mp4", "/x/a.m4a"}})
	if r.Running() || r.Word != "Done" || r.First != "/x/a.mp4" || r.Names != "a.mp4 + a.m4a" {
		t.Errorf("done: %+v", r)
	}
	r.Apply(Status{Phase: Failed, Err: errors.New("boom")})
	if r.Word != "Failed" || r.Detail != "boom" {
		t.Errorf("failed: %+v", r)
	}
}
