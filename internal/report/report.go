// Package report renders a blame.Report as text for humans or JSON
// for scripts. The JSON shape is a contract: field names and the
// verdict code stay stable.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Satya-jit/kubectl-blame/internal/blame"
)

// Result bundles the resource identity with its report.
type Result struct {
	Kind            string       `json:"kind"`
	Name            string       `json:"name"`
	Namespace       string       `json:"namespace,omitempty"`
	Generation      int64        `json:"generation,omitempty"`
	ResourceVersion string       `json:"resourceVersion,omitempty"`
	CreatedAt       time.Time    `json:"createdAt,omitempty"`
	Report          blame.Report `json:"report"`
}

// Text writes the human form: summary first, verdict, then the
// timeline table newest-first, then corroborating signals.
func Text(w io.Writer, r Result) error {
	head := r.Kind + "/" + r.Name
	if r.Namespace != "" {
		head = r.Namespace + "/" + head
	}
	if _, err := fmt.Fprintf(w, "%s\n\n%s\n\n%s\n", head, r.Report.Summary, r.Report.Verdict); err != nil {
		return err
	}

	if len(r.Report.Timeline) > 0 {
		if _, err := fmt.Fprintln(w, "\nTimeline (newest first):"); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  WHEN\tMANAGER\tVIA\tOP\tFIELDS")
		for _, t := range r.Report.Timeline {
			when := "unknown"
			if !t.Time.IsZero() {
				when = t.Time.Format("2006-01-02 15:04")
			}
			op := t.Operation
			if t.Subresource != "" {
				op += " (" + t.Subresource + ")"
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\n",
				when, t.Manager, t.Via, op, fieldList(t.Fields))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}

	if len(r.Report.Signals) > 0 {
		if _, err := fmt.Fprintln(w, "\nSignals:"); err != nil {
			return err
		}
		for _, s := range r.Report.Signals {
			if _, err := fmt.Fprintln(w, "  -", s); err != nil {
				return err
			}
		}
	}
	return nil
}

// JSON writes the machine form, indented.
func JSON(w io.Writer, r Result) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// fieldList caps the table cell so one greedy manager owning forty
// fields does not wreck the layout. JSON keeps the full list.
func fieldList(fields []string) string {
	if len(fields) == 0 {
		return "-"
	}
	const max = 4
	if len(fields) <= max {
		return strings.Join(fields, ", ")
	}
	return strings.Join(fields[:max], ", ") +
		fmt.Sprintf(" (+%d more)", len(fields)-max)
}
