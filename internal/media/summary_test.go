package media

import (
	"testing"
	"time"
)

func TestInfoSummary(t *testing.T) {
	for _, c := range []struct {
		in   Info
		want string
	}{
		{Info{Uploader: "jawed", Duration: 19 * time.Second, Source: "youtube"}, "jawed · 0:19 · youtube"},
		{Info{Duration: time.Hour + 2*time.Minute + 3*time.Second}, "1:02:03"},
		{Info{Source: "vimeo"}, "vimeo"},
		{Info{}, ""},
	} {
		if got := c.in.Summary(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.in, got, c.want)
		}
	}
}
