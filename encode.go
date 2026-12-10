package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

func run(cfg config) error {
	var rec recommendedParams
	var err error
	if cfg.UseRecommendedVideo || cfg.UseRecommendedAudio {
		rec, err = getRecommendedParams(cfg.InputPath, cfg.CompressedSource, cfg.Encoder, cfg.ContentType)
		if err != nil {
			return err
		}
	}

	if err := validateNoUpscale(cfg); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(cfg.OutputPath), 0o755); err != nil {
		return err
	}

	if cfg.TwoPass {
		return runTwoPass(cfg, rec)
	}

	args, err := buildFFmpegArgs(cfg, rec, 0)
	if err != nil {
		return err
	}

	return runFFmpegWithRetry(args, cfg.OutputPath)
}

func runTwoPass(cfg config, rec recommendedParams) error {
	passlogfile := cfg.OutputPath + ".log"

	args1, err := buildFFmpegArgs(cfg, rec, 1)
	if err != nil {
		return err
	}
	args1 = append(args1, "-pass", "1", "-passlogfile", passlogfile, "-an", "-f", "null", "/dev/null")

	cmd1 := exec.Command("ffmpeg", args1...)
	cmd1.Stdin = os.Stdin
	cmd1.Stdout = os.Stdout
	cmd1.Stderr = os.Stderr
	fmt.Fprintln(os.Stderr, "--- Pass 1/2 ---")
	if err := cmd1.Run(); err != nil {
		return fmt.Errorf("pass 1 failed: %w", err)
	}

	args2, err := buildFFmpegArgs(cfg, rec, 2)
	if err != nil {
		return err
	}
	args2 = append(args2, "-pass", "2", "-passlogfile", passlogfile)
	fmt.Fprintln(os.Stderr, "--- Pass 2/2 ---")

	result := runFFmpegWithRetry(args2, cfg.OutputPath)

	os.Remove(passlogfile)
	os.Remove(passlogfile + ".cue")

	return result
}

func runFFmpegWithRetry(args []string, outputPath string) error {
	const maxAttempts = 3

	_, outputStatErr := os.Stat(outputPath)
	outputExistedBeforeRun := outputStatErr == nil

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		cmd := exec.Command("ffmpeg", args...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		err := cmd.Run()
		if err == nil {
			return nil
		}
		if !isKilledProcessError(err) || attempt == maxAttempts {
			return err
		}

		if !outputExistedBeforeRun {
			if removeErr := os.Remove(outputPath); removeErr != nil && !os.IsNotExist(removeErr) {
				return fmt.Errorf("ffmpeg failed and partial output cleanup failed: %w", removeErr)
			}
		}
		fmt.Fprintf(os.Stderr, "ffmpeg was killed; retrying (%d/%d)\n", attempt+1, maxAttempts)
	}

	return nil
}

func isKilledProcessError(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	status, ok := exitErr.ProcessState.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}

func buildFFmpegArgs(cfg config, rec recommendedParams, _ int) ([]string, error) {
	args := []string{
		"-threads", "0",
		"-n",
		"-i", cfg.InputPath,
	}

	videoMaps, err := videoStreamMaps(cfg.InputPath)
	if err != nil {
		return nil, err
	}
	args = append(args, videoMaps...)

	args = append(args, "-map", "0:a?")

	subStreams, subMaps, err := subtitleStreamSelection(cfg.InputPath)
	if err != nil {
		return nil, err
	}
	args = append(args, subMaps...)
	args = append(args, subtitleMetadataArgs(subStreams)...)

	filters, err := buildVideoFilters(cfg)
	if err != nil {
		return nil, err
	}
	if len(filters) > 0 {
		args = append(args, "-vf", strings.Join(filters, ","))
	}

	if cfg.Encoder != "" {
		args = append(args, "-c:v", cfg.Encoder.codec())
	}
	if cfg.UseRecommendedVideo && rec.HasVideoPrefs {
		args = append(args, rec.VideoArgs...)
	}
	if cfg.VideoCRF != "" {
		args = append(args, "-crf", cfg.VideoCRF)
	}
	if cfg.UseRecommendedVideo && rec.VideoPreset != "" {
		args = append(args, "-preset", rec.VideoPreset)
	}
	if cfg.VideoPreset != "" {
		args = append(args, "-preset", cfg.VideoPreset)
	}

	args = append(args, "-c:s", "copy")

	if cfg.AudioCodec != "" {
		args = append(args, "-c:a", cfg.AudioCodec)
	}
	if cfg.AudioBitrate != "" {
		args = append(args, audioBitrateArgs(cfg.InputPath, cfg.AudioBitrate)...)
	}
	args = append(args, "-af", "aformat=channel_layouts=5.1|7.1|stereo|mono")
	if cfg.UseRecommendedAudio && cfg.AudioCodec == "libopus" {
		args = append(args, "-application", "audio")
	}

	if cfg.ExtraFFmpeg != "" {
		args = append(args, strings.Fields(cfg.ExtraFFmpeg)...)
	}

	args = append(args, cfg.OutputPath)
	return args, nil
}

func buildVideoFilters(cfg config) ([]string, error) {
	filters := make([]string, 0, 3)

	if cfg.Resolution != "" {
		parts := strings.Split(cfg.Resolution, "x")
		filters = append(filters, "scale="+parts[0]+":"+parts[1])
	}

	if cfg.ScaleValue != "" {
		scale, err := parseScaleMultiplier(cfg.ScaleValue)
		if err != nil {
			return nil, err
		}
		scaleText := strconv.FormatFloat(scale, 'f', -1, 64)
		filters = append(filters,
			fmt.Sprintf("scale=trunc(iw*%s/2)*2:trunc(ih*%s/2)*2", scaleText, scaleText))
	}

	if cfg.ContentType == contentLiveActionGrainy {
		// Denoise only. The unsharp that used to follow it re-added the
		// detail the filter just removed, which made grainy sources encode
		// larger instead of smaller.
		filters = append(filters, "nlmeans=s=15:p=7:pc=5:r=3:rc=3")
	}

	return filters, nil
}

var matroskaSupportedSubCodecs = map[string]bool{
	"ass":               true,
	"ssa":               true,
	"srt":               true,
	"subrip":            true,
	"dvd_subtitle":      true,
	"dvdsub":            true,
	"hdmv_pgs_subtitle": true,
	"pgs":               true,
	"webvtt":            true,
}

// subtitleStreamSelection returns the subtitle streams that can be copied into
// the output, in output order, together with the -map arguments that select
// them. The returned slice order matches the output subtitle stream ordinals
// used by -metadata:s:s:N.
func subtitleStreamSelection(input string) ([]subtitleStream, []string, error) {
	streams, err := getSubtitleStreams(input)
	if err != nil {
		return nil, []string{"-map", "0:s?"}, nil
	}

	sort.Slice(streams, func(i, j int) bool { return streams[i].Index < streams[j].Index })

	kept := make([]subtitleStream, 0, len(streams))
	var maps []string
	for _, stream := range streams {
		if !matroskaSupportedSubCodecs[stream.CodecName] {
			fmt.Fprintf(os.Stderr, "Skipping unsupported subtitle stream %d (%s)\n", stream.Index, stream.CodecName)
			continue
		}
		if subtitleStreamUnidentified(stream) {
			fmt.Fprintf(os.Stderr, "Skipping unidentified subtitle stream %d (no language tag or title)\n", stream.Index)
			continue
		}
		kept = append(kept, stream)
		maps = append(maps, "-map", fmt.Sprintf("0:%d", stream.Index))
	}
	return kept, maps, nil
}

func videoStreamMaps(input string) ([]string, error) {
	coverStreams, err := getCoverImageStreamIndices(input)
	if err != nil || len(coverStreams) == 0 {
		return []string{"-map", "0:v?"}, nil
	}

	maps := []string{"-map", "0:v?"}
	for idx := range coverStreams {
		maps = append(maps, "-map", fmt.Sprintf("-0:%d", idx))
	}
	return maps, nil
}
