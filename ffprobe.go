package main

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type ffprobeField int

const (
	ffprobeVideoPixelFormat ffprobeField = iota
	ffprobeAudioBitrate
	ffprobeDuration
	ffprobeVideoWidth
	ffprobeVideoHeight
	ffprobeVideoBitrate
	ffprobeOutAudio
)

var ffprobeOutput = func(input string, field ffprobeField) (string, error) {
	args := []string{
		"-v", "error",
		"-of", "csv=p=0",
	}

	switch field {
	case ffprobeVideoPixelFormat:
		args = append(args, "-select_streams", "v:0", "-show_entries", "stream=pix_fmt")
	case ffprobeAudioBitrate:
		args = append(args, "-select_streams", "a:0", "-show_entries", "stream=bit_rate")
	case ffprobeDuration:
		args = append(args, "-show_entries", "format=duration")
	case ffprobeVideoWidth:
		args = append(args, "-select_streams", "v:0", "-show_entries", "stream=width")
	case ffprobeVideoHeight:
		args = append(args, "-select_streams", "v:0", "-show_entries", "stream=height")
	case ffprobeVideoBitrate:
		args = append(args, "-select_streams", "v:0", "-show_entries", "stream=bit_rate")
	case ffprobeOutAudio:
		args = append(args, "-select_streams", "a:0", "-show_entries", "packet=size")
	default:
		return "", fmt.Errorf("unsupported ffprobe field: %d", field)
	}

	args = append(args, input)

	res, err := runFfprobe(args...)
	if err != nil {
		return "", err
	}

	return res, nil
}

var runFfprobe = func(args ...string) (string, error) {
	cmd := exec.Command("ffprobe", args...)
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("ffprobe failed: %s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func getWidth(input string) (int, error) {
	widthRaw, err := ffprobeOutput(input, ffprobeVideoWidth)
	if err != nil {
		return 0, err
	}

	width, err := strconv.Atoi(strings.TrimSpace(widthRaw))
	if err != nil {
		return 0, nil
	}
	return width, nil
}

func getHeight(input string) (int, error) {
	heightRaw, err := ffprobeOutput(input, ffprobeVideoHeight)
	if err != nil {
		return 0, err
	}

	height, err := strconv.Atoi(strings.TrimSpace(heightRaw))
	if err != nil {
		return 0, nil
	}
	return height, nil
}

func getDuration(input string) (float64, error) {
	durationRaw, err := ffprobeOutput(input, ffprobeDuration)
	if err != nil {
		return 0, err
	}

	durationRaw = strings.TrimSpace(durationRaw)
	if durationRaw == "" || durationRaw == "N/A" {
		return 0, nil
	}

	duration, err := strconv.ParseFloat(durationRaw, 64)
	if err != nil || duration <= 0 {
		return 0, nil
	}

	return duration, nil
}

func getAudioBitrate(input string) (int, error) {
	audioBitRateRaw, err := ffprobeOutput(input, ffprobeAudioBitrate)
	if err != nil {
		return 0, err
	}

	audioBitRateRaw = strings.TrimSpace(audioBitRateRaw)
	if audioBitRateRaw == "" || audioBitRateRaw == "N/A" {
		audioBitRateRaw, err = getRealAudioBitrate(input)
		if err != nil {
			return 0, err
		}
	}

	audioRate, err := strconv.Atoi(audioBitRateRaw)
	if err != nil || audioRate < 0 {
		return 0, nil
	}

	return audioRate, nil
}

func getRealAudioBitrate(input string) (string, error) {
	duration, err := getDuration(input)
	if err != nil {
		return "", err
	}

	outAudio, err := ffprobeOutput(input, ffprobeOutAudio)
	if err != nil {
		return "", err
	}

	var totalBits int64
	lines := strings.SplitSeq(outAudio, "\n")
	for line := range lines {
		size, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64)
		if err == nil {
			totalBits += size * 8
		}
	}

	return fmt.Sprintf("%d", int64(float64(totalBits)/duration)), nil
}

func getRealVideoBitrate(input string) (int, error) {
	videoBitrateRaw, err := ffprobeOutput(input, ffprobeVideoBitrate)
	if err != nil {
		return 0, err
	}

	videoBitrateRaw = strings.TrimSpace(videoBitrateRaw)
	if videoBitrateRaw != "" && videoBitrateRaw != "N/A" {
		videoBitrate, err := strconv.Atoi(videoBitrateRaw)
		if err == nil && videoBitrate > 0 {
			return videoBitrate, nil
		}
	}

	return 0, nil
}

func getAudioStreams(input string) ([]audioStream, error) {
	args := []string{
		"-v", "error",
		"-select_streams", "a",
		"-show_entries", "stream=index,channels,bit_rate",
		"-of", "csv=p=0",
		input,
	}

	res, err := runFfprobe(args...)
	if err != nil {
		return nil, err
	}

	return parseAudioStreams(res), nil
}

func getSubtitleStreams(input string) ([]subtitleStream, error) {
	args := []string{
		"-v", "error",
		"-select_streams", "s",
		"-show_entries", "stream=index,codec_name:stream_tags=language,title:stream_disposition=forced",
		"-of", "json",
		input,
	}

	res, err := runFfprobe(args...)
	if err != nil {
		return nil, err
	}

	return parseSubtitleStreams(res)
}

func getCoverImageStreamIndices(input string) (map[int]bool, error) {
	args := []string{
		"-v", "error",
		"-select_streams", "v",
		"-show_entries", "stream=index,codec_name:stream_tags=FILENAME,MIMETYPE",
		"-of", "csv=p=0",
		input,
	}

	res, err := runFfprobe(args...)
	if err != nil {
		return nil, err
	}

	coverStreams := make(map[int]bool)
	for rawLine := range strings.SplitSeq(res, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 2 {
			continue
		}

		idx, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			continue
		}

		codecName := strings.TrimSpace(parts[1])
		if codecName != "mjpeg" {
			continue
		}

		for _, p := range parts[2:] {
			p = strings.TrimSpace(p)
			if p == "N/A" || p == "" {
				continue
			}
			if strings.HasPrefix(p, "cover.") || strings.Contains(p, "image/") {
				coverStreams[idx] = true
				break
			}
		}
	}
	return coverStreams, nil
}
