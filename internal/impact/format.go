package impact

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Format renders a Report deterministically as text, github-pr-comment,
// gitlab-mr, json, or sarif. When rep.CountsOnly is true (T5), dependent bay
// names, aliases, and URLs are never included in any output format.
func Format(rep Report, format string) (string, error) {
	rep.Finalize()
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "text":
		return renderText(rep), nil
	case "github-pr-comment", "gitlab-mr":
		return renderMarkdown(rep), nil
	case "json":
		return renderJSON(rep)
	case "sarif":
		return renderSARIF(rep)
	default:
		return "", fmt.Errorf("unsupported format %q (expected text, github-pr-comment, gitlab-mr, json, or sarif)", format)
	}
}

func renderText(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Provider: %s (event: %s)\n", rep.Provider, rep.Event)
	fmt.Fprintf(&b, "Contract: %s (breaking: %d, additive: %d)\n", compatLabel(rep.ContractDiff.Compatible), len(rep.ContractDiff.Breaking), len(rep.ContractDiff.Additive))
	fmt.Fprintf(&b, "Dependents: %d total (%d compatible, %d breaking, %d approvals required)\n",
		rep.TotalDependents, rep.CompatibleCount, rep.BreakingCount, rep.ApprovalsRequired)

	for _, c := range rep.ContractDiff.Breaking {
		fmt.Fprintf(&b, "  [BREAKING] %s: %s\n", c.Location, c.Message)
	}
	if !rep.CountsOnly {
		for _, d := range rep.Dependents {
			fmt.Fprintf(&b, "  - %s (alias=%s, mode=%s, status=%s)\n", d.BayID, d.Alias, d.Mode, d.Status)
			for _, issue := range d.Issues {
				fmt.Fprintf(&b, "      * %s\n", issue)
			}
		}
	} else if rep.TotalDependents > 0 {
		b.WriteString("  (dependent names hidden: counts-only visibility enabled)\n")
	}
	if rep.Notice != "" {
		fmt.Fprintf(&b, "Note: %s\n", rep.Notice)
	}
	return b.String()
}

func renderMarkdown(rep Report) string {
	var b strings.Builder
	b.WriteString("<!-- faktri-impact -->\n")
	fmt.Fprintf(&b, "### FaktriOS Impact Report — `%s` (`%s`)\n\n", rep.Provider, rep.Event)
	fmt.Fprintf(&b, "**Contract:** %s · **Breaking changes:** %d · **Additive changes:** %d\n\n",
		compatLabel(rep.ContractDiff.Compatible), len(rep.ContractDiff.Breaking), len(rep.ContractDiff.Additive))

	b.WriteString("| Summary | Count |\n")
	b.WriteString("| --- | ---: |\n")
	fmt.Fprintf(&b, "| Total dependents | %d |\n", rep.TotalDependents)
	fmt.Fprintf(&b, "| Compatible | %d |\n", rep.CompatibleCount)
	fmt.Fprintf(&b, "| Breaking | %d |\n", rep.BreakingCount)
	fmt.Fprintf(&b, "| Approvals required | %d |\n", rep.ApprovalsRequired)

	if len(rep.ContractDiff.Breaking) > 0 {
		b.WriteString("\n#### Breaking Contract Changes\n\n")
		for _, c := range rep.ContractDiff.Breaking {
			fmt.Fprintf(&b, "- `%s`: %s\n", c.Location, c.Message)
		}
	}

	if rep.CountsOnly {
		if rep.TotalDependents > 0 {
			b.WriteString("\n_Dependent bay names are hidden (`counts-only` visibility)._\n")
		}
	} else if len(rep.Dependents) > 0 {
		b.WriteString("\n#### Impacted Dependents\n\n")
		b.WriteString("| Dependent | Alias | Mode | Status |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, d := range rep.Dependents {
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` |\n", d.BayID, d.Alias, d.Mode, d.Status)
		}
	}

	if rep.Notice != "" {
		fmt.Fprintf(&b, "\n> **Note:** %s\n", rep.Notice)
	}
	return b.String()
}

func renderJSON(rep Report) (string, error) {
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}

func renderSARIF(rep Report) (string, error) {
	type sarifMsg struct {
		Text string `json:"text"`
	}
	type sarifResult struct {
		RuleID  string   `json:"ruleId"`
		Level   string   `json:"level"`
		Message sarifMsg `json:"message"`
	}
	type sarifDriver struct {
		Name string `json:"name"`
	}
	type sarifTool struct {
		Driver sarifDriver `json:"driver"`
	}
	type sarifRun struct {
		Tool    sarifTool     `json:"tool"`
		Results []sarifResult `json:"results"`
	}
	doc := struct {
		Version string     `json:"version"`
		Schema  string     `json:"$schema"`
		Runs    []sarifRun `json:"runs"`
	}{
		Version: "2.1.0",
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Runs: []sarifRun{{
			Tool:    sarifTool{Driver: sarifDriver{Name: "FaktriOS"}},
			Results: []sarifResult{},
		}},
	}

	for _, c := range rep.ContractDiff.Breaking {
		doc.Runs[0].Results = append(doc.Runs[0].Results, sarifResult{
			RuleID:  "faktri/" + c.Kind,
			Level:   "error",
			Message: sarifMsg{Text: fmt.Sprintf("%s: %s", c.Location, c.Message)},
		})
	}
	if !rep.CountsOnly {
		for _, d := range rep.Dependents {
			for _, issue := range d.Issues {
				doc.Runs[0].Results = append(doc.Runs[0].Results, sarifResult{
					RuleID:  "faktri/consumer-incompatible",
					Level:   "error",
					Message: sarifMsg{Text: issue},
				})
			}
		}
	} else if rep.BreakingCount > 0 {
		doc.Runs[0].Results = append(doc.Runs[0].Results, sarifResult{
			RuleID:  "faktri/consumer-incompatible",
			Level:   "error",
			Message: sarifMsg{Text: fmt.Sprintf("%d dependent(s) incompatible (counts-only mode)", rep.BreakingCount)},
		})
	}

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}

func compatLabel(ok bool) string {
	if ok {
		return "compatible"
	}
	return "breaking"
}
