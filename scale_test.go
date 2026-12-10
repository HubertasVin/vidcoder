package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func mockDimensions(t *testing.T, width, height string) {
	t.Helper()
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	t.Cleanup(func() { ffprobeOutput = originalFfprobeOutput })

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return(width, nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoHeight).Return(height, nil)
}

func TestOutputDimensions(t *testing.T) {
	tests := []struct {
		name       string
		cfg        config
		wantWidth  int
		wantHeight int
	}{
		{"resolution", config{Resolution: "1280x720"}, 1280, 720},
		{"half scale", config{ScaleValue: "/2"}, 352, 240},
		{"1.5 scale", config{ScaleValue: "1.5"}, 1056, 720},
		{"double scale", config{ScaleValue: "x2"}, 1408, 960},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			width, height, err := outputDimensions(tt.cfg, 704, 480)
			assert.NoError(t, err)
			assert.Equal(t, tt.wantWidth, width)
			assert.Equal(t, tt.wantHeight, height)
		})
	}
}

func TestValidateNoUpscaleNoScaleRequested(t *testing.T) {
	// No --resolution/--scale means no probing at all; an unexpected probe would
	// panic the mock.
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = func(string, ffprobeField) (string, error) {
		t.Fatal("ffprobeOutput should not be called without a scale option")
		return "", nil
	}
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	assert.NoError(t, validateNoUpscale(config{InputPath: "input.mkv"}))
}

func TestValidateNoUpscaleRejectsLargerResolution(t *testing.T) {
	mockDimensions(t, "704", "480")

	err := validateNoUpscale(config{InputPath: "input.mkv", Resolution: "1280x720"})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "refusing to upscale")
}

func TestValidateNoUpscaleRejectsPartialGrowth(t *testing.T) {
	mockDimensions(t, "704", "480")

	// Width grows even though height does not.
	err := validateNoUpscale(config{InputPath: "input.mkv", Resolution: "720x480"})
	assert.Error(t, err)
}

func TestValidateNoUpscaleAllowsSameSize(t *testing.T) {
	mockDimensions(t, "704", "480")

	assert.NoError(t, validateNoUpscale(config{InputPath: "input.mkv", Resolution: "704x480"}))
}

func TestValidateNoUpscaleAllowsDownscale(t *testing.T) {
	mockDimensions(t, "1920", "1080")

	assert.NoError(t, validateNoUpscale(config{InputPath: "input.mkv", Resolution: "1280x720"}))
}

func TestValidateNoUpscaleRejectsScaleUp(t *testing.T) {
	mockDimensions(t, "704", "480")

	err := validateNoUpscale(config{InputPath: "input.mkv", ScaleValue: "2"})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "refusing to upscale")
}

func TestValidateNoUpscaleAllowsScaleDown(t *testing.T) {
	mockDimensions(t, "704", "480")

	assert.NoError(t, validateNoUpscale(config{InputPath: "input.mkv", ScaleValue: "/2"}))
}
