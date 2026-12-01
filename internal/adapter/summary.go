package adapter

import (
	"strings"
	"unicode"
)

const hookSummaryLimit = 320

// summarizeHookText turns a lifecycle payload into a concise, user-facing
// summary. Hooks do not have an LLM available, so this is deterministic
// extraction: remove machine-injected context, code fences and command-heavy
// paragraphs, then keep the first readable paragraph.
func summarizeHookText(value string) string {
	text := strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	if text == "" {
		return ""
	}

	prefix := ""
	if strings.HasPrefix(text, "[Orca:") {
		prefix = "Orca 自动化任务："
		text = stripBracketHeader(text)
	}
	text = stripDelimitedBlock(text, "<<<", ">>>")
	text = stripFencedCode(text)

	for _, paragraph := range strings.Split(text, "\n\n") {
		candidate := normalizeSummaryParagraph(paragraph)
		if candidate == "" || isSummaryNoise(candidate) || looksLikeCommandText(candidate) {
			continue
		}
		return truncateSummary(prefix + candidate)
	}
	if prefix != "" {
		return prefix + "未提供可读摘要"
	}
	return ""
}

func stripBracketHeader(value string) string {
	if !strings.HasPrefix(value, "[") {
		return value
	}
	newline := strings.IndexByte(value, '\n')
	if newline >= 0 {
		if close := strings.LastIndex(value[:newline], "]"); close >= 0 {
			return strings.TrimSpace(value[close+1:])
		}
	}
	if close := strings.IndexByte(value, ']'); close >= 0 {
		return strings.TrimSpace(value[close+1:])
	}
	return value
}

func stripDelimitedBlock(value, start, end string) string {
	for {
		startIndex := strings.Index(value, start)
		if startIndex < 0 {
			return value
		}
		endIndex := strings.Index(value[startIndex+len(start):], end)
		if endIndex < 0 {
			return value
		}
		endIndex += startIndex + len(start) + len(end)
		value = strings.TrimSpace(value[:startIndex] + "\n\n" + value[endIndex:])
	}
}

func stripFencedCode(value string) string {
	lines := strings.Split(value, "\n")
	kept := make([]string, 0, len(lines))
	inFence := false
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if !inFence {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func normalizeSummaryParagraph(value string) string {
	lines := strings.Split(value, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "#>-*+ ")
		line = strings.TrimSpace(line)
		if line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " ")
}

func isSummaryNoise(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "NO_REPLY", "NO REPLY", "N/A", "NULL":
		return true
	default:
		return false
	}
}

func looksLikeCommandText(value string) bool {
	runes := []rune(value)
	if len(runes) == 0 {
		return true
	}
	commandSymbols := 0
	for _, r := range runes {
		if strings.ContainsRune("`$|<>{};=\\", r) {
			commandSymbols++
		}
	}
	if commandSymbols*100/len(runes) >= 8 {
		return true
	}
	return commandSymbols > 0 && commandSymbols*100/len(runes) >= 4 && !hasNaturalLanguage(value)
}

func hasNaturalLanguage(value string) bool {
	letters := 0
	for _, r := range value {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return letters >= 12
}

func truncateSummary(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= hookSummaryLimit {
		return string(runes)
	}
	return string(runes[:hookSummaryLimit]) + "…"
}
