package printer

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func mustFilterPrinter(t *testing.T, inner Printer, w *bytes.Buffer, jq, tmpl string) *FilterPrinter {
	t.Helper()
	f, err := CompileFilter(jq, tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if f == nil {
		t.Fatal("expected a compiled filter")
	}
	return WrapCompiledFilter(inner, w, f)
}

func TestFilterPrinter_JQStringRawAndJSONLines(t *testing.T) {
	var out bytes.Buffer
	inner := NewJSONPrinter(&out, &bytes.Buffer{})
	p := mustFilterPrinter(t, inner, &out, ".threads[].subject", "")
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
	p := mustFilterPrinter(t, NewNullPrinter(), &out, ".", "")
	if err := p.Print(map[string]interface{}{"count": 1}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"count":1}` {
		t.Errorf("got %q", got)
	}
}

func TestFilterPrinter_TemplateUsesJSONShape(t *testing.T) {
	var out bytes.Buffer
	p := mustFilterPrinter(t, NewNullPrinter(), &out, "", "{{range .events}}{{.summary}} at {{.start}}\n{{end}}")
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
	p := mustFilterPrinter(t, inner, &stdout, ".subject", "")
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

func TestCompileFilter_RejectsBothAndInvalid(t *testing.T) {
	if _, err := CompileFilter(".", "{{.}}"); err == nil {
		t.Fatal("expected error when both filters are set")
	}
	if _, err := CompileFilter("[", ""); err == nil {
		t.Fatal("expected error for invalid jq")
	}
	if _, err := CompileFilter("", "{{"); err == nil {
		t.Fatal("expected error for invalid template")
	}
	f, err := CompileFilter("", "")
	if err != nil {
		t.Fatalf("empty filters: %v", err)
	}
	if f != nil {
		t.Fatal("expected nil filter when both flags are unset")
	}
}

func TestFilterPrinter_JQCannotReadEnv(t *testing.T) {
	t.Setenv("GWS_FILTER_SECRET", "should-not-leak")
	var out bytes.Buffer
	p := mustFilterPrinter(t, NewNullPrinter(), &out, "env.GWS_FILTER_SECRET", "")
	err := p.Print(map[string]interface{}{})
	if err == nil && strings.Contains(out.String(), "should-not-leak") {
		t.Fatalf("filter read environment: %q", out.String())
	}
}

func TestFilterPrinter_LargeWholeNumbersStayExact(t *testing.T) {
	data := map[string]interface{}{
		"storage_quota": map[string]interface{}{
			"limit": int64(16106127360),
			"usage": int64(1234567),
		},
		"id": int64(9007199254740993),
	}

	var tmplOut bytes.Buffer
	tmpl := mustFilterPrinter(t, NewNullPrinter(), &tmplOut, "", "{{.storage_quota.limit}} {{.storage_quota.usage}} {{.id}}")
	if err := tmpl.Print(data); err != nil {
		t.Fatal(err)
	}
	if got, want := tmplOut.String(), "16106127360 1234567 9007199254740993"; got != want {
		t.Errorf("template output = %q, want %q", got, want)
	}

	var jqOut bytes.Buffer
	jq := mustFilterPrinter(t, NewNullPrinter(), &jqOut, "[.storage_quota.limit, .storage_quota.usage, .id]", "")
	if err := jq.Print(data); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(jqOut.String()), "[16106127360,1234567,9007199254740993]"; got != want {
		t.Errorf("jq output = %q, want %q", got, want)
	}
}

func TestFilterPrinter_TemplateMissingKeyInsideIf(t *testing.T) {
	var out bytes.Buffer
	p := mustFilterPrinter(t, NewNullPrinter(), &out, "", "{{range .events}}{{.summary}}{{if .location}} in {{.location}}{{end}}{{\"\\n\"}}{{end}}")
	data := map[string]interface{}{
		"events": []map[string]interface{}{
			{"summary": "Standup", "location": "Room 1"},
			{"summary": "Lunch"},
			{"summary": "Review", "location": "Room 2"},
		},
	}
	if err := p.Print(data); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "Standup in Room 1\nLunch\nReview in Room 2\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFilterPrinter_JQFailOnDataNamesFilterAndPriorRun(t *testing.T) {
	var out bytes.Buffer
	p := mustFilterPrinter(t, NewNullPrinter(), &out, `error("x")`, "")
	err := p.Print(map[string]interface{}{"ok": true})
	if err == nil {
		t.Fatal("expected jq error on the data")
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("error is not one line: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "--jq") {
		t.Errorf("error %q does not name --jq", err.Error())
	}
	if !strings.Contains(err.Error(), "the command itself had already run") {
		t.Errorf("error %q does not say the command had already run", err.Error())
	}
}

func TestFilterPrinter_TemplateFailOnDataNamesFilterAndPriorRun(t *testing.T) {
	var out bytes.Buffer
	p := mustFilterPrinter(t, NewNullPrinter(), &out, "", "{{.n.x}}")
	err := p.Print(map[string]interface{}{"n": 1})
	if err == nil {
		t.Fatal("expected template error on the data")
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("error is not one line: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "--template") {
		t.Errorf("error %q does not name --template", err.Error())
	}
	if !strings.Contains(err.Error(), "the command itself had already run") {
		t.Errorf("error %q does not say the command had already run", err.Error())
	}
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestFilterPrinter_WriterError(t *testing.T) {
	f, err := CompileFilter(".", "")
	if err != nil {
		t.Fatal(err)
	}
	p := WrapCompiledFilter(NewNullPrinter(), errWriter{}, f)
	if err := p.Print(map[string]interface{}{"ok": true}); err == nil {
		t.Fatal("expected writer error")
	} else if !strings.Contains(err.Error(), "write failed") {
		t.Errorf("got %q, want writer error", err.Error())
	}
}
