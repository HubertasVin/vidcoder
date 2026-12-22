package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

var osStat = os.Stat

type encoderType string

const (
	encH264 encoderType = "H264"
	encAV1  encoderType = "AV1"
	encHEVC encoderType = "HEVC"
)

// contentType selects a tuning profile. The animation profile targets flat
// colour, hard edges and long static shots; live-action keeps the generic
// behaviour.
type contentType string

const (
	contentLiveAction       contentType = "live-action"
	contentLiveActionGrainy contentType = "live-action-grainy"
	contentAnimation        contentType = "animation"
	contentOldAnimation     contentType = "old-animation"
)

const (
	animationCRF = 36
	// oldAnimationCRF is for animation mastered from noise-heavy sources:
	// SD-sourced upscales and grainy WEB-DLs, where bits go on reproducing
	// grain, so CRF moves the rate far less than it does on clean cels.
	oldAnimationCRF = 40
	// animationHDCRFReduction lowers CRF for 1080p and up animation output,
	// where fine detail needs more bits to stay clean.
	animationHDCRFReduction = 4
	// animationHDMinWidth is the output width from which animation CRF drops.
	animationHDMinWidth = 1700
	// animationGop keeps a longer keyframe interval
	animationGop = 300
	// animationQpScale compresses QP range, draining bits from flat regions
	animationQpScale = "3"
)

// isAnimation reports whether the content is tuned with the animation profile.
func (c contentType) isAnimation() bool {
	return c == contentAnimation || c == contentOldAnimation
}

// profileCRF returns the fixed CRF for profiles that pin it, and false for
// live-action, which derives CRF from resolution and source bitrate.
// Animation output at 1080p and up gets a lower CRF.
func (c contentType) profileCRF(outputWidth int) (int, bool) {
	delta := 0
	if outputWidth >= animationHDMinWidth {
		delta = -animationHDCRFReduction
	}
	switch c {
	case contentAnimation:
		return animationCRF + delta, true
	case contentOldAnimation:
		return oldAnimationCRF + delta, true
	}
	return 0, false
}

func parseContentType(s string) (contentType, error) {
	switch s {
	case "", string(contentLiveAction):
		return contentLiveAction, nil
	case string(contentAnimation):
		return contentAnimation, nil
	case string(contentOldAnimation):
		return contentOldAnimation, nil
	case string(contentLiveActionGrainy):
		return contentLiveActionGrainy, nil
	default:
		return "", fmt.Errorf("invalid content type: %s (valid: live-action, live-action-grainy, animation, old-animation)", s)
	}
}

func parseEncoder(s string) (encoderType, error) {
	switch s {
	case "H264":
		return encH264, nil
	case "AV1":
		return encAV1, nil
	case "HEVC":
		return encHEVC, nil
	default:
		return "", fmt.Errorf("invalid encoder: %s (valid: H264, AV1, HEVC)", s)
	}
}

func (e encoderType) codec() string {
	switch e {
	case encH264:
		return "libx264"
	case encAV1:
		return "libsvtav1"
	case encHEVC:
		return "libx265"
	}
	return ""
}

func (e encoderType) mapCRF(av1CRF int) int {
	switch e {
	case encH264:
		return av1CRF - 12
	case encAV1:
		return av1CRF
	case encHEVC:
		return av1CRF - 10
	}
	return av1CRF
}

func (e encoderType) mapPreset(av1Preset string) string {
	switch e {
	case encH264, encHEVC:
		switch av1Preset {
		case "2":
			return "slower"
		case "3":
			return "slow"
		case "5":
			return "medium"
		default:
			return "slow"
		}
	default:
		return av1Preset
	}
}

type recommendedParams struct {
	VideoArgs     []string
	VideoPreset   string
	HasVideoPrefs bool
}

func getRecommendedParams(cfg config) (recommendedParams, error) {
	var rec recommendedParams
	input := cfg.InputPath

	pixFmt, err := recommendPixFmt(input, cfg.Encoder)
	if err != nil {
		return rec, err
	}

	outWidth := 0
	if cfg.ContentType.isAnimation() {
		outWidth, err = recommendedOutputWidth(cfg)
		if err != nil {
			return rec, err
		}
	}

	crf, err := recommendationCRF(input, cfg.CompressedSource, cfg.ContentType, outWidth)
	if err != nil {
		return rec, err
	}

	encParams, err := recommendEncoderParams(cfg.CompressedSource, cfg.Encoder, cfg.ContentType, pixFmt)
	if err != nil {
		return rec, err
	}
	rec.VideoArgs = append([]string{"-crf", strconv.Itoa(cfg.Encoder.mapCRF(crf))}, encParams...)

	if cfg.ContentType.isAnimation() {
		rec.VideoArgs = append(rec.VideoArgs, "-g", strconv.Itoa(animationGop))
	}

	rec.VideoPreset, err = recommendPreset(input, cfg.Encoder)
	if err != nil {
		return rec, err
	}
	if pixFmt != "" {
		rec.VideoArgs = append(rec.VideoArgs, "-pix_fmt", pixFmt)
	}
	rec.HasVideoPrefs = true

	return rec, nil
}

// recommendedOutputWidth returns the encoded picture width for animation
// profiles, accounting for --resolution and --scale.
func recommendedOutputWidth(cfg config) (int, error) {
	srcWidth := 0
	if cfg.Resolution == "" {
		width, err := getWidth(cfg.InputPath)
		if err != nil {
			return 0, err
		}
		srcWidth = width
	}
	return outputWidth(cfg, srcWidth)
}

func recommendationCRF(input string, compressedSource bool, content contentType, outputWidth int) (int, error) {
	if crf, pinned := content.profileCRF(outputWidth); pinned {
		return crf, nil
	}

	crf, err := recommendCRF(input)
	if err != nil {
		return 0, err
	}
	if compressedSource {
		crf += 2
	}
	return crf, nil
}

// recommendPixFmt returns the output pixel format. AV1/HEVC get 10-bit
// preventing banding in fades/gradients. H.264 stays 8-bit.
func recommendPixFmt(input string, enc encoderType) (string, error) {
	if enc != encH264 {
		return "yuv420p10le", nil
	}

	pixFmt, err := ffprobeOutput(input, ffprobeVideoPixelFormat)
	if err != nil {
		return "", err
	}

	if is10Bit(pixFmt) {
		return "yuv420p10le", nil
	}
	return "", nil
}

func recommendEncoderParams(compressedSource bool, enc encoderType, content contentType, pixFmt string) ([]string, error) {
	switch enc {
	case encAV1:
		return recommendSVTAV1Args(pixFmt, compressedSource, content), nil
	case encH264:
		if content.isAnimation() {
			return []string{"-tune", "animation"}, nil
		}
		tune := "film"
		if compressedSource {
			tune = "animation"
		}
		return []string{"-tune", tune}, nil
	case encHEVC:
		if content.isAnimation() {
			return []string{"-tune", "animation"}, nil
		}
		tune := "grain"
		if compressedSource {
			tune = "animation"
		}
		return []string{"-tune", tune}, nil
	}
	return nil, nil
}

func recommendSVTAV1Args(pixFmt string, compressedSource bool, content contentType) []string {
	svtParams := "tune=0"

	if content.isAnimation() {
		svtParams += ":qp-scale-compress-strength=" + animationQpScale
	}

	if compressedSource && !content.isAnimation() {
		// Keep source detail in already-degraded live-action footage.
		svtParams += ":enable-variance-boost=1"
	} else if !compressedSource {
		svtParams += ":enable-dlf=0:enable-cdef=0"
	}

	if is10Bit(pixFmt) {
		svtParams += ":input-depth=10"
	}
	return []string{"-svtav1-params", svtParams}
}

func recommendCRF(input string) (int, error) {
	width, err := getWidth(input)
	if err != nil {
		return 0, err
	}

	rate, err := getVideoBitrate(input)
	if err != nil {
		return 0, err
	}

	return resAndRateToCRF(width, rate), nil
}

func recommendPreset(input string, enc encoderType) (string, error) {
	widthRaw, err := ffprobeOutput(input, ffprobeVideoWidth)
	if err != nil {
		return "", err
	}

	width, err := strconv.Atoi(strings.TrimSpace(widthRaw))
	if err != nil {
		return enc.mapPreset("3"), nil
	}
	var av1Preset string
	if width >= 3840 {
		av1Preset = "2"
	} else {
		av1Preset = "3"
	}
	return enc.mapPreset(av1Preset), nil
}

func getVideoBitrate(input string) (int, error) {
	if videoRate, err := getRealVideoBitrate(input); err == nil {
		if videoRate > 0 {
			return videoRate, nil
		}
	} else {
		return 0, err
	}

	totalRate, err := getTotalBitrate(input)
	if err != nil {
		return 0, err
	}

	audioRate, err := getAudioBitrate(input)
	if err != nil {
		return 0, err
	}

	videoRate := totalRate - audioRate
	if videoRate < 0 {
		return 0, nil
	}

	return videoRate, nil
}

func getTotalBitrate(input string) (int, error) {
	duration, err := getDuration(input)
	if err != nil {
		return 0, err
	}

	info, err := osStat(input)
	if err != nil {
		return 0, err
	}
	totalRate := int((float64(info.Size()) * 8.0) / duration)

	return totalRate, nil
}

func resAndRateToCRF(res, rate int) int {
	switch {
	case res >= 3840:
		return rateToCrfWithThreshold(rate, 5_000_000)
	case res >= 1920:
		return rateToCrfWithThreshold(rate, 2_000_000)
	case res >= 720:
		return rateToCrfWithThreshold(rate, 1_000_000)
	default:
		return 27
	}
}

func rateToCrfWithThreshold(rate, threshold int) int {
	if rate >= threshold {
		return 27
	} else {
		return 28
	}
}

func is10Bit(pixFmt string) bool {
	return strings.Contains(pixFmt, "10le") || strings.Contains(pixFmt, "10be")
}
