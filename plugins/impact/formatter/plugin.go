// Package formatter implements the impact.formatter Cordis plugin with
// deterministic text, GitHub/GitLab Markdown, JSON, and SARIF output (G8, T5).
package formatter

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	iseam "github.com/pvkarthikk/FaktriOS/internal/seams/impact"
)

// Plugin provides impact.formatter with built-in formats.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "impact/formatter" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Apply(ctx *cordis.Context, _ any) error {
	svc := &service{formats: map[string]iseam.FormatFunc{}}
	svc.RegisterFormat("text", renderText)
	svc.RegisterFormat("github-pr-comment", renderMarkdown)
	svc.RegisterFormat("gitlab-mr", renderMarkdown)
	svc.RegisterFormat("json", renderJSON)
	svc.RegisterFormat("sarif", renderSARIF)
	_, err := ctx.Provide(iseam.ServiceKey, svc)
	return err
}

type service struct {
	mu      sync.RWMutex
	formats map[string]iseam.FormatFunc
}

func (s *service) RegisterFormat(name string, fn iseam.FormatFunc) cordis.Disposer {
	key := strings.ToLower(strings.TrimSpace(name))
	s.mu.Lock()
	s.formats[key] = fn
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.formats, key)
			s.mu.Unlock()
		})
	}
}

func (s *service) Formats() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.formats))
	for k := range s.formats {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *service) Format(rep iseam.Report, format string) (string, error) {
	rep.Finalize()
	key := strings.ToLower(strings.TrimSpace(format))
	if key == "" {
		key = "text"
	}
	s.mu.RLock()
	fn, ok := s.formats[key]
	s.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("unsupported format %q (available: %s)", format, strings.Join(s.Formats(), ", "))
	}
	return fn(rep)
}

func renderText(rep iseam.Report) (string, error) {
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
	return b.String(), nil
}

func renderMarkdown(rep iseam.Report) (string, error) {
	var b strings.Builder
	b.WriteString("<!-- faktri-impact -->\n")
	fmt.Fprintf(&b, "### FaktriOS Impact Report — `%s` (`%s`)\n\n", rep.Provider, rep.Event)
	fmt.Fprintf(&b, "**Contract:** %s · **Breaking changes:** %d · **Additive changes:** %d\n\n",
		compatLabel(rep.ContractDiff.Compatible), len(rep.ContractDiff.Breaking), len(rep.ContractDiff.Additive))
	b.WriteString("| Summary | Count |\n| --- | ---: |\n")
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
		b.WriteString("\n#### Impacted Dependents\n\n| Dependent | Alias | Mode | Status |\n| --- | --- | --- | --- |\n")
		for _, d := range rep.Dependents {
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` |\n", d.BayID, d.Alias, d.Mode, d.Status)
		}
	}
	if rep.Notice != "" {
		fmt.Fprintf(&b, "\n> **Note:** %s\n", rep.Notice)
	}
	return b.String(), nil
}

func renderJSON(rep iseam.Report) (string, error) {
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}

func renderSARIF(rep iseam.Report) (string, error) {
	type sarifMsg struct{ Text string `json:"text"` }
	type sarifResult struct {
		RuleID  string   `json:"ruleId"`
		Level   string   `json:"level"`
		Message sarifMsg `json:"message"`
	}
	type sarifDriver struct{ Name string `json:"name"` }
	type sarifTool struct{ Driver sarifDriver `json:"driver"` }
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
		Runs:    []sarifRun{{Tool: sarifTool{Driver: sarifDriver{Name: "FaktriOS"}}, Results: []sarifResult{}}},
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
