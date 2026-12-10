package main

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseAudioBitrateKbps(t *testing.T) {
	tests := []struct {
		input   string
		want    int
		wantErr bool
	}{
		{"96", 96, false},
		{"96k", 96, false},
		{"96K", 96, false},
		{"96kb", 96, false},
		{"96kbps", 96, false},
		{"128000", 128, false},
		{"0.128m", 128, false},
		{" 320k ", 320, false},
		{"", 0, true},
		{"abc", 0, true},
		{"0", 0, true},
		{"5", 0, true},
		{"-96", 0, true},
		{"9999", 0, true},
	}
	for _, tt := range tests {
		got, err := parseAudioBitrateKbps(tt.input)
		if tt.wantErr {
			assert.Error(t, err, tt.input)
			continue
		}
		assert.NoError(t, err, tt.input)
		assert.Equal(t, tt.want, got, tt.input)
	}
}

func TestScaleAudioBitrateKbps(t *testing.T) {
	// Stereo base of 96k, scaled by channel count.
	assert.Equal(t, 48, scaleAudioBitrateKbps(96, 1))
	assert.Equal(t, 96, scaleAudioBitrateKbps(96, 2))
	assert.Equal(t, 144, scaleAudioBitrateKbps(96, 3))
	assert.Equal(t, 144, scaleAudioBitrateKbps(96, 4))
	assert.Equal(t, 192, scaleAudioBitrateKbps(96, 6))
	assert.Equal(t, 240, scaleAudioBitrateKbps(96, 8))
	// Exactly one bitrate per channel count is the bug this replaces: ffmpeg
	// gives 5.1 less than stereo by default.
	assert.Greater(t, scaleAudioBitrateKbps(96, 6), scaleAudioBitrateKbps(96, 2))
}

func TestParseAudioStreams(t *testing.T) {
	raw := "0,2,N/A\n1,6,448000\n2,1,\n\n"
	streams := parseAudioStreams(raw)

	assert.Len(t, streams, 3)
	assert.Equal(t, audioStream{Index: 0, Channels: 2, BitRate: 0}, streams[0])
	assert.Equal(t, audioStream{Index: 1, Channels: 6, BitRate: 448000}, streams[1])
	assert.Equal(t, audioStream{Index: 2, Channels: 1, BitRate: 0}, streams[2])
}

func TestParseAudioStreamsSkipsGarbage(t *testing.T) {
	streams := parseAudioStreams("garbage\n\n")
	assert.Empty(t, streams)
}

func TestAudioBitrateArgsScalesPerStream(t *testing.T) {
	originalRunFfprobe := runFfprobe
	runFfprobe = func(...string) (string, error) {
		return "0,2,N/A\n1,6,448000\n2,1,64000", nil
	}
	defer func() { runFfprobe = originalRunFfprobe }()

	args := audioBitrateArgs("input.mkv", "96k")
	assert.Equal(t, []string{"-b:a:0", "96k", "-b:a:1", "192k", "-b:a:2", "48k"}, args)
}

func TestAudioBitrateArgsCapsAtSourceBitrate(t *testing.T) {
	originalRunFfprobe := runFfprobe
	runFfprobe = func(...string) (string, error) {
		// 5.1 source at 128 kb/s: target would be 192k, so cap at 128k rather
		// than inflate it.
		return "1,6,128000", nil
	}
	defer func() { runFfprobe = originalRunFfprobe }()

	args := audioBitrateArgs("input.mkv", "96k")
	assert.Equal(t, []string{"-b:a:0", "128k"}, args)
}

func TestAudioBitrateArgsProbeFailureFallsBack(t *testing.T) {
	originalRunFfprobe := runFfprobe
	runFfprobe = func(...string) (string, error) {
		return "", errors.New("boom")
	}
	defer func() { runFfprobe = originalRunFfprobe }()

	args := audioBitrateArgs("input.mkv", "96k")
	assert.Equal(t, []string{"-b:a", "96k"}, args)
}

func TestAudioBitrateArgsRejectsBadValue(t *testing.T) {
	args := audioBitrateArgs("input.mkv", "loud")
	assert.Nil(t, args)
}
