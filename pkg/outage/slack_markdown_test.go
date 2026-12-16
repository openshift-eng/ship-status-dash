package outage

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
)

func TestSlackOutageDescription(t *testing.T) {
	tests := []struct {
		name        string
		description string
		want        string
	}{
		{
			name:        "headings and arbitrary labels",
			description: "## Investigation\n\n**Suspected cause:** *network*\n- __Owner:__ CI\n- ~~resolved~~",
			want:        "*Investigation*\n\n*Suspected cause:* _network_\n- *Owner:* CI\n- ~resolved~",
		},
		{
			name:        "JUnit escapes in text and labels",
			description: "**Failure pattern:** failed: \\[sig-network\\] Services should\\_work \\[Suite:openshift/conformance/parallel\\]\n" + `- [build \[200\]](<https://prow.example.test/build/200>)`,
			want:        "*Failure pattern:* failed: [sig-network] Services should_work [Suite:openshift/conformance/parallel]\n- <https://prow.example.test/build/200|build [200]>",
		},
		{
			name:        "links, code and literal Slack control characters",
			description: "[Runbook](https://example.test/wiki/(CI)?a=1&b=2) | `**debug**` | &lt;!here&gt; <#123> & \\* \\\\",
			want:        "<https://example.test/wiki/(CI)?a=1&amp;b=2|Runbook> | `**debug**` | &lt;!here&gt; &lt;#123&gt; &amp; * \\",
		},
		{
			name:        "backtick fence preserves code and internal blank lines",
			description: "```sh\nfoo *bar* baz\n\n\n## [debug](https://example.test) <&>\n```\n**Next**",
			want:        "```\nfoo *bar* baz\n\n\n## [debug](https://example.test) &lt;&amp;&gt;\n```\n*Next*",
		},
		{
			name:        "tilde fence requires a matching closing fence",
			description: "~~~~\n~~~\n**literal**\n~~~~~\n**Next**",
			want:        "```\n~~~\n**literal**\n```\n*Next*",
		},
		{
			name:        "unclosed fence is closed at the end",
			description: "```\n**literal**",
			want:        "```\n**literal**\n```",
		},
		{
			name:        "clipping skips a code block that will not fit",
			description: "**Before**\n```\n[debug](https://example.test)\n" + strings.Repeat("x", maxTruncateLength) + "\n```\n**After**",
			want:        "*Before*\n*After*\n...",
		},
		{
			name:        "clipping collapses blank lines around omitted text",
			description: "### Job\n\n**" + strings.Repeat("x", maxLinkedSlackDescriptionLength) + "**\n \t\n\n**Recent runs:**\n- [build](https://prow.example.test/build/200)",
			want:        "*Job*\n\n*Recent runs:*\n- <https://prow.example.test/build/200|build>\n...",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if diff := cmp.Diff(test.want, slackOutageDescription(test.description)); diff != "" {
				t.Errorf("Slack description (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSlackOutageDescription_Clipping(t *testing.T) {
	const recentRuns = "*Recent runs:*"
	const newestLink = "<https://prow.example.test/build/200|build 200>"
	const olderLink = "<https://prow.example.test/build/199|build 199>"
	longText := strings.Repeat("界", maxLinkedSlackDescriptionLength)
	description := "### Job\n\n**Failure pattern:** failed: " + longText +
		"\n\n**Recent runs:**\n\n- [build 200](<https://prow.example.test/build/200>): " + longText +
		"\n- [build 199](<https://prow.example.test/build/199>): 2/4 tests failed"
	preview := slackOutageDescription(description)
	if len(preview) > maxLinkedSlackDescriptionLength || !utf8.ValidString(preview) || !strings.HasSuffix(preview, "...") {
		t.Fatalf("expected a bounded, valid UTF-8 preview with an ellipsis, got %q", preview)
	}
	if !strings.Contains(preview, "*Failure pattern:* failed: ") {
		t.Errorf("expected the beginning of the failure pattern, got %q", preview)
	}
	headingIndex := strings.Index(preview, recentRuns)
	newestIndex := strings.Index(preview, newestLink)
	olderIndex := strings.Index(preview, olderLink)
	if headingIndex < 0 || newestIndex <= headingIndex || olderIndex <= newestIndex {
		t.Errorf("expected the recent runs header and both intact links in order, got %q", preview)
	}
	if plainPreview := slackOutageDescription(longText); len(plainPreview) > maxTruncateLength || !utf8.ValidString(plainPreview) || !strings.HasPrefix(plainPreview, "界") {
		t.Errorf("expected a shortened UTF-8 preview with the original text, got %q", plainPreview)
	}
}
