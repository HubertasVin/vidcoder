package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// validateNoUpscale rejects --resolution/--scale values that would enlarge the
// frame. Upscaling spends bits without adding detail, which costs the most on
// SD sources.
func validateNoUpscale(cfg config) error {
	if cfg.Resolution == "" && cfg.ScaleValue == "" {
		return nil
	}

	srcWidth, srcHeight, err := sourceDimensions(cfg.InputPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not probe input dimensions, skipping upscale check: %v\n", err)
		return nil
	}

	outWidth, outHeight, err := outputDimensions(cfg, srcWidth, srcHeight)
	if err != nil {
		return err
	}

	if outWidth > srcWidth || outHeight > srcHeight {
		return fmt.Errorf(
			"refusing to upscale: requested %dx%d but the source is %dx%d; use a smaller --resolution or a scale factor of 1 or less",
			outWidth, outHeight, srcWidth, srcHeight)
	}
	return nil
}

func sourceDimensions(input string) (int, int, error) {
	width, err := getWidth(input)
	if err != nil {
		return 0, 0, err
	}
	height, err := getHeight(input)
	if err != nil {
		return 0, 0, err
	}
	if width <= 0 || height <= 0 {
		return 0, 0, fmt.Errorf("input has no usable video dimensions")
	}
	return width, height, nil
}

func outputWidth(cfg config, srcWidth int) (int, error) {
	if cfg.Resolution == "" && cfg.ScaleValue == "" {
		return srcWidth, nil
	}
	width, _, err := outputDimensions(cfg, srcWidth, 0)
	return width, err
}

func outputDimensions(cfg config, srcWidth, srcHeight int) (int, int, error) {
	if cfg.Resolution != "" {
		parts := strings.Split(cfg.Resolution, "x")
		if len(parts) != 2 {
			return 0, 0, fmt.Errorf("resolution must be in WxH format (e.g. 1280x720): %s", cfg.Resolution)
		}
		width, err := strconv.Atoi(parts[0])
		if err != nil {
			return 0, 0, fmt.Errorf("invalid resolution width: %s", parts[0])
		}
		height, err := strconv.Atoi(parts[1])
		if err != nil {
			return 0, 0, fmt.Errorf("invalid resolution height: %s", parts[1])
		}
		return width, height, nil
	}

	scale, err := parseScaleMultiplier(cfg.ScaleValue)
	if err != nil {
		return 0, 0, err
	}
	// Mirrors scale=trunc(iw*s/2)*2 in buildVideoFilters.
	return int(float64(srcWidth)*scale/2) * 2, int(float64(srcHeight)*scale/2) * 2, nil
}

func parseScaleMultiplier(raw string) (float64, error) {
	switch {
	case strings.HasPrefix(raw, "/"):
		divisor, err := parsePositiveNumber(raw[1:], "invalid scale divisor")
		if err != nil {
			return 0, err
		}
		return 1 / divisor, nil
	case strings.HasPrefix(raw, "*"):
		return parsePositiveNumber(raw[1:], "invalid scale multiplier")
	case strings.HasPrefix(raw, "x"), strings.HasPrefix(raw, "X"):
		return parsePositiveNumber(raw[1:], "invalid scale multiplier")
	default:
		return parsePositiveNumber(raw, "invalid scale factor")
	}
}

func parsePositiveNumber(raw, context string) (float64, error) {
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s: %s", context, raw)
	}
	return value, nil
}
