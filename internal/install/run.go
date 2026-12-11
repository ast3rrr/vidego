package install

import "context"

// Run installs what is asked for: yt-dlp with QuickJS beside it, then
// ffmpeg. Each part finishes whole or leaves nothing, so a failure or a
// canceled ctx may leave the earlier parts installed.
func (i *Installer) Run(ctx context.Context, wantYTDLP, wantFFmpeg bool) error {
	i.fill()
	if wantYTDLP {
		v, err := i.YTDLP(ctx)
		if err != nil {
			return err
		}
		i.Logf("yt-dlp %s installed", v)
		if err := i.QuickJS(ctx); err != nil {
			return err
		}
	}
	if wantFFmpeg {
		if err := i.FFmpeg(ctx); err != nil {
			return err
		}
	}
	return nil
}
