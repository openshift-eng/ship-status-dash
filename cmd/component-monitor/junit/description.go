package junit

import (
	"fmt"
	"strings"
)

var junitMarkdownText = strings.NewReplacer(
	"\r\n", " ", "\r", " ", "\n", " ",
	`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`,
	"[", `\[`, "]", `\]`, "#", `\#`,
	"&", "&amp;", "<", "&lt;", ">", "&gt;",
)

func junitDescription(heading, summary string) string {
	return fmt.Sprintf("### %s\n\n**JUnit:** %s", junitMarkdownText.Replace(heading), summary)
}

func (p *JUnitProber) buildLink(job, buildID, label string) string {
	return fmt.Sprintf("[%s](<%s>)", junitMarkdownText.Replace(label), p.spyglassViewURL(job, buildID))
}

func (p *JUnitProber) runSummary(run junitRunEval, label string) string {
	summary := formatJunitBuildSummary(run.total, run.failed, run.artifactSig, p.settings.ArtifactPath)
	return fmt.Sprintf("- %s: %s", p.buildLink(run.job, run.buildID, label), junitMarkdownText.Replace(summary))
}
