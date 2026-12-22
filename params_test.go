package main

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

type MockHelper struct {
	mock.Mock
}

func (m *MockHelper) ffprobeOutput(input string, field ffprobeField) (string, error) {
	args := m.Called(input, field)
	return args.String(0), args.Error(1)
}

func (m *MockHelper) osStat(name string) (os.FileInfo, error) {
	args := m.Called(name)
	if info := args.Get(0); info != nil {
		return info.(os.FileInfo), args.Error(1)
	}
	return nil, args.Error(1)
}

type MockFileInfo struct {
	mock.Mock
}

func (m *MockFileInfo) Name() string       { return "mock" }
func (m *MockFileInfo) Size() int64        { args := m.Called(); return int64(args.Int(0)) }
func (m *MockFileInfo) Mode() os.FileMode  { return 0 }
func (m *MockFileInfo) ModTime() time.Time { return time.Time{} }
func (m *MockFileInfo) IsDir() bool        { return false }
func (m *MockFileInfo) Sys() any           { return nil }

func TestParseEncoder(t *testing.T) {
	tests := []struct {
		input   string
		want    encoderType
		wantErr bool
	}{
		{"H264", encH264, false},
		{"AV1", encAV1, false},
		{"HEVC", encHEVC, false},
		{"x264", "", true},
		{"", "", true},
	}
	for _, tt := range tests {
		enc, err := parseEncoder(tt.input)
		if tt.wantErr {
			assert.Error(t, err)
		} else {
			assert.NoError(t, err)
			assert.Equal(t, tt.want, enc)
		}
	}
}

func TestEncoderCodec(t *testing.T) {
	assert.Equal(t, "libx264", encH264.codec())
	assert.Equal(t, "libsvtav1", encAV1.codec())
	assert.Equal(t, "libx265", encHEVC.codec())
}

func TestEncoderMapCRF(t *testing.T) {
	assert.Equal(t, 20, encH264.mapCRF(32))
	assert.Equal(t, 32, encAV1.mapCRF(32))
	assert.Equal(t, 22, encHEVC.mapCRF(32))
}

func TestEncoderMapPreset(t *testing.T) {
	assert.Equal(t, "slower", encH264.mapPreset("2"))
	assert.Equal(t, "slow", encH264.mapPreset("3"))
	assert.Equal(t, "medium", encH264.mapPreset("5"))
	assert.Equal(t, "slower", encHEVC.mapPreset("2"))
	assert.Equal(t, "slow", encHEVC.mapPreset("3"))
	assert.Equal(t, "medium", encHEVC.mapPreset("5"))
	assert.Equal(t, "2", encAV1.mapPreset("2"))
	assert.Equal(t, "3", encAV1.mapPreset("3"))
	assert.Equal(t, "5", encAV1.mapPreset("5"))
}

func TestIs10Bit(t *testing.T) {
	assert.True(t, is10Bit("yuv420p10le"))
	assert.True(t, is10Bit("yuv422p10be"))
	assert.False(t, is10Bit("yuv420p"))
	assert.False(t, is10Bit(""))
}

func TestResAndRateToCRF(t *testing.T) {
	assert.Equal(t, 27, resAndRateToCRF(3840, 6_000_000))
	assert.Equal(t, 27, resAndRateToCRF(3840, 5_000_000))
	assert.Equal(t, 27, resAndRateToCRF(1920, 2_000_000))
	assert.Equal(t, 28, resAndRateToCRF(1920, 1_000_000))
	assert.Equal(t, 27, resAndRateToCRF(1280, 1_000_000))
	assert.Equal(t, 28, resAndRateToCRF(1280, 500_000))
	assert.Equal(t, 27, resAndRateToCRF(640, 500_000))
}

func TestGetVideoRateFromFfprobe(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("2000000\n", nil)
	rate, err := getVideoBitrate("input.mkv")
	assert.NoError(t, err)
	assert.Equal(t, 2000000, rate)
	mockHelper.AssertExpectations(t)
}

func TestGetVideoRateFromSize(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	originalOsStat := osStat
	ffprobeOutput = mockHelper.ffprobeOutput
	osStat = mockHelper.osStat
	defer func() {
		ffprobeOutput = originalFfprobeOutput
		osStat = originalOsStat
	}()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("N/A", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeDuration).Return("10.0", nil)

	mockFileInfo := new(MockFileInfo)
	mockFileInfo.On("Size").Return(1250000)
	mockHelper.On("osStat", "input.mkv").Return(mockFileInfo, nil)

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeAudioBitrate).Return("128000", nil)

	rate, err := getVideoBitrate("input.mkv")
	assert.NoError(t, err)
	assert.Equal(t, 872000, rate)
	mockHelper.AssertExpectations(t)
	mockFileInfo.AssertExpectations(t)
}

func TestParseContentType(t *testing.T) {
	tests := []struct {
		input   string
		want    contentType
		wantErr bool
	}{
		{"", contentLiveAction, false},
		{"live-action", contentLiveAction, false},
		{"animation", contentAnimation, false},
		{"old-animation", contentOldAnimation, false},
		{"live-action-grainy", contentLiveActionGrainy, false},
		{"anime", "", true},
		{"old_animation", "", true},
		{"Animation", "", true},
	}
	for _, tt := range tests {
		content, err := parseContentType(tt.input)
		if tt.wantErr {
			assert.Error(t, err)
		} else {
			assert.NoError(t, err)
			assert.Equal(t, tt.want, content)
		}
	}
}

func TestRecommendPixFmtAlways10Bit(t *testing.T) {
	// AV1 and HEVC get 10-bit output without probing the source at all.
	for _, enc := range []encoderType{encAV1, encHEVC} {
		pixFmt, err := recommendPixFmt("unused.mkv", enc)
		assert.NoError(t, err)
		assert.Equal(t, "yuv420p10le", pixFmt)
	}
}

func TestRecommendPixFmtH264(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	// 8-bit source stays 8-bit: High 10 H.264 has no hardware decode support.
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoPixelFormat).Return("yuv420p", nil)
	pixFmt, err := recommendPixFmt("input.mkv", encH264)
	assert.NoError(t, err)
	assert.Equal(t, "", pixFmt)
	mockHelper.AssertExpectations(t)
}

func TestRecommendEncoderParamsAV1(t *testing.T) {
	params, err := recommendEncoderParams(false, encAV1, contentLiveAction, "yuv420p10le")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-svtav1-params", "tune=0:enable-dlf=0:enable-cdef=0:input-depth=10"}, params)
}

func TestRecommendEncoderParamsAV1Compressed(t *testing.T) {
	params, err := recommendEncoderParams(true, encAV1, contentLiveAction, "yuv420p10le")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-svtav1-params", "tune=0:enable-variance-boost=1:input-depth=10"}, params)
}

func TestRecommendEncoderParamsAV1Animation(t *testing.T) {
	params, err := recommendEncoderParams(false, encAV1, contentAnimation, "yuv420p10le")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-svtav1-params", "tune=0:qp-scale-compress-strength=3:enable-dlf=0:enable-cdef=0:input-depth=10"}, params)
}

func TestRecommendEncoderParamsAV1AnimationCompressed(t *testing.T) {
	params, err := recommendEncoderParams(true, encAV1, contentAnimation, "yuv420p10le")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-svtav1-params", "tune=0:qp-scale-compress-strength=3:input-depth=10"}, params)
}

func TestRecommendEncoderParamsH264(t *testing.T) {
	params, err := recommendEncoderParams(false, encH264, contentLiveAction, "")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-tune", "film"}, params)
}

func TestRecommendEncoderParamsH264Compressed(t *testing.T) {
	params, err := recommendEncoderParams(true, encH264, contentLiveAction, "")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-tune", "animation"}, params)
}

func TestRecommendEncoderParamsH264Animation(t *testing.T) {
	params, err := recommendEncoderParams(false, encH264, contentAnimation, "")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-tune", "animation"}, params)
}

func TestRecommendEncoderParamsHEVC(t *testing.T) {
	params, err := recommendEncoderParams(false, encHEVC, contentLiveAction, "")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-tune", "grain"}, params)
}

func TestRecommendEncoderParamsHEVCCompressed(t *testing.T) {
	params, err := recommendEncoderParams(true, encHEVC, contentLiveAction, "")
	assert.NoError(t, err)
	assert.Equal(t, []string{"-tune", "animation"}, params)
}

func TestGetRecommendedParamsAV1(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("2000000", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil).Times(2)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentLiveAction})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, "3", rec.VideoPreset)
	assert.Equal(t, []string{"-crf", "27", "-svtav1-params", "tune=0:enable-dlf=0:enable-cdef=0:input-depth=10", "-pix_fmt", "yuv420p10le"}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsAV1Compressed(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("2000000", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", CompressedSource: true, Encoder: encAV1, ContentType: contentLiveAction})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, "3", rec.VideoPreset)
	assert.Equal(t, []string{
		"-crf", "29",
		"-svtav1-params", "tune=0:enable-variance-boost=1:input-depth=10",
		"-pix_fmt", "yuv420p10le",
	}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsAV1Animation(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("720", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentAnimation})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, "3", rec.VideoPreset)
	assert.Equal(t, []string{
		"-crf", "36",
		"-svtav1-params", "tune=0:qp-scale-compress-strength=3:enable-dlf=0:enable-cdef=0:input-depth=10",
		"-g", "300",
		"-pix_fmt", "yuv420p10le",
	}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsAnimationFixesCRF(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	// Animation must not consult source bitrate at all: the mock fails on any probe
	// other than the preset lookup.
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", CompressedSource: true, Encoder: encAV1, ContentType: contentAnimation})
	assert.NoError(t, err)
	assert.Equal(t, []string{
		"-crf", "32",
		"-svtav1-params", "tune=0:qp-scale-compress-strength=3:input-depth=10",
		"-g", "300",
		"-pix_fmt", "yuv420p10le",
	}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsH264(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("2000000", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil).Times(2)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoPixelFormat).Return("yuv420p10le", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", Encoder: encH264, ContentType: contentLiveAction})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, "slow", rec.VideoPreset)
	assert.Equal(t, []string{"-crf", "15", "-tune", "film", "-pix_fmt", "yuv420p10le"}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsH264Compressed(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("2000000", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoPixelFormat).Return("yuv420p10le", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", CompressedSource: true, Encoder: encH264, ContentType: contentLiveAction})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, "slow", rec.VideoPreset)
	assert.Equal(t, []string{"-crf", "17", "-tune", "animation", "-pix_fmt", "yuv420p10le"}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsH264Animation(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("720", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoPixelFormat).Return("yuv420p", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", Encoder: encH264, ContentType: contentAnimation})
	assert.NoError(t, err)
	// CRF 36 maps to 24 for H.264 at 720p, and an 8-bit source stays 8-bit.
	assert.Equal(t, []string{"-crf", "24", "-tune", "animation", "-g", "300"}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsHEVC(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("2000000", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil).Times(2)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", Encoder: encHEVC, ContentType: contentLiveAction})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, "slow", rec.VideoPreset)
	assert.Equal(t, []string{"-crf", "17", "-tune", "grain", "-pix_fmt", "yuv420p10le"}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestGetRecommendedParamsHEVCCompressed(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoBitrate).Return("2000000", nil)
	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", CompressedSource: true, Encoder: encHEVC, ContentType: contentLiveAction})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, "slow", rec.VideoPreset)
	assert.Equal(t, []string{"-crf", "19", "-tune", "animation", "-pix_fmt", "yuv420p10le"}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestContentTypeProfiles(t *testing.T) {
	assert.True(t, contentAnimation.isAnimation())
	assert.True(t, contentOldAnimation.isAnimation())
	assert.False(t, contentLiveAction.isAnimation())
	assert.False(t, contentLiveActionGrainy.isAnimation())

	crf, pinned := contentAnimation.profileCRF(1280)
	assert.True(t, pinned)
	assert.Equal(t, 36, crf)

	crf, pinned = contentAnimation.profileCRF(1920)
	assert.True(t, pinned)
	assert.Equal(t, 32, crf)

	crf, pinned = contentOldAnimation.profileCRF(1280)
	assert.True(t, pinned)
	assert.Equal(t, 40, crf)

	crf, pinned = contentOldAnimation.profileCRF(1920)
	assert.True(t, pinned)
	assert.Equal(t, 36, crf)

	_, pinned = contentLiveAction.profileCRF(1920)
	assert.False(t, pinned)

	// Denoising is orthogonal to CRF: grainy live action keeps the derived value.
	_, pinned = contentLiveActionGrainy.profileCRF(1920)
	assert.False(t, pinned)
}

func TestGetRecommendedParamsOldAnimation(t *testing.T) {
	mockHelper := new(MockHelper)
	originalFfprobeOutput := ffprobeOutput
	ffprobeOutput = mockHelper.ffprobeOutput
	defer func() { ffprobeOutput = originalFfprobeOutput }()

	mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return("1920", nil)

	rec, err := getRecommendedParams(config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentOldAnimation})
	assert.NoError(t, err)
	assert.True(t, rec.HasVideoPrefs)
	assert.Equal(t, []string{
		"-crf", "36",
		"-svtav1-params", "tune=0:qp-scale-compress-strength=3:enable-dlf=0:enable-cdef=0:input-depth=10",
		"-g", "300",
		"-pix_fmt", "yuv420p10le",
	}, rec.VideoArgs)
	mockHelper.AssertExpectations(t)
}

func TestAnimationCRFDependsOnOutputResolution(t *testing.T) {
	tests := []struct {
		name     string
		cfg      config
		srcWidth string
		wantCRF  string
	}{
		{
			name:     "animation 720p",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentAnimation},
			srcWidth: "1280",
			wantCRF:  "36",
		},
		{
			name:     "animation 1080p",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentAnimation},
			srcWidth: "1920",
			wantCRF:  "32",
		},
		{
			name:     "animation 4k",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentAnimation},
			srcWidth: "3840",
			wantCRF:  "32",
		},
		{
			name:     "animation scaled down to 720p",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentAnimation, ScaleValue: "/2"},
			srcWidth: "1920",
			wantCRF:  "36",
		},
		{
			name:     "animation downscaled via resolution",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentAnimation, Resolution: "1280x720"},
			srcWidth: "1920",
			wantCRF:  "36",
		},
		{
			name:     "animation 1080p via resolution",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentAnimation, Resolution: "1920x1080"},
			srcWidth: "1920",
			wantCRF:  "32",
		},
		{
			name:     "old-animation 720p",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentOldAnimation},
			srcWidth: "1280",
			wantCRF:  "40",
		},
		{
			name:     "old-animation 1080p",
			cfg:      config{InputPath: "input.mkv", Encoder: encAV1, ContentType: contentOldAnimation},
			srcWidth: "1920",
			wantCRF:  "36",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockHelper := new(MockHelper)
			originalFfprobeOutput := ffprobeOutput
			ffprobeOutput = mockHelper.ffprobeOutput
			defer func() { ffprobeOutput = originalFfprobeOutput }()

			mockHelper.On("ffprobeOutput", "input.mkv", ffprobeVideoWidth).Return(tt.srcWidth, nil)

			rec, err := getRecommendedParams(tt.cfg)
			assert.NoError(t, err)
			assert.Equal(t, tt.wantCRF, rec.VideoArgs[1])
		})
	}
}
