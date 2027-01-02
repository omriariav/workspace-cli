package printer

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestFilterPrinter_JQStringRawAndJSONLines(t *testing.T) {
	var out bytes.Buffer
	inner := NewJSONPrinter(&out, &bytes.Buffer{})
	p, err := NewFilterPrinter(inner, &out, ".threads[].subject", "")
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]interface{}{
		"threads": []map[string]interface{}{
			{"subject": "Hello"},
			{"subject": "World"},
		},
		"count": 2,
	}
	if err := p.Print(data); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "Hello\nWorld\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFilterPrinter_JQObjectPrintsJSON(t *testing.T) {
	var out bytes.Buffer
	p, err := NewFilterPrinter(NewNullPrinter(), &out, ".", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Print(map[string]interface{}{"count": 1}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"count":1}` {
		t.Errorf("got %q", got)
	}
}

func TestFilterPrinter_TemplateUsesJSONShape(t *testing.T) {
	var out bytes.Buffer
	p, err := NewFilterPrinter(NewNullPrinter(), &out, "", "{{range .events}}{{.summary}} at {{.start}}\n{{end}}")
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]interface{}{
		"events": []map[string]interface{}{
			{"summary": "Standup", "start": "2027-01-02T09:00:00Z"},
		},
		"count": 1,
	}
	if err := p.Print(data); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "Standup at 2027-01-02T09:00:00Z\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFilterPrinter_PrintErrorUnfiltered(t *testing.T) {
	var stdout, stderr bytes.Buffer
	inner := NewJSONPrinter(&stdout, &stderr)
	p, err := NewFilterPrinter(inner, &stdout, ".subject", "")
	if err != nil {
		t.Fatal(err)
	}
	printErr := p.PrintError(errors.New("boom"))
	var printed *AlreadyPrintedError
	if !errors.As(printErr, &printed) {
		t.Fatalf("expected AlreadyPrintedError, got %v", printErr)
	}
	if stdout.Len() != 0 {
		t.Errorf("error leaked to stdout: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "boom") {
		t.Errorf("stderr = %q, want original error", stderr.String())
	}
}

func TestValidateFilter_RejectsBothAndInvalid(t *testing.T) {
	if err := ValidateFilter(".", "{{.}}"); err == nil {
		t.Fatal("expected error when both filters are set")
	}
	if err := ValidateFilter("[", ""); err == nil {
		t.Fatal("expected error for invalid jq")
	}
	if err := ValidateFilter("", "{{"); err == nil {
		t.Fatal("expected error for invalid template")
	}
	if err := ValidateFilter("", ""); err != nil {
		t.Fatalf("empty filters: %v", err)
	}
}

func TestFilterPrinter_JQCannotReadEnv(t *testing.T) {
	t.Setenv("GWS_FILTER_SECRET", "should-not-leak")
	var out bytes.Buffer
	p, err := NewFilterPrinter(NewNullPrinter(), &out, "env.GWS_FILTER_SECRET", "")
	if err != nil {
		t.Fatal(err)
	}
	err = p.Print(map[string]interface{}{})
	if err == nil && strings.Contains(out.String(), "should-not-leak") {
		t.Fatalf("filter read environment: %q", out.String())
	}
}
