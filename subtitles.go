package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
)

// subtitleStream is a single subtitle track as reported by ffprobe.
type subtitleStream struct {
	Index     int
	CodecName string
	Language  string
	Title     string
	Forced    bool
}

type ffprobeSubtitleStreams struct {
	Streams []struct {
		Index       int               `json:"index"`
		CodecName   string            `json:"codec_name"`
		Tags        map[string]string `json:"tags"`
		Disposition struct {
			Forced int `json:"forced"`
		} `json:"disposition"`
	} `json:"streams"`
}

// parseSubtitleStreams reads the JSON emitted by ffprobe -of json.
func parseSubtitleStreams(raw string) ([]subtitleStream, error) {
	var probe ffprobeSubtitleStreams
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return nil, fmt.Errorf("decoding ffprobe subtitle streams: %w", err)
	}

	streams := make([]subtitleStream, 0, len(probe.Streams))
	for _, s := range probe.Streams {
		streams = append(streams, subtitleStream{
			Index:     s.Index,
			CodecName: s.CodecName,
			Language:  probeTag(s.Tags, "language"),
			Title:     probeTag(s.Tags, "title"),
			Forced:    s.Disposition.Forced == 1,
		})
	}
	return streams, nil
}

func probeTag(tags map[string]string, name string) string {
	for key, value := range tags {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

// subtitleTrackPlan describes the tag changes for one subtitle track.
type subtitleTrackPlan struct {
	Stream      subtitleStream
	SetLanguage string // language to write; empty means keep what the stream has
	SetTitle    string // title to write; empty means leave the title alone
	ClearTitle  bool
	Reason      string // why the title is kept, empty when it is removed or absent
}

// forcedSubtitleTitle names a forced track in plain words. "Forced" is
// container jargon: the track is not the full subtitle, only the parts a
// viewer with the film's own language cannot follow.
const forcedSubtitleTitle = "Foreign dialogue & signs"

// subtitleMetadataArgs returns -metadata arguments that normalise subtitle track
// names for the given output order (streams[0] is output subtitle stream 0).
func subtitleMetadataArgs(streams []subtitleStream) []string {
	var args []string

	for ordinal, stream := range streams {
		plan := analyzeSubtitleStream(stream)
		spec := fmt.Sprintf("-metadata:s:s:%d", ordinal)

		var actions []string

		if plan.SetLanguage != "" {
			args = append(args, spec, "language="+plan.SetLanguage)
			actions = append(actions, "tagged "+plan.SetLanguage)
		}
		if plan.ClearTitle {
			args = append(args, spec, "title=")
			actions = append(actions, fmt.Sprintf("removed title %q", stream.Title))
		}
		if plan.SetTitle != "" {
			args = append(args, spec, "title="+plan.SetTitle)
			actions = append(actions, fmt.Sprintf("named %q", plan.SetTitle))
		}

		switch {
		case len(actions) > 0:
			fmt.Fprintf(os.Stderr, "Subtitle stream %d: %s\n", stream.Index, strings.Join(actions, ", "))
		case plan.Reason != "":
			fmt.Fprintf(os.Stderr, "Subtitle stream %d: kept title %q (%s)\n", stream.Index, stream.Title, plan.Reason)
		}
	}

	return args
}

// analyzeSubtitleStream decides whether a track's title can be dropped, whether
// a missing language tag can be derived from the title, and how a forced track
// should be named.
//
// A title is only removed when it is fully explained by the language tag, so
// anything a tag cannot express (script variants such as Simplified/Traditional
// Chinese, Latin American Spanish, SDH/commentary markers, numbering) keeps the
// title.
func analyzeSubtitleStream(stream subtitleStream) subtitleTrackPlan {
	plan := subtitleTrackPlan{Stream: stream}
	title := strings.TrimSpace(stream.Title)

	if title == "" {
		if stream.Forced {
			plan.SetTitle = forcedSubtitleTitle
		}
		return plan
	}

	code, extra, ambiguous := parseSubtitleTitle(title)
	current := normalizeLanguageTag(stream.Language)

	switch {
	case ambiguous:
		plan.Reason = "title names more than one language"

	case current != "":
		switch {
		case extra != "":
			plan.Reason = "title carries detail the language tag cannot express"
		case code != "" && code != current:
			plan.Reason = fmt.Sprintf("title language %s conflicts with tag %s", code, current)
		default:
			plan.ClearTitle = true
		}

	case code != "":
		plan.SetLanguage = code
		if extra != "" {
			plan.Reason = "title carries detail the language tag cannot express"
		} else {
			plan.ClearTitle = true
		}

	default:
		plan.Reason = "no language could be derived from the title"
	}

	// A forced track is never left unnamed: a flag the viewer may not see is
	// not a name. Titles that only restate "forced"/"signs & songs" are
	// replaced with a plain description, anything more specific is kept.
	if stream.Forced {
		switch {
		case strings.EqualFold(title, forcedSubtitleTitle):
			plan.ClearTitle = false
			plan.Reason = ""
		case plan.ClearTitle || forcedMarkerOnly(extra):
			plan.ClearTitle = false
			plan.SetTitle = forcedSubtitleTitle
			plan.Reason = ""
		}
	}

	return plan
}

// subtitleStreamUnidentified reports whether a track says nothing about itself:
// no language tag, no title, and no forced flag that would earn it a name.
func subtitleStreamUnidentified(stream subtitleStream) bool {
	return !stream.Forced &&
		normalizeLanguageTag(stream.Language) == "" &&
		strings.TrimSpace(stream.Title) == ""
}

// forcedMarkerOnly reports whether the leftover title text does nothing but
// restate that the track is a partial one.
func forcedMarkerOnly(extra string) bool {
	if extra == "" {
		return false
	}
	for _, token := range strings.Fields(extra) {
		if !forcedTitleMarker[token] {
			return false
		}
	}
	return true
}

var forcedTitleMarker = map[string]bool{
	"forced": true, "for": true,
	"narrative": true,
	"signs":     true, "sign": true, "songs": true, "song": true,
	"partial": true, "foreign": true, "only": true, "parts": true, "part": true,
	"dialogue": true, "dialog": true, "speech": true,
}

// parseSubtitleTitle extracts a language code from a track title and returns
// whatever text is left over. extra is empty when the title says nothing more
// than the language plus generic words such as "subtitles" or "full".
func parseSubtitleTitle(title string) (code string, extra string, ambiguous bool) {
	normalised := normalizeSubtitleTitle(title)
	normalised, codes := stripNativeLanguageAliases(normalised)

	if c, ok := iso639_1ToB[normalised]; ok {
		return c, "", false
	}

	var residual []string
	tokens := strings.Fields(normalised)
	for i := 0; i < len(tokens); {
		matched := false
		for n := 3; n >= 1; n-- {
			if i+n > len(tokens) {
				continue
			}
			phrase := strings.Join(tokens[i:i+n], " ")
			if c, ok := subtitleLanguageByPhrase[phrase]; ok {
				codes[c] = true
				i += n
				matched = true
				break
			}
		}
		if !matched {
			residual = append(residual, tokens[i])
			i++
		}
	}

	switch len(codes) {
	case 0:
		code = ""
	case 1:
		for c := range codes {
			code = c
		}
	default:
		return "", "", true
	}

	for _, token := range residual {
		if subtitleTitleNoise[token] {
			continue
		}
		extra = strings.TrimSpace(extra + " " + token)
	}

	return code, extra, false
}

func normalizeSubtitleTitle(title string) string {
	var b strings.Builder
	pendingSpace := false
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			pendingSpace = false
			b.WriteRune(r)
			continue
		}
		pendingSpace = true
	}
	return b.String()
}

// stripNativeLanguageAliases removes non-ASCII language names from a normalised
// title, collecting the codes they imply.
func stripNativeLanguageAliases(normalised string) (string, map[string]bool) {
	codes := make(map[string]bool)
	for _, alias := range nativeAliasOrder {
		if !strings.Contains(normalised, alias.name) {
			continue
		}
		codes[alias.code] = true
		normalised = strings.ReplaceAll(normalised, alias.name, " ")
	}
	return strings.Join(strings.Fields(normalised), " "), codes
}

// normalizeLanguageTag maps a language tag to the ISO 639-2/B form used for
// comparison, returning "" when the tag carries no language.
func normalizeLanguageTag(tag string) string {
	trimmed := strings.ToLower(strings.TrimSpace(tag))
	if trimmed == "" {
		return ""
	}
	if i := strings.IndexAny(trimmed, "-_"); i >= 0 {
		trimmed = trimmed[:i]
	}
	switch trimmed {
	case "und", "unk", "zxx", "mul", "none":
		return ""
	}
	if code, ok := iso639_1ToB[trimmed]; ok {
		return code
	}
	if code, ok := iso639_2ToB[trimmed]; ok {
		return code
	}
	return trimmed
}

type nativeAlias struct {
	name string
	code string
}

// nativeAliasOrder lists non-ASCII language names longest first so that e.g.
// 日本語 is removed as a whole before 日本.
var nativeAliasOrder = func() []nativeAlias {
	byName := map[string]string{
		"日本語": "jpn", "日本": "jpn",
		"中文": "chi", "漢語": "chi", "汉语": "chi", "普通话": "chi", "國語": "chi", "国语": "chi",
		"한국어": "kor", "한글": "kor",
		"русский": "rus", "українська": "ukr", "беларуская": "bel",
		"español": "spa", "português": "por", "français": "fre", "deutsch": "ger",
		"italiano": "ita", "nederlands": "dut", "svenska": "swe", "norsk": "nor",
		"dansk": "dan", "suomi": "fin", "polski": "pol", "čeština": "cze",
		"slovenčina": "slo", "magyar": "hun", "română": "rum", "hrvatski": "hrv",
		"srpski": "srp", "српски": "srp", "euskara": "baq", "català": "cat",
		"galego": "glg", "türkçe": "tur", "ελληνικά": "gre", "עברית": "heb",
		"العربية": "ara", "हिन्दी": "hin", "ไทย": "tha", "tiếng việt": "vie",
		"ქართული": "geo", "հայերեն": "arm",
	}

	aliases := make([]nativeAlias, 0, len(byName))
	for name, code := range byName {
		aliases = append(aliases, nativeAlias{name: name, code: code})
	}
	sort.Slice(aliases, func(i, j int) bool {
		return len([]rune(aliases[i].name)) > len([]rune(aliases[j].name))
	})
	return aliases
}()

// subtitleTitleNoise are title words that add nothing once a track is tagged.
var subtitleTitleNoise = map[string]bool{
	"subtitle": true, "subtitles": true, "subs": true, "sub": true,
	"track": true, "text": true, "plain": true, "full": true,
	"complete": true, "normal": true, "main": true, "default": true,
	"standard": true, "regular": true,
}

// iso639_1ToB maps two letter codes to the ISO 639-2/B code for that language.
var iso639_1ToB = map[string]string{
	"af": "afr", "am": "amh", "ar": "ara", "az": "aze", "ba": "bak",
	"be": "bel", "bg": "bul", "bn": "ben", "bs": "bos", "ca": "cat",
	"cs": "cze", "cy": "wel", "da": "dan", "de": "ger", "el": "gre",
	"en": "eng", "eo": "epo", "es": "spa", "et": "est", "eu": "baq",
	"fa": "per", "fi": "fin", "fil": "fil", "fr": "fre", "ga": "gle",
	"gl": "glg", "gu": "guj", "ha": "hau", "he": "heb", "hi": "hin",
	"hr": "hrv", "hu": "hun", "hy": "arm", "id": "ind", "is": "ice",
	"it": "ita", "ja": "jpn", "ka": "geo", "kk": "kaz", "km": "khm",
	"kn": "kan", "ko": "kor", "la": "lat", "lo": "lao", "lt": "lit",
	"lv": "lav", "mk": "mac", "ml": "mal", "mn": "mon", "mr": "mar",
	"ms": "may", "my": "bur", "nb": "nob", "ne": "nep", "nl": "dut",
	"nn": "nno", "no": "nor", "pa": "pan", "pl": "pol", "pt": "por",
	"ro": "rum", "ru": "rus", "si": "sin", "sk": "slo", "sl": "slv",
	"sq": "alb", "sr": "srp", "sv": "swe", "sw": "swa", "ta": "tam",
	"te": "tel", "th": "tha", "tl": "tgl", "tr": "tur", "uk": "ukr",
	"ur": "urd", "uz": "uzb", "vi": "vie", "yo": "yor", "zh": "chi",
	"zu": "zul",
}

// iso639_2ToB maps ISO 639-2/T (and a few bibliographic variants) to 639-2/B.
var iso639_2ToB = map[string]string{
	"alb": "alb", "sqi": "alb",
	"arm": "arm", "hye": "arm",
	"baq": "baq", "eus": "baq",
	"bur": "bur", "mya": "bur",
	"chi": "chi", "zho": "chi",
	"cze": "cze", "ces": "cze",
	"dut": "dut", "nld": "dut",
	"fre": "fre", "fra": "fre",
	"geo": "geo", "kat": "geo",
	"ger": "ger", "deu": "ger",
	"gre": "gre", "ell": "gre",
	"ice": "ice", "isl": "ice",
	"mac": "mac", "mkd": "mac",
	"may": "may", "msa": "may",
	"per": "per", "fas": "per",
	"rum": "rum", "ron": "rum",
	"slo": "slo", "slk": "slo",
	"tib": "tib", "bod": "tib",
	"wel": "wel", "cym": "wel",
}

// subtitleLanguageByPhrase maps a normalised phrase to an ISO 639-2/B code.
//
// Language varieties that share a single tag (Mandarin, Cantonese, Bokmål,
// Nynorsk and similar) are deliberately absent: for those the title is the only
// place the variety is recorded, so it is kept.
var subtitleLanguageByPhrase = map[string]string{
	"english": "eng", "eng": "eng",
	"japanese": "jpn", "jpn": "jpn", "nihongo": "jpn", "nihon go": "jpn",
	"chinese": "chi", "chi": "chi", "zho": "chi", "putonghua": "chi",
	"korean": "kor", "kor": "kor",
	"spanish": "spa", "spa": "spa", "espanol": "spa", "castellano": "spa", "castilian": "spa",
	"portuguese": "por", "por": "por", "portugues": "por",
	"french": "fre", "fre": "fre", "fra": "fre", "francais": "fre",
	"german": "ger", "ger": "ger", "deu": "ger", "deutsch": "ger",
	"italian": "ita", "ita": "ita", "italiano": "ita",
	"russian": "rus", "rus": "rus", "russkiy": "rus",
	"arabic": "ara", "ara": "ara",
	"hindi": "hin", "hin": "hin",
	"turkish": "tur", "tur": "tur", "turkce": "tur",
	"polish": "pol", "pol": "pol", "polski": "pol",
	"dutch": "dut", "dut": "dut", "nld": "dut", "nederlands": "dut",
	"swedish": "swe", "swe": "swe", "svenska": "swe",
	"norwegian": "nor", "nor": "nor", "norsk": "nor",
	"danish": "dan", "dan": "dan", "dansk": "dan",
	"finnish": "fin", "fin": "fin", "suomi": "fin",
	"greek": "gre", "gre": "gre", "ell": "gre",
	"hebrew": "heb", "heb": "heb",
	"ukrainian": "ukr", "ukr": "ukr",
	"czech": "cze", "cze": "cze", "ces": "cze", "cestina": "cze",
	"slovak": "slo", "slo": "slo", "slk": "slo", "slovencina": "slo",
	"hungarian": "hun", "hun": "hun", "magyar": "hun",
	"romanian": "rum", "rum": "rum", "ron": "rum", "romana": "rum",
	"bulgarian": "bul", "bul": "bul",
	"croatian": "hrv", "hrv": "hrv", "hrvatski": "hrv",
	"serbian": "srp", "srp": "srp", "srpski": "srp",
	"slovenian": "slv", "slv": "slv", "slovene": "slv",
	"bosnian": "bos", "bos": "bos",
	"macedonian": "mac", "mac": "mac", "mkd": "mac",
	"albanian": "alb", "alb": "alb", "sqi": "alb",
	"estonian": "est", "est": "est",
	"latvian": "lav", "lav": "lav",
	"lithuanian": "lit", "lit": "lit",
	"icelandic": "ice", "ice": "ice", "isl": "ice",
	"irish": "gle", "gle": "gle",
	"welsh": "wel", "wel": "wel", "cym": "wel",
	"basque": "baq", "baq": "baq", "eus": "baq", "euskara": "baq",
	"catalan": "cat", "cat": "cat", "catala": "cat",
	"galician": "glg", "glg": "glg", "galego": "glg",
	"thai": "tha", "tha": "tha",
	"vietnamese": "vie", "vie": "vie",
	"indonesian": "ind", "ind": "ind",
	"malay": "may", "may": "may", "msa": "may", "melayu": "may",
	"tagalog": "tgl", "tgl": "tgl", "filipino": "fil", "fil": "fil",
	"bengali": "ben", "ben": "ben", "bangla": "ben",
	"tamil": "tam", "tam": "tam",
	"telugu": "tel", "tel": "tel",
	"malayalam": "mal", "mal": "mal",
	"kannada": "kan", "kan": "kan",
	"marathi": "mar", "mar": "mar",
	"gujarati": "guj", "guj": "guj",
	"punjabi": "pan", "pan": "pan", "panjabi": "pan",
	"urdu": "urd", "urd": "urd",
	"nepali": "nep", "nep": "nep",
	"sinhala": "sin", "sin": "sin", "sinhalese": "sin",
	"khmer": "khm", "khm": "khm", "lao": "lao",
	"burmese": "bur", "bur": "bur", "mya": "bur",
	"georgian": "geo", "geo": "geo", "kat": "geo",
	"armenian": "arm", "arm": "arm", "hye": "arm",
	"azerbaijani": "aze", "aze": "aze",
	"kazakh": "kaz", "kaz": "kaz",
	"uzbek": "uzb", "uzb": "uzb",
	"mongolian": "mon", "mon": "mon",
	"persian": "per", "per": "per", "fas": "per", "farsi": "per",
	"swahili": "swa", "swa": "swa", "kiswahili": "swa",
	"amharic": "amh", "amh": "amh",
	"yoruba": "yor", "yor": "yor",
	"hausa": "hau", "hau": "hau",
	"zulu": "zul", "zul": "zul",
	"afrikaans": "afr", "afr": "afr",
	"latin": "lat", "lat": "lat",
	"esperanto": "epo", "epo": "epo",

	// Two letter codes are accepted as standalone words only; codes that are
	// also ordinary English words (it, is, no, am, my, so, as, be, he, la) are
	// left out so that a title such as "No" is never read as Norwegian.
	"en": "eng", "ja": "jpn", "ko": "kor", "zh": "chi", "es": "spa", "pt": "por",
	"fr": "fre", "de": "ger", "ru": "rus", "ar": "ara", "hi": "hin", "tr": "tur",
	"pl": "pol", "nl": "dut", "sv": "swe", "da": "dan", "fi": "fin", "el": "gre",
	"uk": "ukr", "cs": "cze", "sk": "slo", "hu": "hun", "ro": "rum", "bg": "bul",
	"hr": "hrv", "sr": "srp", "sl": "slv", "bs": "bos", "mk": "mac", "sq": "alb",
	"et": "est", "lv": "lav", "lt": "lit", "ga": "gle", "cy": "wel", "eu": "baq",
	"ca": "cat", "gl": "glg", "th": "tha", "vi": "vie", "id": "ind", "ms": "may",
	"tl": "tgl", "bn": "ben", "ta": "tam", "te": "tel", "ml": "mal", "kn": "kan",
	"mr": "mar", "gu": "guj", "pa": "pan", "ur": "urd", "ne": "nep", "si": "sin",
	"km": "khm", "lo": "lao", "kk": "kaz", "uz": "uzb", "mn": "mon", "fa": "per",
	"sw": "swa", "yo": "yor", "ha": "hau", "zu": "zul", "af": "afr", "eo": "epo",
}
