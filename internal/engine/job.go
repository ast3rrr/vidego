package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
)

const tickEvery = 125 * time.Millisecond

// emit delivers a status. Only the job goroutine calls it, so update is
// never called concurrently for one job.
func (j *Job) emit(st Status) {
	j.last = st
	j.update(st)
}

func (j *Job) main() {
	defer j.e.wg.Done()
	defer j.cancel()
	j.emit(Status{Phase: Queued, Fraction: -1})
	select {
	case j.e.sem <- struct{}{}:
		defer func() { <-j.e.sem }()
	case <-j.ctx.Done():
		j.emit(Status{Phase: Canceled, Fraction: -1})
		return
	}
	j.emit(j.execute()) // execute cleans up before the final status goes out
}

// fail turns an error into the job's final status.
func (j *Job) fail(err error) Status {
	if j.ctx.Err() != nil {
		return Status{Phase: Canceled, Fraction: -1}
	}
	return Status{Phase: Failed, Fraction: -1, Err: err}
}

func (j *Job) execute() Status {
	if j.ctx.Err() != nil {
		return j.fail(nil)
	}
	work, err := os.MkdirTemp(j.e.opts.TempDir, "vidego-*")
	if err != nil {
		return j.fail(fmt.Errorf("Couldn't create a temporary folder: %v", err))
	}
	var parts []string // hidden files in the destination, removed unless published
	defer func() {
		os.RemoveAll(work)
		for _, p := range parts {
			os.Remove(p)
		}
	}()

	files, err := j.download(work)
	if err != nil {
		return j.fail(err)
	}
	outs, err := j.process(work, files, &parts)
	if err != nil {
		return j.fail(err)
	}
	return Status{Phase: Done, Fraction: 1, Outputs: outs}
}

// watch runs work in a goroutine and, every tick, delivers snap() if it
// differs from the last status. It returns when work does.
func (j *Job) watch(work func() error, snap func() Status) error {
	res := make(chan error, 1)
	go func() { res <- work() }()
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		select {
		case err := <-res:
			return err
		case <-t.C:
			st := snap()
			l := &j.last
			if st.Phase != l.Phase || st.Fraction != l.Fraction || st.Done != l.Done ||
				st.Total != l.Total || st.Speed != l.Speed {
				j.emit(st)
			}
		}
	}
}

// stream is the live progress of one fetch, written by the provider's
// goroutines and read by the ticker.
type stream struct {
	done, total atomic.Int64
	speed       atomic.Uint64 // float64 bits
	est         int64
}

func (s *stream) set(p source.Progress) {
	s.done.Store(p.Done)
	s.total.Store(p.Total)
	s.speed.Store(math.Float64bits(p.Speed))
}

// download fetches every planned format at once and returns id -> file.
func (j *Job) download(work string) (map[string]string, error) {
	ids := j.plan.Fetch
	streams := make([]stream, len(ids))
	paths := make([]string, len(ids))
	for i, id := range ids {
		if f, ok := j.req.Info.Format(id); ok {
			streams[i].est = f.Size
		}
	}
	j.emit(Status{Phase: Downloading, Fraction: -1})

	dctx, dcancel := context.WithCancel(j.ctx)
	defer dcancel()
	var (
		once     sync.Once
		firstErr error
	)
	err := j.watch(func() error {
		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s := &streams[i]
				dir := filepath.Join(work, strconv.Itoa(i))
				p, err := "", os.MkdirAll(dir, 0o755)
				if err == nil {
					p, err = j.p.Fetch(dctx, j.req.Info, id, dir, s.set)
				}
				if err == nil && p == "" {
					err = errors.New("The download produced no file.")
				}
				s.speed.Store(0)
				if err != nil {
					once.Do(func() { firstErr = err; dcancel() })
					return
				}
				paths[i] = p
			}()
		}
		if j.wantsCover() {
			wg.Add(1)
			go func() {
				defer wg.Done()
				// A cover that can't be had is no reason to fail the download.
				j.cover = j.e.fetchCover(dctx, []string{j.req.Info.Cover, j.req.Info.Thumbnail}, work)
			}()
		}
		wg.Wait()
		return firstErr
	}, func() Status {
		var done, total int64
		var speed float64
		for i := range streams {
			s := &streams[i]
			done += s.done.Load()
			t := s.total.Load()
			if t == 0 {
				t = s.est
			}
			total += t
			speed += math.Float64frombits(s.speed.Load())
		}
		f := -1.0
		if total > 0 {
			f = math.Min(1, float64(done)/float64(total))
		}
		return Status{Phase: Downloading, Fraction: f, Done: done, Total: total, Speed: speed}
	})
	if err != nil {
		return nil, err
	}
	files := make(map[string]string, len(ids))
	for i, id := range ids {
		files[id] = paths[i]
	}
	return files, nil
}

// process writes every output to a hidden part file, then publishes them
// all, so a cancel never leaves some outputs behind.
func (j *Job) process(work string, files map[string]string, parts *[]string) ([]string, error) {
	outs := j.plan.Outputs
	n := len(outs)
	var finished atomic.Int32
	var cur atomic.Uint64 // float64 bits: progress of the output being written
	dur := j.req.Info.Duration
	onTime := func(t time.Duration) {
		f := 0.0
		if dur > 0 {
			f = math.Min(1, float64(t)/float64(dur))
		}
		cur.Store(math.Float64bits(f))
	}
	j.emit(Status{Phase: Processing, Fraction: j.processFraction(0, 0, n)})

	made := make([]string, n)
	err := j.watch(func() error {
		for k, o := range outs {
			cur.Store(0)
			p, err := j.writePart(o, work, files, onTime, parts)
			if err != nil {
				return err
			}
			made[k] = p
			finished.Add(1)
		}
		return nil
	}, func() Status {
		f := math.Float64frombits(cur.Load())
		return Status{Phase: Processing, Fraction: j.processFraction(int(finished.Load()), f, n)}
	})
	if err != nil {
		return nil, err
	}
	if j.ctx.Err() != nil {
		return nil, j.ctx.Err()
	}
	finals := make([]string, n)
	for k, o := range outs {
		p, err := publish(made[k], o.Path)
		if err != nil {
			return nil, fmt.Errorf("Couldn't save the file: %v", err)
		}
		finals[k] = p
	}
	return finals, nil
}

func (j *Job) processFraction(k int, f float64, n int) float64 {
	if j.req.Info.Duration <= 0 {
		return -1
	}
	return math.Min(1, (float64(k)+f)/float64(n))
}

// writePart produces o in a hidden file next to its final path.
func (j *Job) writePart(o media.Output, work string, files map[string]string, onTime func(time.Duration), parts *[]string) (string, error) {
	dir := filepath.Dir(o.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Couldn't create the folder: %v", err)
	}
	ext := filepath.Ext(o.Path)
	base := strings.TrimSuffix(filepath.Base(o.Path), ext)
	tmp, err := os.CreateTemp(dir, "."+base+".vidego-part-*"+ext)
	if err != nil {
		return "", fmt.Errorf("Couldn't write to the folder: %v", err)
	}
	part := tmp.Name()
	tmp.Close()
	*parts = append(*parts, part)

	if src, ok := j.fastPath(o, files); ok {
		if err := moveFile(src, part); err != nil {
			return "", fmt.Errorf("Couldn't save the file: %v", err)
		}
		return part, nil
	}
	ffmpeg := j.e.FFmpeg()
	if ffmpeg == "" {
		_, why := media.Plan{Outputs: []media.Output{o}}.NeedsFFmpeg(j.req.Info)
		if why == "" {
			why = "Saving this file needs ffmpeg."
		}
		return "", errors.New(why)
	}
	encs, err := j.e.encoders(o, ffmpeg)
	if err != nil {
		return "", err
	}
	x := extras{cover: j.cover}
	if o.Meta != nil {
		if x.metaFile, err = writeMetaFile(work, o.Meta, j.req.Info.Duration); err != nil {
			return "", fmt.Errorf("Couldn't write the tags: %v", err)
		}
	}
	args, err := buildArgs(o, files, j.req.Info, encs, part, x)
	if err != nil {
		return "", err
	}
	if err := j.e.run(j.ctx, ffmpeg, args, onTime); err != nil {
		return "", err
	}
	return part, nil
}

// wantsCover reports whether any output embeds the video's picture.
func (j *Job) wantsCover() bool {
	for _, o := range j.plan.Outputs {
		if o.Meta != nil && o.Meta.Cover {
			return true
		}
	}
	return false
}

// fastPath reports whether o is the downloaded file as it is
// (media.Output.Direct), and which file that is.
func (j *Job) fastPath(o media.Output, files map[string]string) (string, bool) {
	if !o.Direct(j.req.Info) {
		return "", false
	}
	t := o.Video
	if t == nil {
		t = o.Audio
	}
	src := files[t.Format]
	if !strings.EqualFold(strings.TrimPrefix(filepath.Ext(src), "."), o.Container.Ext()) {
		return "", false // the source served another container than it said
	}
	return src, true
}

// encoders lists the encoders of ffmpeg, probed once per binary, when o
// encodes anything.
func (e *Engine) encoders(o media.Output, ffmpeg string) (map[string]bool, error) {
	if !o.Video.NeedsEncode() && !o.Audio.NeedsEncode() {
		return nil, nil
	}
	e.ffMu.Lock()
	defer e.ffMu.Unlock()
	if e.encFor != ffmpeg || e.encs == nil && e.encErr == nil {
		e.encs, e.encErr = e.probe(ffmpeg)
		e.encFor = ffmpeg
	}
	if e.encErr != nil {
		return nil, fmt.Errorf("Couldn't run ffmpeg: %v", e.encErr)
	}
	return e.encs, nil
}

// moveFile renames src to dst, copying when they are on different devices.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	os.Remove(src)
	return nil
}

// publish gives part its final name: path, or "Name (1).ext" and so on
// when that exists. A hard link fails if the name is taken, so two jobs
// can't both claim one; where links aren't supported it falls back to a
// check and rename.
func publish(part, path string) (string, error) {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for i := 0; i < 10000; i++ {
		cand := path
		if i > 0 {
			cand = stem + " (" + strconv.Itoa(i) + ")" + ext
		}
		err := os.Link(part, cand)
		switch {
		case err == nil:
			os.Remove(part)
			return cand, nil
		case errors.Is(err, fs.ErrExist):
			continue
		default:
			if _, serr := os.Lstat(cand); serr == nil {
				continue
			}
			if rerr := os.Rename(part, cand); rerr != nil {
				return "", rerr
			}
			return cand, nil
		}
	}
	return "", errors.New("too many files with this name")
}
