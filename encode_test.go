package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBuildVideoFiltersGrainyProfileDenoises(t *testing.T) {
	filters, err := buildVideoFilters(config{ContentType: contentLiveActionGrainy})
	assert.NoError(t, err)
	assert.Equal(t, []string{"nlmeans=s=15:p=7:pc=5:r=3:rc=3"}, filters)
}

func TestBuildVideoFiltersGrainyProfileDoesNotSharpen(t *testing.T) {
	// unsharp re-added the detail nlmeans removes, making grainy sources
	// encode larger instead of smaller.
	filters, err := buildVideoFilters(config{ContentType: contentLiveActionGrainy})
	assert.NoError(t, err)
	for _, filter := range filters {
		assert.NotContains(t, filter, "unsharp")
	}
}

func TestBuildVideoFiltersNoDenoiseByDefault(t *testing.T) {
	for _, content := range []contentType{contentLiveAction, contentAnimation, contentOldAnimation} {
		filters, err := buildVideoFilters(config{ContentType: content})
		assert.NoError(t, err)
		assert.Empty(t, filters)
	}
}

func TestBuildVideoFiltersGrainyWithScale(t *testing.T) {
	filters, err := buildVideoFilters(config{
		ContentType: contentLiveActionGrainy,
		Resolution:  "1280x720",
	})
	assert.NoError(t, err)
	assert.Equal(t, []string{"scale=1280:720", "nlmeans=s=15:p=7:pc=5:r=3:rc=3"}, filters)
}

func TestBuildVideoFiltersScaleOrder(t *testing.T) {
	filters, err := buildVideoFilters(config{
		ContentType: contentLiveActionGrainy,
		ScaleValue:  "/2",
	})
	assert.NoError(t, err)
	assert.Len(t, filters, 2)
	assert.True(t, strings.HasPrefix(filters[0], "scale="))
	assert.Equal(t, "nlmeans=s=15:p=7:pc=5:r=3:rc=3", filters[1])
}
