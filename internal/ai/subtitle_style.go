package ai

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keep translation memory local to one video. Only accept literal pairs from
// successfully translated cues, and only send entries relevant to the next batch.
type subtitleTerm struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

type subtitleGlossary []subtitleTerm

func (g *subtitleGlossary) learn(source, translated string, terms []subtitleTerm) {
	for _, term := range terms {
		term.Source = strings.TrimSpace(term.Source)
		term.Target = strings.TrimSpace(term.Target)
		if term.Source == "" || term.Target == "" || len(term.Source) > 96 || len(term.Target) > 96 ||
			!strings.Contains(source, term.Source) || !strings.Contains(translated, term.Target) {
			continue
		}
		known := false
		for _, prev := range *g {
			if prev.Source == term.Source {
				known = true
				break
			}
		}
		if !known && len(*g) < 128 {
			*g = append(*g, term)
		}
	}
}

func (g subtitleGlossary) relevant(lines []string, limit int) []subtitleTerm {
	var result []subtitleTerm
	for _, term := range g {
		size := len(term.Source) + len(term.Target) + 27
		if size > limit {
			continue
		}
		for _, line := range lines {
			if strings.Contains(line, term.Source) {
				result = append(result, term)
				limit -= size
				break
			}
		}
	}
	return result
}

func chanTranslation(source, target string) string {
	source = strings.ToLower(strings.ReplaceAll(source, "_", "-"))
	target = strings.ToLower(strings.ReplaceAll(target, "_", "-"))
	lang, _, _ := strings.Cut(source, "-")
	if lang != "ja" {
		return ""
	}
	switch target {
	case "zh-hant", "zh-tw", "zh-hk", "zh-mo", "zh-hant-tw", "zh-hant-hk":
		return "醬"
	case "zh", "zh-hans", "zh-cn", "zh-sg", "zh-hans-cn":
		return "酱"
	}
	return ""
}

const sentenceMarks = ".。｡!?！？…؟۔।"
const closingMarks = "’”」』】）)]»\"'♪♫ "

func cleanSubtitle(source, text, chanSuffix string) string {
	source = strings.TrimRight(strings.TrimSpace(source), closingMarks)
	text = strings.TrimSpace(text)
	body := strings.TrimRight(text, closingMarks)
	tail := text[len(body):]
	bare := strings.TrimRight(body, sentenceMarks)
	last, _ := utf8.DecodeLastRuneInString(source)
	// Do not turn unpunctuated lyric fragments into complete sentences.
	// Leave punctuation-only cues and dotted initialisms intact.
	if bare != "" && !strings.ContainsRune(sentenceMarks, last) {
		word := bare[strings.LastIndexByte(bare, ' ')+1:]
		if body != bare+"." || !strings.Contains(word, ".") {
			body = strings.TrimSpace(bare)
		}
	}
	// Restrict the fallback to a trailing honorific in both cues. In particular,
	// do not rewrite Japanese words such as ちゃんと or invent missing names.
	if chanSuffix != "" && strings.HasSuffix(strings.TrimRight(source, sentenceMarks), "ちゃん") {
		base := strings.TrimRight(body, sentenceMarks)
		for _, suffix := range []string{"ちゃん", "酱", "醬"} {
			name, ok := strings.CutSuffix(base, suffix)
			if !ok {
				continue
			}
			name = strings.TrimSpace(name)
			last, _ := utf8.DecodeLastRuneInString(name)
			if unicode.IsLetter(last) {
				body = name + chanSuffix + body[len(base):]
			}
			break
		}
	}
	return body + tail
}
