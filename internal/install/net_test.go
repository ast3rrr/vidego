package install

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

// The live BtbN release: for every platform Install supports ffmpeg for, the
// checksum list resolves to a build whose download URL exists, has the size
// the list implies, and is within the caps. Needs the network: VIDEGO_NET=1.
func TestLiveFFmpegResolution(t *testing.T) {
	if os.Getenv("VIDEGO_NET") == "" {
		t.Skip("set VIDEGO_NET=1 to use the network")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := NewClient()
	sums, err := fetchSums(ctx, c, DefaultBase+ffmpegPath+"checksums.sha256")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{{"windows", "amd64"}, {"windows", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}} {
		b, err := PickFFmpeg(sums, p[0], p[1])
		if err != nil {
			t.Errorf("%v: %v", p, err)
			continue
		}
		req, _ := http.NewRequestWithContext(ctx, "HEAD", DefaultBase+ffmpegPath+b.Name, nil)
		req.Header.Set("User-Agent", userAgent)
		resp, err := c.Do(req)
		if err != nil {
			t.Errorf("%v: %v", p, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Request.URL.Scheme != "https" {
			t.Errorf("%v: %s -> %s", p, b.Name, resp.Status)
		}
		if resp.ContentLength <= 0 || resp.ContentLength > MaxFFmpegDownload {
			t.Errorf("%v: size %d", p, resp.ContentLength)
		}
		t.Logf("%s/%s: %s (%d MB, sha256 %s…, ffmpeg %s)", p[0], p[1], b.Name, resp.ContentLength>>20, b.SHA256[:12], b.Version)
	}
}
