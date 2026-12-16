package outage

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/slack-go/slack/slackutilsx"
)

const maxLinkedSlackDescriptionLength = 1000

var (
	slackMarkdownHeading = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+`)
	slackMarkdownFence   = regexp.MustCompile(`^ {0,3}(` + "`{3,}" + `|~{3,})(.*)$`)
	slackMarkdownEscape  = regexp.MustCompile(`\\([[:punct:]])`)
	slackMarkdownInline  = regexp.MustCompile(`\\[[:punct:]]|` + "`[^`]+`" +
		`|\[((?:\\[[:punct:]]|[^\\\]])+)\]\((?:<(https?://[^\s<>|]+)>|(https?://(?:[^()\s<>|]|\([^()\s<>|]*\))+))\)` +
		`|\*\*(?:\\[[:punct:]]|[^\\*])+\*\*|__(?:\\[[:punct:]]|[^\\_])+__|~~[^~]+~~|\*[^*\s](?:[^*]*[^*\s])?\*` +
		`|&(?:#[xX][a-fA-F0-9]+|#[0-9]+|[a-zA-Z][a-zA-Z0-9]+);|[&<>]`)
)

type slackPreviewPart struct {
	text    string
	literal bool
}

type slackPreviewLine struct {
	parts      []slackPreviewPart
	full       string
	linkPrefix string
	preview    string
	shown      bool
}

func slackOutageDescription(description string) string {
	lines := slackMarkdownLines(description)
	full := make([]string, 0, len(lines))
	limit := maxTruncateLength
	for _, line := range lines {
		full = append(full, line.full)
		if line.linkPrefix != "" {
			limit = maxLinkedSlackDescriptionLength
		}
	}
	if text := strings.Join(full, "\n"); len(text) <= limit {
		return text
	}

	const ellipsis = "..."
	remaining := limit - len(ellipsis)
	// Reserve space for complete links before spending the budget on other text.
	for index := range lines {
		line := &lines[index]
		if line.linkPrefix != "" && len(line.linkPrefix)+1 <= remaining {
			line.preview, line.shown = line.linkPrefix, true
			remaining -= len(line.preview) + 1
		}
	}
	// Fit as many whole lines as possible, including the rest of reserved lines.
	for index := range lines {
		line := &lines[index]
		if line.linkPrefix != "" && !line.shown {
			continue
		}
		cost := len(line.full) - len(line.preview)
		if !line.shown {
			cost++
		}
		if cost <= remaining {
			line.preview, line.shown = line.full, true
			remaining -= cost
		}
	}
	clippedLine := -1
	// Use any leftover space to clip one line without splitting a formatting token.
	for index := range lines {
		line := &lines[index]
		if line.preview == line.full || (line.linkPrefix != "" && !line.shown) {
			continue
		}
		budget := remaining + len(line.preview) - len(ellipsis)
		if !line.shown {
			budget--
		}
		if prefix := slackPreviewPrefix(line.parts, budget); len(prefix) > len(line.preview) {
			line.preview, line.shown = prefix+ellipsis, true
			clippedLine = index
			break
		}
	}

	preview := make([]string, 0, len(lines)+1)
	omitted := false
	for index, line := range lines {
		if line.shown {
			if strings.TrimSpace(line.preview) != "" {
				preview = append(preview, line.preview)
			} else if len(preview) > 0 && preview[len(preview)-1] != "" {
				preview = append(preview, "")
			}
		}
		omitted = omitted || (index != clippedLine && line.preview != line.full)
	}
	text := strings.TrimRight(strings.Join(preview, "\n"), "\n")
	if !omitted {
		return text
	}
	if text == "" {
		return ellipsis
	}
	return text + "\n" + ellipsis
}

func slackMarkdownLines(description string) []slackPreviewLine {
	var lines []slackPreviewLine
	var fence string
	var code strings.Builder
	for line := range strings.SplitSeq(strings.TrimRight(description, "\r\n"), "\n") {
		source := strings.TrimSuffix(line, "\r")
		match := slackMarkdownFence.FindStringSubmatch(source)
		if fence == "" {
			if match == nil || (match[1][0] == '`' && strings.ContainsRune(match[2], '`')) {
				lines = append(lines, slackMarkdownLine(source))
				continue
			}
			fence = match[1]
			code.WriteString("```\n")
			continue
		}
		if match != nil && strings.HasPrefix(match[1], fence) && strings.TrimSpace(match[2]) == "" {
			code.WriteString("```")
			lines = append(lines, slackPreviewLine{full: code.String()})
			code.Reset()
			fence = ""
			continue
		}
		code.WriteString(slackutilsx.EscapeMessage(source))
		code.WriteByte('\n')
	}
	if fence != "" {
		code.WriteString("```")
		lines = append(lines, slackPreviewLine{full: code.String()})
	}
	return lines
}

func slackMarkdownLine(source string) slackPreviewLine {
	heading := slackMarkdownHeading.FindString(source)
	source = strings.TrimPrefix(source, heading)
	var line slackPreviewLine
	var rendered strings.Builder
	start := 0
	for _, match := range slackMarkdownInline.FindAllStringSubmatchIndex(source, -1) {
		literal := source[start:match[0]]
		line.parts = append(line.parts, slackPreviewPart{text: literal, literal: true})
		rendered.WriteString(literal)
		token := source[match[0]:match[1]]
		isLink := match[2] >= 0
		switch {
		case isLink:
			urlStart, urlEnd := match[4], match[5]
			if urlStart < 0 {
				urlStart, urlEnd = match[6], match[7]
			}
			label := slackMarkdownText(source[match[2]:match[3]])
			token = "<" + slackMarkdownText(source[urlStart:urlEnd]) + "|" + label + ">"
		case strings.HasPrefix(token, "`"):
			token = slackutilsx.EscapeMessage(token)
		case strings.HasPrefix(token, "**") || strings.HasPrefix(token, "__"):
			token = "*" + slackMarkdownText(token[2:len(token)-2]) + "*"
		case strings.HasPrefix(token, "~~"):
			token = "~" + slackMarkdownText(token[2:len(token)-2]) + "~"
		case strings.HasPrefix(token, "*"):
			token = "_" + slackMarkdownText(token[1:len(token)-1]) + "_"
		default:
			token = slackMarkdownText(token)
		}
		line.parts = append(line.parts, slackPreviewPart{text: token})
		rendered.WriteString(token)
		if isLink {
			line.linkPrefix = rendered.String()
		}
		start = match[1]
	}
	line.parts = append(line.parts, slackPreviewPart{text: source[start:], literal: true})
	rendered.WriteString(source[start:])
	line.full = rendered.String()
	if heading != "" && line.full != "" {
		line.full = "*" + line.full + "*"
		line.parts = []slackPreviewPart{{text: line.full}}
		if line.linkPrefix != "" {
			line.linkPrefix = line.full
		}
	}
	return line
}

func slackMarkdownText(text string) string {
	return slackutilsx.EscapeMessage(slackMarkdownEscape.ReplaceAllString(html.UnescapeString(text), "$1"))
}

func slackPreviewPrefix(parts []slackPreviewPart, budget int) string {
	var prefix strings.Builder
	for _, part := range parts {
		remaining := budget - prefix.Len()
		if remaining <= 0 {
			break
		}
		if len(part.text) <= remaining {
			prefix.WriteString(part.text)
			continue
		}
		if part.literal {
			for !utf8.RuneStart(part.text[remaining]) {
				remaining--
			}
			prefix.WriteString(part.text[:remaining])
		}
		break
	}
	return prefix.String()
}
