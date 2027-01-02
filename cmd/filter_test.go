package cmd

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/omriariav/workspace-cli/internal/printer"
	gmail "google.golang.org/api/gmail/v1"
)

func TestRootCommand_FilterFlags(t *testing.T) {
	if rootCmd.PersistentFlags().Lookup("jq") == nil {
		t.Fatal("expected --jq flag to exist")
	}
	if rootCmd.PersistentFlags().Lookup("template") == nil {
		t.Fatal("expected --template flag to exist")
	}
}

func TestPersistentPreRunE_InvalidJQBeforeCommand(t *testing.T) {
	isolateFlags(t, rootCmd.PersistentFlags())
	cmd := findSubcommand(gmailCmd, "send")
	if cmd == nil {
		t.Fatal("gmail send command not found")
	}
	if err := rootCmd.PersistentFlags().Set("jq", "["); err != nil {
		t.Fatal(err)
	}

	oldStderr := os.Stderr
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = devnull
	t.Cleanup(func() {
		os.Stderr = oldStderr
		_ = devnull.Close()
	})

	err = rootCmd.PersistentPreRunE(cmd, nil)
	if err == nil {
		t.Fatal("expected invalid --jq to fail before the command runs")
	}
	var printed *printer.AlreadyPrintedError
	if !errors.As(err, &printed) {
		t.Fatalf("expected usage error, got %v", err)
	}
	var ue *usageError
	if !errors.As(err, &ue) {
		t.Fatalf("expected usageError, got %v", err)
	}
}

func TestGetPrinter_JQFiltersJSONShapeWithTextFormat(t *testing.T) {
	isolateFlags(t, rootCmd.PersistentFlags())
	isolateConfig(t)
	origQuiet := quiet
	quiet = false
	t.Cleanup(func() { quiet = origQuiet })

	if err := rootCmd.PersistentFlags().Set("format", "text"); err != nil {
		t.Fatal(err)
	}
	if err := rootCmd.PersistentFlags().Set("jq", ".threads[].subject"); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error {
		return GetPrinter().Print(map[string]interface{}{
			"threads": []map[string]interface{}{
				{"subject": "Hello"},
			},
			"count": 1,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "Hello" {
		t.Errorf("filtered text-format output = %q, want Hello", out)
	}
}

func TestPrintRaw_JQFiltersRawJSON(t *testing.T) {
	isolateFlags(t, rootCmd.PersistentFlags())
	origQuiet := quiet
	quiet = false
	t.Cleanup(func() { quiet = origQuiet })

	if err := rootCmd.PersistentFlags().Set("jq", ".messages[].id"); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error {
		return printRaw(&gmail.ListMessagesResponse{
			Messages: []*gmail.Message{{Id: "m1"}, {Id: "m2"}},
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := out, "m1\nm2\n"; got != want {
		t.Errorf("printRaw --jq output = %q, want %q", got, want)
	}
}

func TestPrintRaw_WithoutFilterKeepsIndentedJSON(t *testing.T) {
	isolateFlags(t, rootCmd.PersistentFlags())
	origQuiet := quiet
	quiet = false
	t.Cleanup(func() { quiet = origQuiet })

	var buf bytes.Buffer
	if err := writeRaw(&buf, map[string]string{"id": "m1"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "\n") {
		t.Errorf("expected indented raw JSON, got %q", buf.String())
	}
}
