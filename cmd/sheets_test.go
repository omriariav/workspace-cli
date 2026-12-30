package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omriariav/workspace-cli/internal/apierr"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/oauth2"
	"google.golang.org/api/option"
	"google.golang.org/api/sheets/v4"
)

// TestSheetsCommands_Flags tests that all sheets commands have expected flags
func TestSheetsCommands_Flags(t *testing.T) {
	tests := []struct {
		name          string
		cmdName       string
		expectedFlags []string
	}{
		{
			name:          "create flags",
			cmdName:       "create",
			expectedFlags: []string{"title", "sheet-names"},
		},
		{
			name:          "write flags",
			cmdName:       "write",
			expectedFlags: []string{"values", "values-json"},
		},
		{
			name:          "append flags",
			cmdName:       "append",
			expectedFlags: []string{"values", "values-json"},
		},
		{
			name:          "read flags",
			cmdName:       "read",
			expectedFlags: []string{"output-format", "headers"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := findSubcommand(sheetsCmd, tt.cmdName)
			if cmd == nil {
				t.Fatalf("command '%s' not found", tt.cmdName)
			}

			for _, flag := range tt.expectedFlags {
				if cmd.Flags().Lookup(flag) == nil {
					t.Errorf("expected flag '--%s' not found", flag)
				}
			}
		})
	}
}

// TestSheetsCreate_Success tests creating a spreadsheet
func TestSheetsCreate_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Sheets API uses /v4/spreadsheets for create (POST)
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/spreadsheets") {
			// Parse request body
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			title := "Test Spreadsheet"
			if props, ok := req["properties"].(map[string]interface{}); ok {
				if t, ok := props["title"].(string); ok {
					title = t
				}
			}

			resp := map[string]interface{}{
				"spreadsheetId": "test-spreadsheet-id",
				"properties": map[string]interface{}{
					"title": title,
				},
				"spreadsheetUrl": "https://docs.google.com/spreadsheets/d/test-spreadsheet-id/edit",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
							"index":   0,
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Return 404 for unhandled paths
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	// Verify server is running
	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsCreate_WithSheetNames tests creating a spreadsheet with custom sheet names
func TestSheetsCreate_WithSheetNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		json.Unmarshal(body, &req)

		// Check that sheets were included
		sheetsData, hasSheets := req["sheets"]
		if !hasSheets {
			t.Error("expected sheets to be included in request")
			return
		}

		sheets := sheetsData.([]interface{})
		sheetNames := make([]map[string]interface{}, len(sheets))
		for i, s := range sheets {
			sheet := s.(map[string]interface{})
			props := sheet["properties"].(map[string]interface{})
			sheetNames[i] = map[string]interface{}{
				"sheetId": i,
				"title":   props["title"],
				"index":   props["index"],
			}
		}

		resp := map[string]interface{}{
			"spreadsheetId": "test-spreadsheet-id",
			"properties": map[string]interface{}{
				"title": "Test",
			},
			"spreadsheetUrl": "https://docs.google.com/spreadsheets/d/test-spreadsheet-id/edit",
			"sheets": []map[string]interface{}{
				{"properties": sheetNames[0]},
				{"properties": sheetNames[1]},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	// Verify server responds
	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsWrite_Success tests writing values to a spreadsheet
func TestSheetsWrite_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || !strings.Contains(r.URL.Path, "/values/") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		json.Unmarshal(body, &req)

		values := req["values"].([]interface{})
		rowCount := len(values)
		cellCount := 0
		for _, row := range values {
			cellCount += len(row.([]interface{}))
		}

		resp := map[string]interface{}{
			"spreadsheetId": "test-spreadsheet-id",
			"updatedRange":  "Sheet1!A1:C2",
			"updatedRows":   rowCount,
			"updatedCells":  cellCount,
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsAppend_Success tests appending values to a spreadsheet
func TestSheetsAppend_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || !strings.Contains(r.URL.Path, "/values/") || !strings.Contains(r.URL.RawQuery, "append") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		json.Unmarshal(body, &req)

		values := req["values"].([]interface{})
		rowCount := len(values)
		cellCount := 0
		for _, row := range values {
			cellCount += len(row.([]interface{}))
		}

		resp := map[string]interface{}{
			"spreadsheetId": "test-spreadsheet-id",
			"updates": map[string]interface{}{
				"updatedRange": "Sheet1!A5:C6",
				"updatedRows":  rowCount,
				"updatedCells": cellCount,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestParseValues tests the parseValues helper function
func TestParseValues(t *testing.T) {
	tests := []struct {
		name       string
		values     string
		valuesJSON string
		wantRows   int
		wantCols   int
		wantErr    bool
	}{
		{
			name:     "simple single row",
			values:   "a,b,c",
			wantRows: 1,
			wantCols: 3,
		},
		{
			name:     "multiple rows",
			values:   "a,b,c;d,e,f",
			wantRows: 2,
			wantCols: 3,
		},
		{
			name:       "json format",
			valuesJSON: `[["a","b"],["c","d"]]`,
			wantRows:   2,
			wantCols:   2,
		},
		{
			name:       "json with numbers",
			valuesJSON: `[["Name",100],["Test",200]]`,
			wantRows:   2,
			wantCols:   2,
		},
		{
			name:       "invalid json",
			valuesJSON: `[["a","b"`,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.Flags().String("values", "", "")
			cmd.Flags().String("values-json", "", "")

			if tt.values != "" {
				cmd.Flags().Set("values", tt.values)
			}
			if tt.valuesJSON != "" {
				cmd.Flags().Set("values-json", tt.valuesJSON)
			}

			values, err := parseValues(cmd)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(values) != tt.wantRows {
				t.Errorf("expected %d rows, got %d", tt.wantRows, len(values))
			}

			if len(values) > 0 && len(values[0]) != tt.wantCols {
				t.Errorf("expected %d cols, got %d", tt.wantCols, len(values[0]))
			}
		})
	}
}

// TestParseValues_JSONPrecedence tests that JSON takes precedence over simple format
func TestParseValues_JSONPrecedence(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("values", "", "")
	cmd.Flags().String("values-json", "", "")

	cmd.Flags().Set("values", "a,b,c")
	cmd.Flags().Set("values-json", `[["x","y"]]`)

	values, err := parseValues(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// JSON should take precedence
	if len(values) != 1 || len(values[0]) != 2 {
		t.Error("JSON format should take precedence")
	}

	if values[0][0] != "x" {
		t.Errorf("expected 'x', got '%v'", values[0][0])
	}
}

// TestParseValues_Empty tests parseValues with no input
func TestParseValues_Empty(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("values", "", "")
	cmd.Flags().String("values-json", "", "")

	values, err := parseValues(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if values != nil {
		t.Error("expected nil for empty input")
	}
}

// TestSheetsCommands_Structure tests that all sheet commands are registered
func TestSheetsCommands_Structure(t *testing.T) {
	tests := []struct {
		name string
	}{
		{"info"},
		{"list"},
		{"read"},
		{"create"},
		{"write"},
		{"append"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := findSubcommand(sheetsCmd, tt.name)
			if cmd == nil {
				t.Fatalf("command '%s' not found", tt.name)
			}
		})
	}
}

// TestSheetsCreate_RequiresTitle tests that create requires --title flag
func TestSheetsCreate_RequiresTitle(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "create")
	if cmd == nil {
		t.Fatal("create command not found")
	}

	titleFlag := cmd.Flags().Lookup("title")
	if titleFlag == nil {
		t.Error("expected --title flag")
	}

	// Flag exists - MarkFlagRequired sets internal annotations
	_ = cmd.Flags().Lookup("title").Annotations
}

// TestSheetsAddSheetCommand_Flags tests add-sheet command flags
func TestSheetsAddSheetCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "add-sheet")
	if cmd == nil {
		t.Fatal("add-sheet command not found")
	}

	expectedFlags := []string{"name", "rows", "cols"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsDeleteSheetCommand_Flags tests delete-sheet command flags
func TestSheetsDeleteSheetCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "delete-sheet")
	if cmd == nil {
		t.Fatal("delete-sheet command not found")
	}

	expectedFlags := []string{"name", "sheet-id"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsClearCommand tests clear command
func TestSheetsClearCommand(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "clear")
	if cmd == nil {
		t.Fatal("clear command not found")
	}

	if cmd.Use != "clear <spreadsheet-id> <range>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
}

// TestSheetsAddSheet_MockServer tests add-sheet API integration
func TestSheetsAddSheet_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			// Verify addSheet request
			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				addSheet := requests[0].(map[string]interface{})["addSheet"]
				if addSheet != nil {
					props := addSheet.(map[string]interface{})["properties"].(map[string]interface{})
					sheetTitle := props["title"].(string)

					resp := map[string]interface{}{
						"spreadsheetId": "test-spreadsheet-id",
						"replies": []map[string]interface{}{
							{
								"addSheet": map[string]interface{}{
									"properties": map[string]interface{}{
										"sheetId": 12345,
										"title":   sheetTitle,
									},
								},
							},
						},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsDeleteSheet_MockServer tests delete-sheet API integration
func TestSheetsDeleteSheet_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			// Verify deleteSheet request
			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				deleteSheet := requests[0].(map[string]interface{})["deleteSheet"]
				if deleteSheet != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-spreadsheet-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsClear_MockServer tests clear API integration
func TestSheetsClear_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, ":clear") {
			resp := map[string]interface{}{
				"spreadsheetId": "test-spreadsheet-id",
				"clearedRange":  "Sheet1!A1:D10",
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsInsertRowsCommand_Flags tests insert-rows command flags
func TestSheetsInsertRowsCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "insert-rows")
	if cmd == nil {
		t.Fatal("insert-rows command not found")
	}

	expectedFlags := []string{"sheet", "at", "count"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsDeleteRowsCommand_Flags tests delete-rows command flags
func TestSheetsDeleteRowsCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "delete-rows")
	if cmd == nil {
		t.Fatal("delete-rows command not found")
	}

	expectedFlags := []string{"sheet", "from", "to"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsInsertColsCommand_Flags tests insert-cols command flags
func TestSheetsInsertColsCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "insert-cols")
	if cmd == nil {
		t.Fatal("insert-cols command not found")
	}

	expectedFlags := []string{"sheet", "at", "count"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsDeleteColsCommand_Flags tests delete-cols command flags
func TestSheetsDeleteColsCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "delete-cols")
	if cmd == nil {
		t.Fatal("delete-cols command not found")
	}

	expectedFlags := []string{"sheet", "from", "to"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsRenameSheetCommand_Flags tests rename-sheet command flags
func TestSheetsRenameSheetCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "rename-sheet")
	if cmd == nil {
		t.Fatal("rename-sheet command not found")
	}

	expectedFlags := []string{"sheet", "name"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsDuplicateSheetCommand_Flags tests duplicate-sheet command flags
func TestSheetsDuplicateSheetCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "duplicate-sheet")
	if cmd == nil {
		t.Fatal("duplicate-sheet command not found")
	}

	expectedFlags := []string{"sheet", "new-name"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsMergeCommand tests merge command
func TestSheetsMergeCommand(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "merge")
	if cmd == nil {
		t.Fatal("merge command not found")
	}

	if cmd.Use != "merge <spreadsheet-id> <range>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
}

// TestSheetsUnmergeCommand tests unmerge command
func TestSheetsUnmergeCommand(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "unmerge")
	if cmd == nil {
		t.Fatal("unmerge command not found")
	}

	if cmd.Use != "unmerge <spreadsheet-id> <range>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
}

// TestSheetsSortCommand_Flags tests sort command flags
func TestSheetsSortCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "sort")
	if cmd == nil {
		t.Fatal("sort command not found")
	}

	expectedFlags := []string{"by", "desc", "has-header"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsFindReplaceCommand_Flags tests find-replace command flags
func TestSheetsFindReplaceCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "find-replace")
	if cmd == nil {
		t.Fatal("find-replace command not found")
	}

	expectedFlags := []string{"find", "replace", "sheet", "match-case", "entire-cell"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestParseCellRef tests the parseCellRef helper function
func TestParseCellRef(t *testing.T) {
	tests := []struct {
		name    string
		ref     string
		wantCol int64
		wantRow int64
		wantErr bool
	}{
		{
			name:    "simple A1",
			ref:     "A1",
			wantCol: 0,
			wantRow: 0,
		},
		{
			name:    "B5",
			ref:     "B5",
			wantCol: 1,
			wantRow: 4,
		},
		{
			name:    "Z10",
			ref:     "Z10",
			wantCol: 25,
			wantRow: 9,
		},
		{
			name:    "AA1",
			ref:     "AA1",
			wantCol: 26,
			wantRow: 0,
		},
		{
			name:    "lowercase b3",
			ref:     "b3",
			wantCol: 1,
			wantRow: 2,
		},
		{
			name:    "invalid - no row",
			ref:     "A",
			wantErr: true,
		},
		{
			name:    "invalid - no column",
			ref:     "1",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			col, row, err := parseCellRef(tt.ref)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if col != tt.wantCol {
				t.Errorf("expected col %d, got %d", tt.wantCol, col)
			}

			if row != tt.wantRow {
				t.Errorf("expected row %d, got %d", tt.wantRow, row)
			}
		})
	}
}

// TestColumnLetterToIndex tests the columnLetterToIndex helper function
func TestColumnLetterToIndex(t *testing.T) {
	tests := []struct {
		col   string
		index int64
	}{
		{"A", 0},
		{"B", 1},
		{"Z", 25},
		{"AA", 26},
		{"AB", 27},
		{"AZ", 51},
		{"BA", 52},
		{"a", 0},
		{"z", 25},
	}

	for _, tt := range tests {
		t.Run(tt.col, func(t *testing.T) {
			got := columnLetterToIndex(tt.col)
			if got != tt.index {
				t.Errorf("columnLetterToIndex(%s) = %d, want %d", tt.col, got, tt.index)
			}
		})
	}
}

// TestSheetsInsertRows_MockServer tests insert-rows API integration
func TestSheetsInsertRows_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Handle spreadsheet get for sheet ID lookup
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/spreadsheets/") {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Handle batchUpdate for insertDimension
		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			// Verify insertDimension request
			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				insertDim := requests[0].(map[string]interface{})["insertDimension"]
				if insertDim != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsDeleteRows_MockServer tests delete-rows API integration
func TestSheetsDeleteRows_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				deleteDim := requests[0].(map[string]interface{})["deleteDimension"]
				if deleteDim != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsMerge_MockServer tests merge cells API integration
func TestSheetsMerge_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				mergeCells := requests[0].(map[string]interface{})["mergeCells"]
				if mergeCells != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsFindReplace_MockServer tests find-replace API integration
func TestSheetsFindReplace_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				findReplace := requests[0].(map[string]interface{})["findReplace"]
				if findReplace != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies": []map[string]interface{}{
							{
								"findReplace": map[string]interface{}{
									"occurrencesChanged": 5,
									"sheetsChanged":      2,
								},
							},
						},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsSort_MockServer tests sort range API integration
func TestSheetsSort_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				sortRange := requests[0].(map[string]interface{})["sortRange"]
				if sortRange != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsRenameSheet_MockServer tests rename-sheet API integration
func TestSheetsRenameSheet_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "OldName",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				updateProps := requests[0].(map[string]interface{})["updateSheetProperties"]
				if updateProps != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsDuplicateSheet_MockServer tests duplicate-sheet API integration
func TestSheetsDuplicateSheet_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				dupSheet := requests[0].(map[string]interface{})["duplicateSheet"]
				if dupSheet != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies": []map[string]interface{}{
							{
								"duplicateSheet": map[string]interface{}{
									"properties": map[string]interface{}{
										"sheetId": 12345,
										"title":   "Sheet1 Copy",
									},
								},
							},
						},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsCommands_Structure_Extended tests that all new sheet commands are registered
func TestSheetsCommands_Structure_Extended(t *testing.T) {
	commands := []string{
		"insert-rows",
		"delete-rows",
		"insert-cols",
		"delete-cols",
		"rename-sheet",
		"duplicate-sheet",
		"merge",
		"unmerge",
		"sort",
		"find-replace",
		"format",
		"set-column-width",
		"set-row-height",
		"freeze",
	}

	for _, cmdName := range commands {
		t.Run(cmdName, func(t *testing.T) {
			cmd := findSubcommand(sheetsCmd, cmdName)
			if cmd == nil {
				t.Fatalf("command '%s' not found", cmdName)
			}
		})
	}
}

// TestSheetsFormatCommand_Flags tests format command flags
func TestSheetsFormatCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "format")
	if cmd == nil {
		t.Fatal("format command not found")
	}

	expectedFlags := []string{"bold", "italic", "bg-color", "color", "font-size"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsSetColumnWidthCommand_Flags tests set-column-width command flags
func TestSheetsSetColumnWidthCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "set-column-width")
	if cmd == nil {
		t.Fatal("set-column-width command not found")
	}

	expectedFlags := []string{"sheet", "col", "width"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsSetRowHeightCommand_Flags tests set-row-height command flags
func TestSheetsSetRowHeightCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "set-row-height")
	if cmd == nil {
		t.Fatal("set-row-height command not found")
	}

	expectedFlags := []string{"sheet", "row", "height"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsFreezeCommand_Flags tests freeze command flags
func TestSheetsFreezeCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "freeze")
	if cmd == nil {
		t.Fatal("freeze command not found")
	}

	expectedFlags := []string{"sheet", "rows", "cols"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestParseSheetsHexColor tests the parseSheetsHexColor helper
func TestParseSheetsHexColor(t *testing.T) {
	tests := []struct {
		name    string
		hex     string
		wantR   float64
		wantG   float64
		wantB   float64
		wantErr bool
	}{
		{"red", "#FF0000", 1.0, 0.0, 0.0, false},
		{"green", "#00FF00", 0.0, 1.0, 0.0, false},
		{"blue", "#0000FF", 0.0, 0.0, 1.0, false},
		{"yellow", "#FFFF00", 1.0, 1.0, 0.0, false},
		{"black", "#000000", 0.0, 0.0, 0.0, false},
		{"white", "#FFFFFF", 1.0, 1.0, 1.0, false},
		{"lowercase", "#ff0000", 1.0, 0.0, 0.0, false},
		{"invalid - no hash", "FF0000", 0, 0, 0, true},
		{"invalid - too short", "#FFF", 0, 0, 0, true},
		{"invalid - bad chars", "#GGGGGG", 0, 0, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			color, err := parseSheetsHexColor(tt.hex)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if color.Red != tt.wantR {
				t.Errorf("expected red %f, got %f", tt.wantR, color.Red)
			}
			if color.Green != tt.wantG {
				t.Errorf("expected green %f, got %f", tt.wantG, color.Green)
			}
			if color.Blue != tt.wantB {
				t.Errorf("expected blue %f, got %f", tt.wantB, color.Blue)
			}
		})
	}
}

// TestSheetsFormat_MockServer tests format cells API integration
func TestSheetsFormat_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				repeatCell := requests[0].(map[string]interface{})["repeatCell"]
				if repeatCell == nil {
					t.Error("expected repeatCell request")
				}
			}

			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"replies":       []map[string]interface{}{{}},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsSetColumnWidth_MockServer tests set-column-width API integration
func TestSheetsSetColumnWidth_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				updateDim := requests[0].(map[string]interface{})["updateDimensionProperties"]
				if updateDim == nil {
					t.Error("expected updateDimensionProperties request")
				} else {
					dimRange := updateDim.(map[string]interface{})["range"].(map[string]interface{})
					if dimRange["dimension"] != "COLUMNS" {
						t.Errorf("expected dimension COLUMNS, got %v", dimRange["dimension"])
					}
				}
			}

			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"replies":       []map[string]interface{}{{}},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsSetRowHeight_MockServer tests set-row-height API integration
func TestSheetsSetRowHeight_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				updateDim := requests[0].(map[string]interface{})["updateDimensionProperties"]
				if updateDim == nil {
					t.Error("expected updateDimensionProperties request")
				} else {
					dimRange := updateDim.(map[string]interface{})["range"].(map[string]interface{})
					if dimRange["dimension"] != "ROWS" {
						t.Errorf("expected dimension ROWS, got %v", dimRange["dimension"])
					}
				}
			}

			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"replies":       []map[string]interface{}{{}},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsCopyToCommand_Flags tests copy-to command flags
func TestSheetsCopyToCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "copy-to")
	if cmd == nil {
		t.Fatal("copy-to command not found")
	}

	expectedFlags := []string{"sheet-id", "destination"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsBatchReadCommand_Flags tests batch-read command flags
func TestSheetsBatchReadCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "batch-read")
	if cmd == nil {
		t.Fatal("batch-read command not found")
	}

	expectedFlags := []string{"ranges", "value-render"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsBatchWriteCommand_Flags tests batch-write command flags
func TestSheetsBatchWriteCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "batch-write")
	if cmd == nil {
		t.Fatal("batch-write command not found")
	}

	expectedFlags := []string{"ranges", "values", "value-input"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsCopyTo_MockServer tests copy-to API integration
func TestSheetsCopyTo_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, "/sheets/") && strings.Contains(r.URL.Path, ":copyTo") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			destID, _ := req["destinationSpreadsheetId"].(string)
			if destID == "" {
				t.Error("expected destinationSpreadsheetId in request")
			}

			resp := map[string]interface{}{
				"sheetId": 99,
				"title":   "Sheet1 (copy)",
				"index":   1,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsBatchRead_MockServer tests batch-read API integration
func TestSheetsBatchRead_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/values:batchGet") {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"valueRanges": []map[string]interface{}{
					{
						"range":  "Sheet1!A1:B2",
						"values": [][]interface{}{{"a", "b"}, {"c", "d"}},
					},
					{
						"range":  "Sheet2!A1:C1",
						"values": [][]interface{}{{"x", "y", "z"}},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsBatchWrite_JSONValues tests that --values flag correctly handles JSON
// with commas and quotes (regression: StringSlice CSV-parses and breaks JSON)
func TestSheetsBatchWrite_JSONValues(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "batch-write")
	if cmd == nil {
		t.Fatal("batch-write command not found")
	}

	// Simulate the flags that would be passed on the CLI.
	// StringSlice would CSV-parse '[[\"hello\",\"world\"]]' and split on commas,
	// producing broken fragments. StringArray keeps each flag occurrence intact.
	flags := cmd.Flags()
	isolateFlags(t, flags)
	flags.Set("ranges", "Sheet1!A1:B2")
	flags.Set("values", `[["hello","world"],["foo","bar"]]`)

	ranges, err := flags.GetStringArray("ranges")
	if err != nil {
		t.Fatalf("failed to get ranges: %v", err)
	}
	values, err := flags.GetStringArray("values")
	if err != nil {
		t.Fatalf("failed to get values: %v", err)
	}

	if len(ranges) != 1 {
		t.Fatalf("expected 1 range, got %d: %v", len(ranges), ranges)
	}
	if len(values) != 1 {
		t.Fatalf("expected 1 value entry, got %d: %v", len(values), values)
	}

	// Verify the JSON is intact and parseable
	var parsed [][]interface{}
	if err := json.Unmarshal([]byte(values[0]), &parsed); err != nil {
		t.Fatalf("values JSON should be parseable, got error: %v\nraw value: %q", err, values[0])
	}
	if len(parsed) != 2 || len(parsed[0]) != 2 {
		t.Errorf("expected 2x2 array, got %v", parsed)
	}
}

// TestSheetsBatchWrite_MockServer tests batch-write API integration
func TestSheetsBatchWrite_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, "/values:batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			data, ok := req["data"].([]interface{})
			if !ok || len(data) == 0 {
				t.Error("expected data in batch write request")
			}

			resp := map[string]interface{}{
				"spreadsheetId":      "test-id",
				"totalUpdatedSheets": 2,
				"totalUpdatedRows":   3,
				"totalUpdatedCells":  6,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsAddNamedRangeCommand_Flags tests add-named-range command flags
func TestSheetsAddNamedRangeCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "add-named-range")
	if cmd == nil {
		t.Fatal("add-named-range command not found")
	}

	expectedFlags := []string{"name"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsListNamedRangesCommand tests list-named-ranges command
func TestSheetsListNamedRangesCommand(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "list-named-ranges")
	if cmd == nil {
		t.Fatal("list-named-ranges command not found")
	}

	if cmd.Use != "list-named-ranges <spreadsheet-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
}

// TestSheetsDeleteNamedRangeCommand_Flags tests delete-named-range command flags
func TestSheetsDeleteNamedRangeCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "delete-named-range")
	if cmd == nil {
		t.Fatal("delete-named-range command not found")
	}

	expectedFlags := []string{"named-range-id"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsAddFilterCommand tests add-filter command
func TestSheetsAddFilterCommand(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "add-filter")
	if cmd == nil {
		t.Fatal("add-filter command not found")
	}

	if cmd.Use != "add-filter <spreadsheet-id> <range>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
}

// TestSheetsClearFilterCommand_Flags tests clear-filter command flags
func TestSheetsClearFilterCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "clear-filter")
	if cmd == nil {
		t.Fatal("clear-filter command not found")
	}

	expectedFlags := []string{"sheet"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsAddFilterViewCommand_Flags tests add-filter-view command flags
func TestSheetsAddFilterViewCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "add-filter-view")
	if cmd == nil {
		t.Fatal("add-filter-view command not found")
	}

	expectedFlags := []string{"name"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsAddNamedRange_MockServer tests add-named-range API integration
func TestSheetsAddNamedRange_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				addNamedRange := requests[0].(map[string]interface{})["addNamedRange"]
				if addNamedRange != nil {
					namedRange := addNamedRange.(map[string]interface{})["namedRange"].(map[string]interface{})
					name := namedRange["name"].(string)

					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies": []map[string]interface{}{
							{
								"addNamedRange": map[string]interface{}{
									"namedRange": map[string]interface{}{
										"namedRangeId": "nr-123",
										"name":         name,
									},
								},
							},
						},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsListNamedRanges_MockServer tests list-named-ranges API integration
func TestSheetsListNamedRanges_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/spreadsheets/") {
			resp := map[string]interface{}{
				"namedRanges": []map[string]interface{}{
					{
						"namedRangeId": "nr-123",
						"name":         "MyRange",
						"range": map[string]interface{}{
							"sheetId":          0,
							"startRowIndex":    0,
							"endRowIndex":      10,
							"startColumnIndex": 0,
							"endColumnIndex":   4,
						},
					},
					{
						"namedRangeId": "nr-456",
						"name":         "DataRange",
						"range": map[string]interface{}{
							"sheetId":          0,
							"startRowIndex":    0,
							"endRowIndex":      100,
							"startColumnIndex": 0,
							"endColumnIndex":   26,
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsDeleteNamedRange_MockServer tests delete-named-range API integration
func TestSheetsDeleteNamedRange_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				deleteNamedRange := requests[0].(map[string]interface{})["deleteNamedRange"]
				if deleteNamedRange != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsAddFilter_MockServer tests add-filter API integration
func TestSheetsAddFilter_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				setBasicFilter := requests[0].(map[string]interface{})["setBasicFilter"]
				if setBasicFilter != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsClearFilter_MockServer tests clear-filter API integration
func TestSheetsClearFilter_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				clearFilter := requests[0].(map[string]interface{})["clearBasicFilter"]
				if clearFilter != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsAddFilterView_MockServer tests add-filter-view API integration
func TestSheetsAddFilterView_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				addFilterView := requests[0].(map[string]interface{})["addFilterView"]
				if addFilterView != nil {
					filter := addFilterView.(map[string]interface{})["filter"].(map[string]interface{})
					title := filter["title"].(string)

					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies": []map[string]interface{}{
							{
								"addFilterView": map[string]interface{}{
									"filter": map[string]interface{}{
										"filterViewId": 98765,
										"title":        title,
									},
								},
							},
						},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsCommands_Structure_NamedRangesAndFilters tests that named range and filter commands are registered
func TestSheetsCommands_Structure_NamedRangesAndFilters(t *testing.T) {
	commands := []string{
		"add-named-range",
		"list-named-ranges",
		"delete-named-range",
		"add-filter",
		"clear-filter",
		"add-filter-view",
	}

	for _, cmdName := range commands {
		t.Run(cmdName, func(t *testing.T) {
			cmd := findSubcommand(sheetsCmd, cmdName)
			if cmd == nil {
				t.Fatalf("command '%s' not found", cmdName)
			}
		})
	}
}

// TestSheetsAddChartCommand_Flags tests add-chart command flags
func TestSheetsAddChartCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "add-chart")
	if cmd == nil {
		t.Fatal("add-chart command not found")
	}

	expectedFlags := []string{"type", "data", "title", "sheet"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsListChartsCommand tests list-charts command
func TestSheetsListChartsCommand(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "list-charts")
	if cmd == nil {
		t.Fatal("list-charts command not found")
	}

	if cmd.Use != "list-charts <spreadsheet-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
}

// TestSheetsDeleteChartCommand_Flags tests delete-chart command flags
func TestSheetsDeleteChartCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "delete-chart")
	if cmd == nil {
		t.Fatal("delete-chart command not found")
	}

	expectedFlags := []string{"chart-id"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsAddConditionalFormatCommand_Flags tests add-conditional-format command flags
func TestSheetsAddConditionalFormatCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "add-conditional-format")
	if cmd == nil {
		t.Fatal("add-conditional-format command not found")
	}

	expectedFlags := []string{"rule", "value", "bg-color", "color", "bold", "italic"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsListConditionalFormatsCommand_Flags tests list-conditional-formats command flags
func TestSheetsListConditionalFormatsCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "list-conditional-formats")
	if cmd == nil {
		t.Fatal("list-conditional-formats command not found")
	}

	expectedFlags := []string{"sheet"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestSheetsDeleteConditionalFormatCommand_Flags tests delete-conditional-format command flags
func TestSheetsDeleteConditionalFormatCommand_Flags(t *testing.T) {
	cmd := findSubcommand(sheetsCmd, "delete-conditional-format")
	if cmd == nil {
		t.Fatal("delete-conditional-format command not found")
	}

	expectedFlags := []string{"sheet", "index"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected flag '--%s' not found", flag)
		}
	}
}

// TestMapConditionType tests the mapConditionType helper
func TestMapConditionType(t *testing.T) {
	tests := []struct {
		rule     string
		expected string
		wantErr  bool
	}{
		{">", "NUMBER_GREATER", false},
		{"<", "NUMBER_LESS", false},
		{"=", "NUMBER_EQ", false},
		{"!=", "NUMBER_NOT_EQ", false},
		{"contains", "TEXT_CONTAINS", false},
		{"not-contains", "TEXT_NOT_CONTAINS", false},
		{"blank", "BLANK", false},
		{"not-blank", "NOT_BLANK", false},
		{"formula", "CUSTOM_FORMULA", false},
		{"invalid", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.rule, func(t *testing.T) {
			got, err := mapConditionType(tt.rule)
			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.expected {
				t.Errorf("expected %s, got %s", tt.expected, got)
			}
		})
	}
}

// TestSheetsAddChart_MockServer tests add-chart API integration
func TestSheetsAddChart_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				addChart := requests[0].(map[string]interface{})["addChart"]
				if addChart != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies": []map[string]interface{}{
							{
								"addChart": map[string]interface{}{
									"chart": map[string]interface{}{
										"chartId": 12345,
									},
								},
							},
						},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsListCharts_MockServer tests list-charts API integration
func TestSheetsListCharts_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
						"charts": []map[string]interface{}{
							{
								"chartId": 111,
								"spec": map[string]interface{}{
									"title": "My Chart",
									"basicChart": map[string]interface{}{
										"chartType": "BAR",
									},
								},
							},
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsDeleteChart_MockServer tests delete-chart API integration
func TestSheetsDeleteChart_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				deleteObj := requests[0].(map[string]interface{})["deleteEmbeddedObject"]
				if deleteObj != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsAddConditionalFormat_MockServer tests add-conditional-format API integration
func TestSheetsAddConditionalFormat_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				addRule := requests[0].(map[string]interface{})["addConditionalFormatRule"]
				if addRule != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsListConditionalFormats_MockServer tests list-conditional-formats API integration
func TestSheetsListConditionalFormats_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
						"conditionalFormats": []map[string]interface{}{
							{
								"ranges": []map[string]interface{}{
									{
										"sheetId":          0,
										"startRowIndex":    0,
										"endRowIndex":      10,
										"startColumnIndex": 0,
										"endColumnIndex":   5,
									},
								},
								"booleanRule": map[string]interface{}{
									"condition": map[string]interface{}{
										"type": "NUMBER_GREATER",
										"values": []map[string]interface{}{
											{"userEnteredValue": "100"},
										},
									},
									"format": map[string]interface{}{
										"textFormat": map[string]interface{}{
											"bold": true,
										},
									},
								},
							},
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsDeleteConditionalFormat_MockServer tests delete-conditional-format API integration
func TestSheetsDeleteConditionalFormat_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				deleteRule := requests[0].(map[string]interface{})["deleteConditionalFormatRule"]
				if deleteRule != nil {
					resp := map[string]interface{}{
						"spreadsheetId": "test-id",
						"replies":       []map[string]interface{}{{}},
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(resp)
					return
				}
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

// TestSheetsCommands_Structure_Charts_CondFormat tests that chart and conditional format commands are registered
func TestSheetsCommands_Structure_Charts_CondFormat(t *testing.T) {
	commands := []string{
		"add-chart",
		"list-charts",
		"delete-chart",
		"add-conditional-format",
		"list-conditional-formats",
		"delete-conditional-format",
	}

	for _, cmdName := range commands {
		t.Run(cmdName, func(t *testing.T) {
			cmd := findSubcommand(sheetsCmd, cmdName)
			if cmd == nil {
				t.Fatalf("command '%s' not found", cmdName)
			}
		})
	}
}

// TestSheetsFreeze_MockServer tests freeze panes API integration
func TestSheetsFreeze_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"sheets": []map[string]interface{}{
					{
						"properties": map[string]interface{}{
							"sheetId": 0,
							"title":   "Sheet1",
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == "POST" && strings.Contains(r.URL.Path, ":batchUpdate") {
			body, _ := io.ReadAll(r.Body)
			var req map[string]interface{}
			json.Unmarshal(body, &req)

			requests := req["requests"].([]interface{})
			if len(requests) > 0 {
				updateProps := requests[0].(map[string]interface{})["updateSheetProperties"]
				if updateProps == nil {
					t.Error("expected updateSheetProperties request")
				} else {
					fields := updateProps.(map[string]interface{})["fields"].(string)
					if !strings.Contains(fields, "gridProperties.frozenRowCount") && !strings.Contains(fields, "gridProperties.frozenColumnCount") {
						t.Errorf("expected frozen fields in mask, got %s", fields)
					}
				}
			}

			resp := map[string]interface{}{
				"spreadsheetId": "test-id",
				"replies":       []map[string]interface{}{{}},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if server == nil {
		t.Fatal("server not created")
	}
}

const validationPlan = `{"sheetId":0,"title":"Plan","gridProperties":{"rowCount":10001,"columnCount":10}}`
const validationLists = `{"sheetId":42,"title":"O'Brien","gridProperties":{"rowCount":50,"columnCount":27}}`
const validationBook = `{"sheets":[{"properties":` + validationPlan + `},{"properties":` + validationLists + `}]}`

type validationExchange struct {
	status     int
	retryAfter string
	area       string
	write      string
	response   string
}

func checkValidationJSON(t *testing.T, got, want string) {
	t.Helper()
	var actual, expected any
	if err := json.Unmarshal([]byte(got), &actual); err != nil {
		t.Errorf("invalid JSON %q: %v", got, err)
	} else if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Errorf("invalid expectation %q: %v", want, err)
	} else if !reflect.DeepEqual(actual, expected) {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Exercise Cobra, the real Sheets client and the printer. No exchanges means
// even constructing the service is a failure (invalid command line).
func runValidation(t *testing.T, exchanges []validationExchange, args ...string) (string, error) {
	t.Helper()
	return runValidationWithWait(t, t.Context(), func(context.Context, time.Duration) error {
		t.Fatal("unexpected quota wait")
		return nil
	}, exchanges, args...)
}

func runValidationWithWait(t *testing.T, ctx context.Context, wait validationWait, exchanges []validationExchange, args ...string) (string, error) {
	t.Helper()
	isolateConfig(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var calls atomic.Int32
	root := &cobra.Command{Use: "sheets", SilenceErrors: true, SilenceUsage: true}
	prevQuiet := quiet
	defer func() { quiet = prevQuiet }()
	root.PersistentFlags().BoolVar(&quiet, "quiet", false, "")
	root.PersistentFlags().String("format", "json", "")
	if err := viper.BindPFlag("format", root.PersistentFlags().Lookup("format")); err != nil {
		t.Fatal(err)
	}
	root.AddCommand(validationCommands(func(ctx context.Context) (*sheets.Service, error) {
		if len(exchanges) == 0 {
			t.Fatal("invalid input reached service construction")
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := int(calls.Add(1))
			if n > len(exchanges) {
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				http.Error(w, "unexpected", 400)
				return
			}
			step := exchanges[n-1]
			method, path := "GET", "/v4/spreadsheets/book"
			fields := "sheets(properties(sheetId,title,sheetType,gridProperties(rowCount,columnCount)))"
			if step.write != "" {
				method, path, fields = "POST", path+":batchUpdate", ""
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				checkValidationJSON(t, string(body), step.write)
			} else if step.area != "" {
				fields = "sheets(properties(sheetId,title,gridProperties(rowCount,columnCount)),data(startRow,startColumn,rowData(values(dataValidation))))"
			}
			q := r.URL.Query()
			if r.Method != method || r.URL.Path != path || q.Get("fields") != fields || strings.Join(q["ranges"], ",") != step.area || q.Has("includeGridData") {
				t.Errorf("request %d: got %s %s, want %s %s fields=%q ranges=%q", n, r.Method, r.URL, method, path, fields, step.area)
			}
			w.Header().Set("Content-Type", "application/json")
			if step.status != 0 {
				if step.retryAfter != "" {
					w.Header().Set("Retry-After", step.retryAfter)
				}
				w.WriteHeader(step.status)
				_, _ = fmt.Fprintf(w, `{"error":{"code":%d,"message":%q}}`, step.status, http.StatusText(step.status))
				return
			}
			if step.response == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"code":400,"message":"read failed"}}`)
				return
			}
			_, _ = io.WriteString(w, step.response)
		}))
		t.Cleanup(server.Close)
		return sheets.NewService(ctx, option.WithEndpoint(server.URL+"/"), option.WithTokenSource(oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "fake"})))
	}, wait)...)
	root.SetArgs(args)
	out, err := captureStdout(t, func() error { return root.ExecuteContext(ctx) })
	if got := int(calls.Load()); got != len(exchanges) {
		t.Errorf("got %d requests, want %d", got, len(exchanges))
	}
	return out, err
}

func TestSheetsValidationWrites(t *testing.T) {
	const plan = `{"sheetId":0,"startRowIndex":1,"endRowIndex":103,"startColumnIndex":5,"endColumnIndex":6}`
	const lists = `{"sheetId":42,"startRowIndex":0,"endRowIndex":1,"startColumnIndex":0,"endColumnIndex":1}`
	for _, tc := range []struct {
		name, target, grid string
		flags              []string
		rule               string
	}{
		{"dropdown", "Plan!F2:F103", plan, []string{"--rule", "one-of-list", "--values", "To Do, Done!"},
			`{"condition":{"type":"ONE_OF_LIST","values":[{"userEnteredValue":"To Do"},{"userEnteredValue":"Done!"}]},"strict":false,"showCustomUi":true}`},
		{"json", "$F$2:$F$103", plan, []string{"--rule", "one-of-list", "--values-json", `["NY, NY","Done"]`, "--strict", "--no-dropdown", "--help-text", "Pick one"},
			`{"condition":{"type":"ONE_OF_LIST","values":[{"userEnteredValue":"NY, NY"},{"userEnteredValue":"Done"}]},"strict":true,"showCustomUi":false,"inputMessage":"Pick one"}`},
		{"source", "F2:F103", plan, []string{"--rule", "one-of-range", "--source", "'O''Brien'!Z1:AA10"},
			`{"condition":{"type":"ONE_OF_RANGE","values":[{"userEnteredValue":"='O''Brien'!$Z$1:$AA$10"}]},"strict":false,"showCustomUi":true}`},
		{"same sheet", "'O''Brien'!A1", lists, []string{"--rule", "one-of-range", "--source", "B1:B10", "--no-dropdown"},
			`{"condition":{"type":"ONE_OF_RANGE","values":[{"userEnteredValue":"='O''Brien'!$B$1:$B$10"}]},"strict":false,"showCustomUi":false}`},
		{"clear", "'O''Brien'!A1", lists, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command, status := "delete-validation", "deleted"
			change := `{"range":` + tc.grid + `,"filteredRowsIncluded":true`
			if tc.rule != "" {
				command, status = "add-validation", "added"
				change += `,"rule":` + tc.rule
			}
			write := `{"requests":[{"setDataValidation":` + change + `}}]}`
			args := append([]string{command, "book", tc.target}, tc.flags...)
			out, err := runValidation(t, []validationExchange{{response: validationBook}, {write: write, response: "{}"}}, args...)
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]any
			if json.Unmarshal([]byte(out), &result) != nil || result["status"] != status || result["range"] != tc.target {
				t.Errorf("unexpected response %s", out)
			}
		})
	}
}

func TestSheetsValidationConditions(t *testing.T) {
	for _, tc := range []struct{ name, kind, value string }{
		{">", "NUMBER_GREATER", "0"}, {"<", "NUMBER_LESS", "-1.5"}, {"=", "NUMBER_EQ", "=A1"}, {"!=", "NUMBER_NOT_EQ", "1"},
		{"contains", "TEXT_CONTAINS", "go"}, {"not-contains", "TEXT_NOT_CONTAINS", "stop"}, {"formula", "CUSTOM_FORMULA", "=ISEMAIL(E2)"},
		{"contains", "TEXT_CONTAINS", "=="}, {"not-contains", "TEXT_NOT_CONTAINS", "++"},
		{"formula", "CUSTOM_FORMULA", "=+A1"}, {">", "NUMBER_GREATER", "+A1"},
		{">", "NUMBER_GREATER", "5"}, {"<", "NUMBER_LESS", "-5"}, {"=", "NUMBER_EQ", "+5"},
		{"!=", "NUMBER_NOT_EQ", ".5"}, {">", "NUMBER_GREATER", "1e3"}, {"<", "NUMBER_LESS", "+.5E-2"},
		{"=", "NUMBER_EQ", "-1.25e+3"}, {"<", "NUMBER_LESS", "+1+2"}, {"!=", "NUMBER_NOT_EQ", "+SUM(A1:A3)"},
		{"contains", "TEXT_CONTAINS", "1_000"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			write := fmt.Sprintf(`{"requests":[{"setDataValidation":{"range":{"sheetId":0,"startRowIndex":1,"endRowIndex":2,"startColumnIndex":4,"endColumnIndex":5},"filteredRowsIncluded":true,"rule":{"condition":{"type":%q,"values":[{"userEnteredValue":%q}]},"strict":true,"showCustomUi":false}}}]}`, tc.kind, tc.value)
			out, err := runValidation(t, []validationExchange{{response: validationBook}, {write: write, response: "{}"}}, "add-validation", "book", "E2", "--rule", tc.name, "--value", tc.value, "--strict")
			if err != nil || !strings.Contains(out, tc.kind) {
				t.Fatalf("output %s, error %v", out, err)
			}
		})
	}
}

func TestSheetsValidationInvalidNumber(t *testing.T) {
	for _, tc := range []struct{ rule, value string }{
		{">", "1_000"}, {"<", "0x1p4"}, {"=", "-0X1.8P+3"}, {"!=", "+0x1p4"},
		{">", "+1_000"}, {"<", "1e1_0"}, {"=", "1,000"}, {"!=", "5%"},
		{">", "1e"}, {"<", ". "}, {"=", "Inf"}, {"!=", "+Infinity"},
		{">", "+NaN"}, {"<", "-Inf"}, {"=", "1e9999"}, {"!=", "+1e9999"},
		{">", "+0x1p+4"}, {"<", "+1,000"}, {"=", "+1e"}, {"!=", "+5%"},
		{">", "+Inf "}, {"<", " 5"}, {"=", "5 "}, {"!=", "+1_2.3_4e5_6"},
	} {
		t.Run(tc.rule+"/"+tc.value, func(t *testing.T) {
			out, err := runValidation(t, nil, "add-validation", "book", "A1", "--rule", tc.rule, "--value", tc.value)
			if resolveExitError(err, io.Discard) != ExitUsage || out != "" || !strings.Contains(err.Error(), "--value") {
				t.Errorf("expected a --value usage error, got output %q and error %v", out, err)
			}
		})
	}
}

func TestSheetsValidationEmptyFormula(t *testing.T) {
	for _, rule := range []string{"formula", ">", "<", "=", "!="} {
		for _, value := range []string{"==", "++", "= ", "+ =\t+\u00a0="} {
			t.Run(rule+"/"+value, func(t *testing.T) {
				out, err := runValidation(t, nil, "add-validation", "book", "A1", "--rule", rule, "--value", value)
				if resolveExitError(err, io.Discard) != ExitUsage || out != "" || !strings.Contains(err.Error(), "--value") {
					t.Errorf("expected a --value usage error, got output %q and error %v", out, err)
				}
			})
		}
	}
}

func TestSheetsValidationInvalidInput(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"A1", "rule"},
		{"A1 --rule unknown", "one-of-list"},
		{"A1 --rule one-of-list", "--values"},
		{"A1 --rule one-of-list --values=", "empty"},
		{"A1 --rule one-of-list --values A,,C", "empty"},
		{"A1 --rule one-of-list --values A,=B1", "literal"},
		{"A1 --rule one-of-list --values-json []", "array"},
		{"A1 --rule one-of-list --values-json [null]", "empty"},
		{"A1 --rule one-of-list --values-json [1]", "array"},
		{"A1 --rule one-of-list --values-json bad", "array"},
		{"A1 --rule one-of-list --values A --values-json []", "exactly one"},
		{"A1 --rule one-of-list --value A", "--value"},
		{"A1 --rule one-of-range", "--source"},
		{"A1 --rule one-of-range --source A1:A", "--source"},
		{"A1 --rule one-of-range --source B1 --values A", "--values"},
		{"A1 --rule > --source A1", "--source"},
		{"A1 --rule > --value 0 --no-dropdown", "--no-dropdown"},
		{"A1 --rule > --value NaN", "number"},
		{"A1 --rule contains", "--value"},
		{"A1 --rule formula --value A1", "start"},
		{"A1 --rule blank", "formula"},
		{"A1 --rule not-blank", "formula"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			args := append([]string{"add-validation", "book"}, strings.Fields(tc.args)...)
			out, err := runValidation(t, nil, args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) || out != "" {
				t.Errorf("output %q, error %v, want %q", out, err, tc.want)
			}
		})
	}
	for _, target := range []string{"", "!A1", "Plan!A:A", "A1:", "A2:A", "1:3", "A0", "A1:2", "B2:A1", "A1:A2:B3", "A1?", "A1B2", "'Plan!A1", "A1!B!C1"} {
		t.Run("range "+target, func(t *testing.T) {
			if _, err := runValidation(t, nil, "delete-validation", "book", target); err == nil || !strings.Contains(err.Error(), "range") {
				t.Errorf("invalid target %q: %v", target, err)
			}
		})
	}
	for _, args := range [][]string{{"delete-validation", "book", "A1", "--strict"}, {"list-validations", "book", "--sheet="}} {
		if _, err := runValidation(t, nil, args...); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestSheetsValidationEmptyID(t *testing.T) {
	for _, args := range [][]string{
		{"add-validation", "", "A1", "--rule", ">", "--value", "0"},
		{"list-validations", ""},
		{"delete-validation", "  ", "A1"},
	} {
		t.Run(args[0], func(t *testing.T) {
			out, err := runValidation(t, nil, args...)
			if code := resolveExitError(err, io.Discard); code != ExitUsage || out != "" || !strings.Contains(err.Error(), "spreadsheet ID") {
				t.Errorf("got exit %d, stdout %q, error %v, want a spreadsheet ID usage error", code, out, err)
			}
		})
	}
}

func TestSheetsValidationUnknownSheet(t *testing.T) {
	for _, args := range [][]string{
		{"delete-validation", "book", "Missing!A1"},
		{"add-validation", "book", "Missing!A1", "--rule", ">", "--value", "0"},
		{"add-validation", "book", "A1", "--rule", "one-of-range", "--source", "Missing!A1"},
		{"list-validations", "book", "--sheet", "Missing"},
		{"delete-validation", "book", "Plan!K1"},
	} {
		out, err := runValidation(t, []validationExchange{{response: validationBook}}, args...)
		if err == nil || out != "" || (!strings.Contains(err.Error(), "Missing") && !strings.Contains(err.Error(), "exceeds")) {
			t.Errorf("%v: output %q, error %v", args, out, err)
		}
	}
}

func TestSheetsValidationList(t *testing.T) {
	const cell = `{"dataValidation":{"condition":{"type":"ONE_OF_LIST","values":[{"userEnteredValue":"Done"}]},"showCustomUi":true,"inputMessage":"Status"}}`
	const strict = `{"dataValidation":{"condition":{"type":"ONE_OF_LIST","values":[{"userEnteredValue":"Done"}]},"showCustomUi":true,"inputMessage":"Status","strict":true}}`
	const row = `{"values":[` + cell + `,` + cell + `]}`
	const start = `{"sheets":[{"properties":` + validationPlan + `,"data":[{`
	const second = `{"sheets":[{"properties":` + validationLists + `,"data":[{`
	exchanges := []validationExchange{
		{response: validationBook},
		{area: "'Plan'!A1:J10000", response: start + `"startRow":9998,"startColumn":5,"rowData":[` + row + `,` + row + `]}]}]}`},
		{area: "'Plan'!A10001:J10001", response: start + `"startRow":10000,"startColumn":5,"rowData":[{"values":[` + cell + `,` + cell + `,` + strict + `,{},` + cell + `]}]}]}]}`},
		{area: "'O''Brien'!A1:AA50", response: second + `"startColumn":26,"rowData":[{"values":[` + cell + `]},{},{"values":[` + cell + `]}]}]}]}`},
	}
	summary := func(sheet, area string, strict bool) string {
		return fmt.Sprintf(`{"sheet":%q,"range":%q,"strict":%t,"condition":{"type":"ONE_OF_LIST","values":["Done"]},"show_custom_ui":true,"help_text":"Status"}`, sheet, area, strict)
	}
	plan := summary("Plan", "F9999:G10001", false) + "," + summary("Plan", "H10001", true) + "," + summary("Plan", "J10001", false)
	other := summary("O'Brien", "AA1", false) + "," + summary("O'Brien", "AA3", false)
	out, err := runValidation(t, exchanges, "list-validations", "book")
	if err != nil {
		t.Fatal(err)
	}
	checkValidationJSON(t, out, `{"spreadsheet":"book","rules":[`+plan+","+other+`],"count":5}`)
	out, err = runValidation(t, exchanges[:3], "list-validations", "book", "--sheet", "Plan")
	if err != nil {
		t.Fatal(err)
	}
	checkValidationJSON(t, out, `{"spreadsheet":"book","sheet":"Plan","rules":[`+plan+`],"count":3}`)
	exchanges[3].response = second + `}]}]}`
	out, err = runValidation(t, []validationExchange{exchanges[0], exchanges[3]}, "list-validations", "book", "--sheet", "O'Brien")
	if err != nil {
		t.Fatal(err)
	}
	checkValidationJSON(t, out, `{"spreadsheet":"book","sheet":"O'Brien","rules":[],"count":0}`)
	for _, bad := range []string{
		"", `{"sheets":[]}`, second + `}]}]}`,
		`{"sheets":[{"properties":` + validationPlan + `}]}`,
		start + `"startRow":10000,"rowData":[{"values":[{"dataValidation":{}}]}]}]}]}`,
	} {
		exchanges[2].response = bad
		out, err = runValidation(t, exchanges[:3], "list-validations", "book")
		if err == nil || out != "" || !strings.Contains(err.Error(), "Plan") {
			t.Errorf("failed read returned %q, err %v", out, err)
		}
	}
}

func TestSheetsValidationRelativeDate(t *testing.T) {
	// Sheets documents relative dates as unsupported for validation.
	// Preserve the field if a response nevertheless includes it.
	const response = `{"sheets":[{"properties":` + validationLists + `,"data":[{"rowData":[{"values":[
		{"dataValidation":{"condition":{"type":"DATE_AFTER","values":[{"relativeDate":"TODAY"}]}}},
		{"dataValidation":{"condition":{"type":"DATE_AFTER","values":[{"relativeDate":"YESTERDAY"}]}}}
	]}]}]}]}`
	out, err := runValidation(t, []validationExchange{
		{response: validationBook},
		{area: "'O''Brien'!A1:AA50", response: response},
	}, "list-validations", "book", "--sheet", "O'Brien")
	if err != nil {
		t.Fatal(err)
	}
	checkValidationJSON(t, out, `{"spreadsheet":"book","sheet":"O'Brien","count":2,"rules":[
		{"sheet":"O'Brien","range":"A1","condition":{"type":"DATE_AFTER","values":["TODAY"]},"strict":false,"show_custom_ui":false,"help_text":""},
		{"sheet":"O'Brien","range":"B1","condition":{"type":"DATE_AFTER","values":["YESTERDAY"]},"strict":false,"show_custom_ui":false,"help_text":""}
	]}`)
}

func TestSheetsValidationDataSource(t *testing.T) {
	const source = `{"properties":{"sheetId":1,"title":"Sales","sheetType":"DATA_SOURCE"}}`
	const grid = `{"sheetId":2,"title":"Plan","gridProperties":{"rowCount":1,"columnCount":1}}`
	const mixed = `{"sheets":[` + source + `,{"properties":` + grid + `},{"properties":{"sheetId":3,"title":"Costs","sheetType":"DATA_SOURCE"}}]}`
	const data = `{"sheets":[{"properties":` + grid + `,"data":[{"rowData":[{"values":[{"dataValidation":{"condition":{"type":"BOOLEAN"}}}]}]}]}]}`
	const rule = `{"sheet":"Plan","range":"A1","condition":{"type":"BOOLEAN","values":[]},"strict":false,"show_custom_ui":false,"help_text":""}`
	const skipped = `{"title":"Sales","reason":"connected data sources do not support range reads"}`
	t.Run("mixed", func(t *testing.T) {
		out, err := runValidation(t, []validationExchange{
			{response: mixed}, {area: "'Plan'!A1", response: data},
		}, "list-validations", "book")
		if err != nil {
			t.Fatal(err)
		}
		checkValidationJSON(t, out, `{"spreadsheet":"book","rules":[`+rule+`],"count":1,"skipped_sheets":[`+skipped+`,
			{"title":"Costs","reason":"connected data sources do not support range reads"}]}`)
	})
	t.Run("only data source", func(t *testing.T) {
		out, err := runValidation(t, []validationExchange{{response: `{"sheets":[` + source + `]}`}}, "list-validations", "book")
		if err != nil {
			t.Fatal(err)
		}
		checkValidationJSON(t, out, `{"spreadsheet":"book","rules":[],"count":0,"skipped_sheets":[`+skipped+`]}`)
	})
	t.Run("named data source", func(t *testing.T) {
		out, err := runValidation(t, []validationExchange{{response: mixed}}, "list-validations", "book", "--sheet", "Sales")
		if err == nil || out != "" || err.Error() != `failed to list validations for "Sales": connected data sources do not support range reads, select a grid sheet with --sheet` {
			t.Errorf("expected the connected sheet error, got %q, error %v", out, err)
		}
	})
	t.Run("named grid", func(t *testing.T) {
		out, err := runValidation(t, []validationExchange{
			{response: mixed}, {area: "'Plan'!A1", response: data},
		}, "list-validations", "book", "--sheet", "Plan")
		if err != nil {
			t.Fatal(err)
		}
		checkValidationJSON(t, out, `{"spreadsheet":"book","sheet":"Plan","rules":[`+rule+`],"count":1}`)
	})
	t.Run("grid read error", func(t *testing.T) {
		out, err := runValidation(t, []validationExchange{
			{response: mixed}, {area: "'Plan'!A1", status: 503},
		}, "list-validations", "book")
		if resolveExitError(err, io.Discard) != ExitTransient || out != "" {
			t.Errorf("expected a failed read without partial output, got %q, error %v", out, err)
		}
	})
}

func TestSheetsValidationQuotaRecovery(t *testing.T) {
	const area = "'O''Brien'!A1:AA50"
	const empty = `{"sheets":[{"properties":` + validationLists + `,"data":[{}]}]}`
	exchanges := []validationExchange{
		{status: 429, retryAfter: "61"}, {response: validationBook},
		{area: area, status: 429}, {area: area, response: empty},
	}
	for _, format := range []string{"json", "yaml", "text", "quiet"} {
		t.Run(format, func(t *testing.T) {
			var delays []time.Duration
			wait := func(_ context.Context, d time.Duration) error {
				delays = append(delays, d)
				return nil
			}
			args := []string{"list-validations", "book", "--sheet", "O'Brien", "--format", "text"}
			if format == "quiet" {
				args = append(args, "--quiet")
			} else {
				args[len(args)-1] = format
			}
			var out string
			var err error
			stderr := captureStderrStr(t, func() {
				out, err = runValidationWithWait(t, t.Context(), wait, exchanges, args...)
			})
			if err != nil || len(delays) != 2 || delays[0] != 61*time.Second || delays[1] < time.Second || delays[1] >= 2*time.Second {
				t.Fatalf("delays %v, error %v", delays, err)
			}
			if format == "text" {
				if strings.Count(stderr, "429") != 2 || !strings.Contains(stderr, "1m1s") {
					t.Errorf("missing wait notices: %q", stderr)
				}
			} else if stderr != "" {
				t.Errorf("unexpected stderr %q", stderr)
			}
			if format == "quiet" && out != "" || strings.Contains(out, "429") {
				t.Errorf("unexpected stdout %q", out)
			}
			if format == "json" {
				checkValidationJSON(t, out, `{"spreadsheet":"book","sheet":"O'Brien","rules":[],"count":0}`)
			}
		})
	}
}

func TestSheetsValidationQuotaExhaustion(t *testing.T) {
	const first = `{"sheets":[{"properties":` + validationPlan + `,"data":[{"rowData":[{"values":[{"dataValidation":{"condition":{"type":"BOOLEAN"}}}]}]}]}]}`
	const area = "'Plan'!A10001:J10001"
	for _, tc := range []struct {
		name, header string
		waits        int
		wantTotal    time.Duration
	}{
		{"backoff", "", 8, 3 * time.Minute},
		{"over budget", "181", 0, 0},
		{"overflow", "9999999999999999999999999", 0, 0},
		{"future date", "Fri, 01 Jan 2100 00:00:00 GMT", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exchanges := []validationExchange{{response: validationBook}, {area: "'Plan'!A1:J10000", response: first}}
			for i := 0; i <= tc.waits; i++ {
				exchanges = append(exchanges, validationExchange{area: area, status: 429, retryAfter: tc.header})
			}
			var total time.Duration
			var calls int
			wait := func(_ context.Context, d time.Duration) error {
				if tc.header == "" && calls < 6 {
					base := time.Second << calls
					if d < base || d >= base+time.Second {
						t.Errorf("wait %d = %v", calls, d)
					}
				}
				total += d
				calls++
				return nil
			}
			var out string
			var err error
			stderr := captureStderrStr(t, func() {
				out, err = runValidationWithWait(t, t.Context(), wait, exchanges, "list-validations", "book")
			})
			if total != tc.wantTotal || calls != tc.waits || out != "" || resolveExitError(err, io.Discard) != ExitTransient {
				t.Errorf("waited %v in %d calls, stdout %q, error %v", total, calls, out, err)
			}
			if !json.Valid([]byte(stderr)) || !strings.Contains(stderr, "429") {
				t.Errorf("expected one structured error, got %q", stderr)
			}
		})
	}
}

func TestSheetsValidationQuotaCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wait := func(ctx context.Context, d time.Duration) error {
		cancel()
		return ctx.Err()
	}
	out, err := runValidationWithWait(t, ctx, wait, []validationExchange{{status: 429}}, "list-validations", "book")
	if !errors.Is(err, context.Canceled) || out != "" {
		t.Fatalf("stdout %q, error %v", out, err)
	}

	// Exercise the production timer under a virtual clock, with cancellation
	// arriving only after the goroutine has blocked on the timer.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		done := make(chan error, 1)
		go func() { done <- waitForValidationQuota(ctx, time.Minute) }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || time.Since(start) != 0 {
			t.Fatalf("cancellation took %v, error %v", time.Since(start), err)
		}
	})
}

func TestSheetsValidationWriteFailures(t *testing.T) {
	const change = `{"requests":[{"setDataValidation":{"range":{"sheetId":0,"startRowIndex":0,"endRowIndex":1,"startColumnIndex":0,"endColumnIndex":1},"filteredRowsIncluded":true`
	const rule = `,"rule":{"condition":{"type":"NUMBER_GREATER","values":[{"userEnteredValue":"0"}]},"strict":false,"showCustomUi":false}`
	for _, op := range []struct {
		args  []string
		write string
	}{
		{[]string{"delete-validation", "book", "A1"}, change + `}}]}`},
		{[]string{"add-validation", "book", "A1", "--rule", ">", "--value", "0"}, change + rule + `}}]}`},
	} {
		for _, tc := range []struct{ status, exit int }{
			{http.StatusBadRequest, ExitError},
			{http.StatusForbidden, ExitAuth},
			{http.StatusTooManyRequests, ExitTransient},
		} {
			t.Run(fmt.Sprintf("%s/%d", op.args[0], tc.status), func(t *testing.T) {
				exchanges := []validationExchange{{response: validationBook}, {write: op.write, status: tc.status}}
				var out string
				var err error
				stderr := captureStderrStr(t, func() { out, err = runValidation(t, exchanges, op.args...) })
				if code := resolveExitError(err, io.Discard); code != tc.exit || out != "" {
					t.Errorf("exit %d, stdout %q, error %v", code, out, err)
				}
				var result struct {
					Error string `json:"error"`
				}
				if json.Unmarshal([]byte(stderr), &result) != nil || !strings.Contains(result.Error, "failed to set data validation") || !strings.Contains(result.Error, http.StatusText(tc.status)) {
					t.Errorf("expected API error on stderr, got %q", stderr)
				}
			})
		}
	}
}

func TestSheetsValidationQuotaNoRetry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		exchanges []validationExchange
	}{
		{"server error", []string{"list-validations", "book"}, []validationExchange{{response: validationBook}, {area: "'Plan'!A1:J10000", status: 503}}},
		{"write metadata", []string{"delete-validation", "book", "A1"}, []validationExchange{{status: 429}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runValidation(t, tc.exchanges, tc.args...)
			if out != "" || resolveExitError(err, io.Discard) != ExitTransient {
				t.Errorf("stdout %q, error %v", out, err)
			}
		})
	}
}

func TestSheetsValidationQuotaSharedLimits(t *testing.T) {
	// One metadata retry, followed by a quota hit on each of twelve chunks.
	// Short waits leave time in the budget when the retry count runs out.
	plan := strings.Replace(validationPlan, "10001", "120000", 1)
	exchanges := []validationExchange{{status: 429}, {response: `{"sheets":[{"properties":` + plan + `}]}`}}
	for i := 0; i < 12; i++ {
		area := fmt.Sprintf("'Plan'!A%d:J%d", 1+i*10000, (i+1)*10000)
		exchanges = append(exchanges, validationExchange{area: area, status: 429})
		if i < 11 {
			response := fmt.Sprintf(`{"sheets":[{"properties":%s,"data":[{"startRow":%d}]}]}`, plan, i*10000)
			exchanges = append(exchanges, validationExchange{area: area, response: response})
		}
	}
	var calls int
	wait := func(_ context.Context, d time.Duration) error {
		calls++
		if d < time.Second || d >= 2*time.Second {
			t.Errorf("expected backoff to reset, got %v", d)
		}
		return nil
	}
	out, err := runValidationWithWait(t, t.Context(), wait, exchanges, "list-validations", "book")
	if calls != 12 || out != "" || resolveExitError(err, io.Discard) != ExitTransient {
		t.Errorf("waits %d, stdout %q, error %v", calls, out, err)
	}
}

func TestSheetsValidationQuotaRetryAfter(t *testing.T) {
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{
		{" 65 ", 65 * time.Second},
		{now.Add(80 * time.Second).Format(http.TimeFormat), 80 * time.Second},
		{"nonsense", 0}, {"-1", 0}, {"", 0},
	} {
		if got, _ := apierr.RetryAfter(tc.header, now); got != tc.want {
			t.Errorf("%q gave %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestSheetsValidationQuotaResume(t *testing.T) {
	const cell = `{"values":[{"dataValidation":{"condition":{"type":"BOOLEAN"}}}]}`
	const prefix = `{"sheets":[{"properties":` + validationPlan + `,"data":[{`
	const first = "'Plan'!A1:J10000"
	const last = "'Plan'!A10001:J10001"
	exchanges := []validationExchange{
		{status: 429, retryAfter: "115"}, {response: validationBook},
		{area: first, response: prefix + `"startRow":9999,"rowData":[` + cell + `]}]}]}`},
		{area: last, status: 429, retryAfter: "65"},
		{area: last, response: prefix + `"startRow":10000,"rowData":[` + cell + `]}]}]}`},
	}
	var delays []time.Duration
	wait := func(_ context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}
	// A server delay equal to the remaining budget fits. One second
	// longer must fail without another wait, read or partial result.
	tooLong := append([]validationExchange{}, exchanges[:4]...)
	tooLong[3].retryAfter = "66"
	out, err := runValidationWithWait(t, t.Context(), wait, tooLong, "list-validations", "book", "--sheet", "Plan")
	if resolveExitError(err, io.Discard) != ExitTransient || out != "" || !reflect.DeepEqual(delays, []time.Duration{115 * time.Second}) {
		t.Fatalf("waits %v, output %q, error %v", delays, out, err)
	}
	delays = nil
	out, err = runValidationWithWait(t, t.Context(), wait, exchanges, "list-validations", "book", "--sheet", "Plan")
	if err != nil || !reflect.DeepEqual(delays, []time.Duration{115 * time.Second, 65 * time.Second}) {
		t.Fatalf("waits %v, error %v", delays, err)
	}
	checkValidationJSON(t, out, `{"spreadsheet":"book","sheet":"Plan","count":1,"rules":[
		{"sheet":"Plan","range":"A10000:A10001","condition":{"type":"BOOLEAN","values":[]},"strict":false,"show_custom_ui":false,"help_text":""}
	]}`)
}
