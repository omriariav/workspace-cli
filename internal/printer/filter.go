package printer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"text/template"

	"github.com/itchyny/gojq"
)

// FilterPrinter applies --jq or --template to the same data JSON output
// would print, then writes the filtered result. Errors still go through
// the wrapped printer and are never filtered.
type FilterPrinter struct {
	Printer
	w    io.Writer
	jq   *gojq.Code
	tmpl *template.Template
}

// NewFilterPrinter wraps inner so Print filters data and PrintError stays
// unchanged. Exactly one of jqSrc or tmplSrc must be non-empty.
func NewFilterPrinter(inner Printer, w io.Writer, jqSrc, tmplSrc string) (*FilterPrinter, error) {
	fp := &FilterPrinter{Printer: inner, w: w}
	switch {
	case jqSrc != "" && tmplSrc != "":
		return nil, fmt.Errorf("use --jq or --template, not both")
	case jqSrc != "":
		query, err := gojq.Parse(jqSrc)
		if err != nil {
			return nil, fmt.Errorf("invalid --jq filter: %w", err)
		}
		// Defaults leave env, files, modules, input and inputs disabled.
		code, err := gojq.Compile(query)
		if err != nil {
			return nil, fmt.Errorf("invalid --jq filter: %w", err)
		}
		fp.jq = code
	case tmplSrc != "":
		tmpl, err := template.New("output").Option("missingkey=error").Parse(tmplSrc)
		if err != nil {
			return nil, fmt.Errorf("invalid --template: %w", err)
		}
		fp.tmpl = tmpl
	default:
		return nil, fmt.Errorf("missing --jq or --template")
	}
	return fp, nil
}

// ValidateFilter reports a parse error for --jq or --template without
// running a command. Empty strings mean the flag is unset.
func ValidateFilter(jqSrc, tmplSrc string) error {
	if jqSrc == "" && tmplSrc == "" {
		return nil
	}
	_, err := NewFilterPrinter(NewNullPrinter(), io.Discard, jqSrc, tmplSrc)
	return err
}

// Print filters data as JSON-shaped values and writes the result to w.
func (p *FilterPrinter) Print(data interface{}) error {
	normalized, err := jsonValue(data)
	if err != nil {
		return err
	}
	if p.jq != nil {
		return p.printJQ(normalized)
	}
	return p.tmpl.Execute(p.w, normalized)
}

func (p *FilterPrinter) printJQ(data interface{}) error {
	iter := p.jq.Run(data)
	for {
		v, ok := iter.Next()
		if !ok {
			return nil
		}
		if err, isErr := v.(error); isErr {
			var halt *gojq.HaltError
			if errors.As(err, &halt) && halt.Value() == nil {
				return nil
			}
			return fmt.Errorf("jq: %w", err)
		}
		if err := writeJQValue(p.w, v); err != nil {
			return err
		}
	}
}

func writeJQValue(w io.Writer, v interface{}) error {
	if s, ok := v.(string); ok {
		_, err := fmt.Fprintln(w, s)
		return err
	}
	encoded, err := gojq.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", encoded)
	return err
}

// jsonValue rewrites data as the types encoding/json would produce, which
// is the shape JSON output prints and the shape gojq accepts.
func jsonValue(data interface{}) (interface{}, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if err := enc.Encode(data); err != nil {
		return nil, err
	}
	var out interface{}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		return nil, err
	}
	return out, nil
}
