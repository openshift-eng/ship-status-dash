package junit

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestJUnitMarkdownText(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "plain text", input: "git-clone, quay-pull", want: "git-clone, quay-pull"},
		{name: "test name with Markdown", input: "[sig-ci] check_* `logs` #", want: "\\[sig-ci\\] check\\_\\* \\`logs\\` \\#"},
		{name: "HTML-like testcase name", input: "<setup> & teardown", want: "&lt;setup&gt; &amp; teardown"},
		{name: "multiline testcase name", input: "setup\r\n- teardown\ncheck", want: "setup - teardown check"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, junitMarkdownText.Replace(tt.input)); diff != "" {
				t.Errorf("escaped text (-want +got):\n%s", diff)
			}
		})
	}
}
