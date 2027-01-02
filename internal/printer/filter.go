package printer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"text/template"

	"github.com/itchyny/gojq"
)

// CompiledFilter is a parsed --jq or --template, ready to apply.
type CompiledFilter struct {
	jq   *gojq.Code
	tmpl *template.Template
}

// FilterPrinter applies a compiled --jq or --template to the same data
// JSON output would print, then writes the filtered result. Errors still
// go through the wrapped printer and are never filtered.
type FilterPrinter struct {
	Printer
	w    io.Writer
	jq   *gojq.Code
	tmpl *template.Template
}

// CompileFilter parses --jq or --template. Empty strings mean both flags
// are unset and return a nil filter. Exactly one of jqSrc or tmplSrc may
// be non-empty.
func CompileFilter(jqSrc, tmplSrc string) (*CompiledFilter, error) {
	switch {
	case jqSrc == "" && tmplSrc == "":
		return nil, nil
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
		return &CompiledFilter{jq: code}, nil
	default:
		tmpl, err := template.New("output").Parse(tmplSrc)
		if err != nil {
			return nil, fmt.Errorf("invalid --template: %w", err)
		}
		return &CompiledFilter{tmpl: tmpl}, nil
	}
}

// NewFilterPrinter wraps inner so Print filters data and PrintError stays
// unchanged. Exactly one of jqSrc or tmplSrc must be non-empty.
func NewFilterPrinter(inner Printer, w io.Writer, jqSrc, tmplSrc string) (*FilterPrinter, error) {
	f, err := CompileFilter(jqSrc, tmplSrc)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, fmt.Errorf("missing --jq or --template")
	}
	return WrapCompiledFilter(inner, w, f), nil
}

// WrapCompiledFilter applies an already compiled filter.
func WrapCompiledFilter(inner Printer, w io.Writer, f *CompiledFilter) *FilterPrinter {
	return &FilterPrinter{Printer: inner, w: w, jq: f.jq, tmpl: f.tmpl}
}

// ValidateFilter reports a parse error for --jq or --template without
// running a command. Empty strings mean the flag is unset.
func ValidateFilter(jqSrc, tmplSrc string) error {
	_, err := CompileFilter(jqSrc, tmplSrc)
	return err
}

// PrintTo filters data as JSON-shaped values and writes the result to w.
func (f *CompiledFilter) PrintTo(w io.Writer, data interface{}) error {
	return WrapCompiledFilter(NewNullPrinter(), w, f).Print(data)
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
// is the shape JSON output prints and the shape gojq accepts. Whole
// numbers stay exact so --jq and --template print the same digits as JSON.
func jsonValue(data interface{}) (interface{}, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if err := enc.Encode(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(&buf)
	dec.UseNumber()
	var out interface{}
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return exactJSONNumbers(out), nil
}

func exactJSONNumbers(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		return jsonNumberValue(x)
	case map[string]interface{}:
		for k, val := range x {
			x[k] = exactJSONNumbers(val)
		}
		return x
	case []interface{}:
		for i, val := range x {
			x[i] = exactJSONNumbers(val)
		}
		return x
	default:
		return v
	}
}

func jsonNumberValue(n json.Number) interface{} {
	if i, err := n.Int64(); err == nil {
		if i >= math.MinInt && i <= math.MaxInt {
			return int(i)
		}
		return big.NewInt(i)
	}
	if bi, ok := new(big.Int).SetString(n.String(), 10); ok {
		return bi
	}
	f, err := n.Float64()
	if err != nil {
		return n.String()
	}
	return f
}
