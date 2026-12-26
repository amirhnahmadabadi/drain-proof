package analyze

import (
	"fmt"
	"strings"
)

// Text renders a report for a terminal.
func Text(report Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "verdict: %s\n", report.Verdict)
	fmt.Fprintf(&b, "nodes: %s\n", strings.Join(report.Nodes, ", "))
	fmt.Fprintf(&b, "%s\n", report.Summary)
	if len(report.Findings) > 0 {
		b.WriteString("\nfindings:\n")
		for _, finding := range report.Findings {
			fmt.Fprintf(&b, "- [%s] %s: %s\n", finding.Severity, finding.Code, finding.Message)
			for _, line := range finding.Evidence {
				fmt.Fprintf(&b, "    %s\n", line)
			}
		}
	}
	if len(report.Pods) > 0 {
		b.WriteString("\npods:\n")
		for _, pod := range report.Pods {
			fmt.Fprintf(&b, "- %s: %s (%s)\n", pod.Pod, pod.Action, pod.Reason)
		}
	}
	if len(report.Placements) > 0 {
		b.WriteString("\nreplacement candidates:\n")
		for _, placement := range report.Placements {
			fmt.Fprintf(&b, "- %s -> %s\n", placement.Pod, placement.Node)
		}
	}
	b.WriteString("\nreproducers:\n")
	for _, cmd := range report.Reproducers {
		fmt.Fprintf(&b, "- %s\n", cmd)
	}
	b.WriteString("\nnot modeled:\n")
	for _, item := range report.NotModeled {
		fmt.Fprintf(&b, "- %s\n", item)
	}
	return b.String()
}

// ExitCode maps a verdict to a process exit code.
func ExitCode(verdict string) int {
	switch verdict {
	case VerdictBlock:
		return 1
	case VerdictReview:
		return 2
	default:
		return 0
	}
}
