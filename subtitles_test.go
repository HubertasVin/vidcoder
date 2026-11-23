package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const subtitleProbeJSON = `{
    "streams": [
        {
            "index": 2,
            "codec_name": "subrip",
            "tags": {
                "language": "eng",
                "title": "English"
            }
        },
        {
            "index": 3,
            "codec_name": "subrip",
            "tags": {
                "language": "zho",
                "title": "Traditional Chinese"
            }
        },
        {
            "index": 5,
            "codec_name": "subrip",
            "disposition": {
                "forced": 1
            },
            "tags": {
                "title": "Japanese"
            }
        },
        {
            "index": 6,
            "codec_name": "subrip",
            "tags": {
                "title": "Track 5"
            }
        }
    ]
}`

func TestParseSubtitleStreams(t *testing.T) {
	streams, err := parseSubtitleStreams(subtitleProbeJSON)
	assert.NoError(t, err)
	assert.Equal(t, []subtitleStream{
		{Index: 2, CodecName: "subrip", Language: "eng", Title: "English"},
		{Index: 3, CodecName: "subrip", Language: "zho", Title: "Traditional Chinese"},
		{Index: 5, CodecName: "subrip", Title: "Japanese", Forced: true},
		{Index: 6, CodecName: "subrip", Title: "Track 5"},
	}, streams)
}

func TestParseSubtitleStreams_InvalidJSON(t *testing.T) {
	_, err := parseSubtitleStreams("not json")
	assert.Error(t, err)
}

func TestAnalyzeSubtitleStream(t *testing.T) {
	tests := []struct {
		name        string
		language    string
		title       string
		forced      bool
		wantLang    string
		wantTitle   string
		wantCleared bool
		wantReason  bool
	}{
		// Tag present: a redundant name is removed, anything extra is kept.
		{"redundant name", "eng", "English", false, "", "", true, false},
		{"redundant name upper", "eng", "ENGLISH", false, "", "", true, false},
		{"short code name", "eng", "en", false, "", "", true, false},
		{"noise only name", "eng", "Subtitles", false, "", "", true, false},
		{"full marker", "eng", "English - Full", false, "", "", true, false},
		{"region qualifier", "eng", "English (US)", false, "", "", false, true},
		{"hearing impaired marker", "eng", "SDH", false, "", "", false, true},
		{"hearing impaired with language", "eng", "English SDH", false, "", "", false, true},
		{"closed captions marker", "eng", "English [CC]", false, "", "", false, true},
		{"forced marker", "eng", "English (Forced)", false, "", "", false, true},
		{"commentary marker", "eng", "English Commentary", false, "", "", false, true},
		{"dialect variant", "zho", "Traditional Chinese", false, "", "", false, true},
		{"dialect variant parens", "zho", "Chinese (Simplified)", false, "", "", false, true},
		{"untagged style variant", "chi", "Mandarin", false, "", "", false, true},
		{"regional spanish", "spa", "Spanish (Latin America)", false, "", "", false, true},
		{"regional portuguese", "pt-BR", "Portuguese (Brazil)", false, "", "", false, true},
		{"regional tag is redundant", "pt-BR", "Portuguese", false, "", "", true, false},
		{"bibliographic tag", "fre", "French", false, "", "", true, false},
		{"terminological tag", "fra", "French", false, "", "", true, false},
		{"norwegian variant kept", "nor", "Norwegian (Bokmål)", false, "", "", false, true},
		{"conflicting title", "jpn", "English", false, "", "", false, true},
		{"title without language", "jpn", "Signs & Songs", false, "", "", false, true},
		{"numbering", "eng", "English 2", false, "", "", false, true},

		// No tag: derive one from the title when the language is unambiguous.
		{"derive english", "", "English", false, "eng", "", true, false},
		{"derive japanese", "", "Japanese", false, "jpn", "", true, false},
		{"derive from native name", "", "日本語", false, "jpn", "", true, false},
		{"derive from native accent", "", "Español", false, "spa", "", true, false},
		{"derive from short code", "", "EN", false, "eng", "", true, false},
		{"undef tag is treated as missing", "und", "English", false, "eng", "", true, false},
		{"derive and keep variant", "", "Chinese (Traditional)", false, "chi", "", false, true},
		{"derive and keep native variant", "", "简体中文", false, "chi", "", false, true},
		{"derive and keep commentary", "", "English Commentary", false, "eng", "", false, true},

		// Forced tracks always end up with a plain-language name.
		{"forced unnamed", "eng", "", true, "", forcedSubtitleTitle, false, false},
		{"forced unnamed untagged", "", "", true, "", forcedSubtitleTitle, false, false},
		{"forced redundant title", "eng", "English", true, "", forcedSubtitleTitle, false, false},
		{"forced jargon title", "eng", "English (Forced)", true, "", forcedSubtitleTitle, false, false},
		{"forced signs and songs", "jpn", "Signs & Songs", true, "", forcedSubtitleTitle, false, false},
		{"forced untagged signs", "", "Signs & Songs", true, "", forcedSubtitleTitle, false, false},
		{"forced already named", "eng", forcedSubtitleTitle, true, "", "", false, false},
		{"forced specific title kept", "eng", "English SDH", true, "", "", false, true},

		// Nothing safe to do.
		{"empty title", "eng", "", false, "", "", false, false},
		{"unknown title", "", "Track 5", false, "", "", false, true},
		{"unknown title with tag", "eng", "Track 5", false, "", "", false, true},
		{"two languages", "", "English / French", false, "", "", false, true},
		{"numeric title", "", "2", false, "", "", false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := analyzeSubtitleStream(subtitleStream{
				Index:    1,
				Language: tt.language,
				Title:    tt.title,
				Forced:   tt.forced,
			})
			assert.Equal(t, tt.wantLang, plan.SetLanguage)
			assert.Equal(t, tt.wantTitle, plan.SetTitle)
			assert.Equal(t, tt.wantCleared, plan.ClearTitle)
			if tt.wantReason {
				assert.NotEmpty(t, plan.Reason)
			} else {
				assert.Empty(t, plan.Reason)
			}
			if plan.ClearTitle && plan.Reason != "" {
				t.Errorf("cleared title must not carry a reason, got %q", plan.Reason)
			}
			if plan.ClearTitle && plan.SetTitle != "" {
				t.Error("a title cannot be cleared and set at the same time")
			}
		})
	}
}

func TestSubtitleMetadataArgs_UsesOutputOrder(t *testing.T) {
	streams := []subtitleStream{
		{Index: 2, Language: "zho", Title: "Traditional Chinese"}, // kept
		{Index: 7, Language: "eng", Title: "English"},             // cleared
		{Index: 9, Title: "Japanese"},                             // tagged, cleared
	}

	args := subtitleMetadataArgs(streams)

	assert.Equal(t, []string{
		"-metadata:s:s:1", "title=",
		"-metadata:s:s:2", "language=jpn",
		"-metadata:s:s:2", "title=",
	}, args)
}

func TestSubtitleMetadataArgs_NoChanges(t *testing.T) {
	args := subtitleMetadataArgs([]subtitleStream{
		{Index: 2, Language: "eng", Title: ""},
	})
	assert.Empty(t, args)
}

func TestNormalizeLanguageTag(t *testing.T) {
	tests := map[string]string{
		"eng":     "eng",
		"en":      "eng",
		"EN":      "eng",
		"zho":     "chi",
		"chi":     "chi",
		"zh-Hant": "chi",
		"pt-BR":   "por",
		"fra":     "fre",
		"deu":     "ger",
		"":        "",
		"und":     "",
		"none":    "",
		"und-UND": "",
		"kk":      "kaz",
		"klingon": "klingon",
	}
	for input, want := range tests {
		assert.Equal(t, want, normalizeLanguageTag(input), input)
	}
}

func TestSubtitleStreamSelection_SkipsUnsupportedCodecs(t *testing.T) {
	originalRunFfprobe := runFfprobe
	runFfprobe = func(args ...string) (string, error) {
		return `{"streams":[
			{"index":4,"codec_name":"ass","tags":{"language":"eng","title":"English"}},
			{"index":2,"codec_name":"subrip","tags":{"language":"jpn","title":"Japanese"}},
			{"index":3,"codec_name":"mov_text","tags":{"language":"fre","title":"French"}}
		]}`, nil
	}
	defer func() { runFfprobe = originalRunFfprobe }()

	kept, maps, err := subtitleStreamSelection("input.mp4")
	assert.NoError(t, err)
	assert.Equal(t, []subtitleStream{
		{Index: 2, CodecName: "subrip", Language: "jpn", Title: "Japanese"},
		{Index: 4, CodecName: "ass", Language: "eng", Title: "English"},
	}, kept)
	assert.Equal(t, []string{"-map", "0:2", "-map", "0:4"}, maps)

	// Output ordinals must follow the kept streams, not the input indices.
	assert.Equal(t, []string{
		"-metadata:s:s:0", "title=",
		"-metadata:s:s:1", "title=",
	}, subtitleMetadataArgs(kept))
}

func TestSubtitleStreamSelection_ProbeFailure(t *testing.T) {
	originalRunFfprobe := runFfprobe
	runFfprobe = func(args ...string) (string, error) {
		return "", assert.AnError
	}
	defer func() { runFfprobe = originalRunFfprobe }()

	kept, maps, err := subtitleStreamSelection("input.mkv")
	assert.NoError(t, err)
	assert.Nil(t, kept)
	assert.Equal(t, []string{"-map", "0:s?"}, maps)
}

func TestSubtitleStreamSelection_DropsUnidentified(t *testing.T) {
	originalRunFfprobe := runFfprobe
	runFfprobe = func(args ...string) (string, error) {
		return `{"streams":[
			{"index":2,"codec_name":"subrip","tags":{"language":"eng"}},
			{"index":3,"codec_name":"subrip","tags":{}},
			{"index":4,"codec_name":"hdmv_pgs_subtitle","tags":{"language":"und"}},
			{"index":5,"codec_name":"subrip","disposition":{"forced":1},"tags":{}}
		]}`, nil
	}
	defer func() { runFfprobe = originalRunFfprobe }()

	kept, maps, err := subtitleStreamSelection("input.mkv")
	assert.NoError(t, err)

	// Streams 3 and 4 identify neither a language nor a name, so they are not
	// copied. Stream 5 is forced, so it gets a generated name and stays.
	assert.Equal(t, []subtitleStream{
		{Index: 2, CodecName: "subrip", Language: "eng"},
		{Index: 5, CodecName: "subrip", Forced: true},
	}, kept)
	assert.Equal(t, []string{"-map", "0:2", "-map", "0:5"}, maps)
	assert.Equal(t, []string{
		"-metadata:s:s:1", "title=" + forcedSubtitleTitle,
	}, subtitleMetadataArgs(kept))
}
