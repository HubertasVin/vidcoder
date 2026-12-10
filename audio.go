package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// recommendedAudioBitrate is the stereo base. Per-stream targets are scaled up
// from it by channel count, so 5.1 lands at 192 kb/s rather than the ~76 kb/s
// libopus would otherwise pick.
const recommendedAudioBitrate = "96k"

// audioStream is an input audio stream, in mapping order.
type audioStream struct {
	Index    int
	Channels int
	BitRate  int // bits per second; 0 when the container does not report one
}

// parseAudioStreams reads csv rows of index,channels,bit_rate in stream order.
func parseAudioStreams(raw string) []audioStream {
	var streams []audioStream
	for rawLine := range strings.SplitSeq(raw, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		fields := strings.Split(line, ",")
		if len(fields) < 2 {
			continue
		}

		index, err := strconv.Atoi(strings.TrimSpace(fields[0]))
		if err != nil {
			continue
		}

		channels, err := strconv.Atoi(strings.TrimSpace(fields[1]))
		if err != nil || channels <= 0 {
			channels = 2
		}

		var bitRate int
		if len(fields) > 2 {
			if parsed, err := strconv.Atoi(strings.TrimSpace(fields[2])); err == nil {
				bitRate = parsed
			}
		}

		streams = append(streams, audioStream{Index: index, Channels: channels, BitRate: bitRate})
	}
	return streams
}

// parseAudioBitrateKbps accepts ffmpeg-style values ("96k", "128k") as well as
// bare numbers, which are read as kb/s: "--audio-bitrate 96" means 96 kb/s, not
// 96 b/s.
func parseAudioBitrateKbps(raw string) (int, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return 0, fmt.Errorf("empty audio bitrate")
	}

	multiplier := 1.0
	for _, suffix := range []string{"kbps", "kb", "k"} {
		if strings.HasSuffix(value, suffix) {
			value = strings.TrimSuffix(value, suffix)
			break
		}
	}
	for _, suffix := range []string{"mbps", "m"} {
		if strings.HasSuffix(value, suffix) {
			value = strings.TrimSuffix(value, suffix)
			multiplier = 1000
			break
		}
	}

	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("invalid audio bitrate: %s", raw)
	}

	kbps := parsed * multiplier
	if multiplier == 1 && kbps >= 10_000 {
		// A bare value in the tens of thousands is bits per second ("128000").
		kbps /= 1000
	}
	if kbps < 8 || kbps > 1536 {
		return 0, fmt.Errorf("audio bitrate out of range: %s", raw)
	}

	return int(kbps + 0.5), nil
}

// scaleAudioBitrateKbps grows the target with channel count. A single bitrate
// for every layout is what starves surround: libopus defaults to ~76 kb/s even
// for 5.1. Multipliers follow Opus guidance for 48 kHz content, so a 96 kb/s
// stereo base becomes 192 kb/s for 5.1 and 240 kb/s for 7.1.
func scaleAudioBitrateKbps(stereoKbps, channels int) int {
	switch {
	case channels <= 1:
		return stereoKbps / 2
	case channels == 2:
		return stereoKbps
	case channels <= 4:
		return stereoKbps * 3 / 2
	case channels <= 6:
		return stereoKbps * 2
	default:
		return stereoKbps * 5 / 2
	}
}

// audioBitrateArgs returns per-stream -b:a:N flags, each matched to that
// stream's channel count. A stream whose source bitrate is already below its
// target is capped at the source, so re-encoding never inflates audio.
func audioBitrateArgs(input, requested string) []string {
	stereoKbps, err := parseAudioBitrateKbps(requested)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: %v; ignoring audio bitrate\n", err)
		return nil
	}

	streams, err := getAudioStreams(input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not probe audio streams (%v); using one bitrate for all\n", err)
		return []string{"-b:a", fmt.Sprintf("%dk", stereoKbps)}
	}

	args := make([]string, 0, len(streams)*2)
	for i, stream := range streams {
		target := scaleAudioBitrateKbps(stereoKbps, stream.Channels)
		if stream.BitRate > 0 {
			if sourceKbps := stream.BitRate / 1000; sourceKbps < target {
				target = sourceKbps
			}
		}
		args = append(args, fmt.Sprintf("-b:a:%d", i), fmt.Sprintf("%dk", target))
	}
	return args
}
