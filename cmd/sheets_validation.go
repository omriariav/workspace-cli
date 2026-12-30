package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/sheets/v4"
)

type validationWait func(context.Context, time.Duration) error

func waitForValidationQuota(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Share both limits across metadata, sheets and chunks. Reset only the
// exponential delay when a read succeeds.
const (
	maxValidationRetries = 12
	maxValidationWait    = 3 * time.Minute
)

type validationReads struct {
	wait     validationWait
	progress io.Writer
	retries  int
	waited   time.Duration
}

func newValidationReads(wait validationWait) *validationReads {
	reads := &validationReads{wait: wait}
	// Keep redirected JSON/YAML stderr parseable as one error document.
	if !quiet && (GetFormat() == "text" || term.IsTerminal(int(os.Stderr.Fd()))) {
		reads.progress = os.Stderr
	}
	return reads
}

func validationRetryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	// An overflowing delay still exceeds the budget. Never wrap it to a
	// shorter duration or round it down to the available wait.
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		if seconds > math.MaxInt64/uint64(time.Second) {
			return math.MaxInt64
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(header); err == nil {
		return when.Sub(now)
	}
	return 0
}

func (r *validationReads) get(ctx context.Context, call *sheets.SpreadsheetsGetCall) (*sheets.Spreadsheet, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		book, err := call.Context(ctx).Do()
		var apiErr *googleapi.Error
		if !errors.As(err, &apiErr) || apiErr.Code != http.StatusTooManyRequests {
			return book, err
		}
		if r.retries >= maxValidationRetries || r.waited >= maxValidationWait {
			return nil, err
		}
		// Only local backoff can be shortened. Retry-After is a minimum.
		remaining := maxValidationWait - r.waited
		after := validationRetryAfter(apiErr.Header.Get("Retry-After"), time.Now())
		if after > remaining {
			return nil, err
		}
		backoff := min((time.Second<<attempt)+rand.N(time.Second), 64*time.Second, remaining)
		delay := max(backoff, after)
		if r.progress != nil {
			fmt.Fprintf(r.progress, "Sheets read quota reached (HTTP 429). Waiting %s before retrying.\n", delay.Round(time.Millisecond))
		}
		r.retries++
		r.waited += delay
		if err := r.wait(ctx, delay); err != nil {
			return nil, err
		}
	}
}

type validationService func(context.Context) (*sheets.Service, error)

type validationRange struct {
	sheet string
	grid  *sheets.GridRange
}

// Validate the whole reference before using parseCellRange. Its permissive
// parser ignores punctuation, which could otherwise target the wrong cells.
var validationCells = regexp.MustCompile(`^\$?[A-Za-z]{1,3}\$?[1-9][0-9]{0,7}(:\$?[A-Za-z]{1,3}\$?[1-9][0-9]{0,7})?$`)

func parseValidationRange(input string) (validationRange, error) {
	var r validationRange
	cells := input
	if i := strings.LastIndexByte(input, '!'); i >= 0 {
		name := input[:i]
		cells = input[i+1:]
		if len(name) >= 2 && name[0] == '\'' && name[len(name)-1] == '\'' {
			name = name[1 : len(name)-1]
			if strings.Contains(strings.ReplaceAll(name, "''", ""), "'") {
				return r, fmt.Errorf("double apostrophes inside a quoted sheet name")
			}
			name = strings.ReplaceAll(name, "''", "'")
		} else if strings.ContainsAny(name, "!'") {
			return r, fmt.Errorf("quote the sheet name and double any apostrophes")
		}
		if strings.TrimSpace(name) == "" {
			return r, fmt.Errorf("specify a sheet name before the ! separator")
		}
		r.sheet = name
	}
	if !validationCells.MatchString(cells) {
		return r, fmt.Errorf("use a cell or bounded A1 range such as F2:F103")
	}
	if !strings.Contains(cells, ":") {
		cells += ":" + cells
	}
	left, top, right, bottom, err := parseCellRange(cells)
	if err != nil || right <= left || bottom <= top || bottom > 10000000 {
		return r, fmt.Errorf("use a valid top-left to bottom-right range such as F2:F103")
	}
	r.grid = &sheets.GridRange{
		StartRowIndex: top, EndRowIndex: bottom,
		StartColumnIndex: left, EndColumnIndex: right,
		ForceSendFields: []string{"SheetId", "StartColumnIndex", "StartRowIndex"},
	}
	return r, nil
}

func quoteValidationSheet(name string) string {
	return "'" + strings.ReplaceAll(name, "'", "''") + "'"
}

// Column indices are zero-based, rows in A1 notation start at one.
func validationCell(col, row int64, absolute bool) string {
	letters := ""
	for n := col + 1; n > 0; n = (n - 1) / 26 {
		letters = string(rune('A'+(n-1)%26)) + letters
	}
	if absolute {
		letters = "$" + letters + "$"
	}
	return letters + strconv.FormatInt(row+1, 10)
}

func validationA1(g *sheets.GridRange, absolute bool) string {
	first := validationCell(g.StartColumnIndex, g.StartRowIndex, absolute)
	last := validationCell(g.EndColumnIndex-1, g.EndRowIndex-1, absolute)
	if first == last {
		return first
	}
	return first + ":" + last
}

func validationListValues(cmd *cobra.Command) ([]string, error) {
	f := cmd.Flags()
	if f.Changed("values") == f.Changed("values-json") {
		return nil, fmt.Errorf("one-of-list requires exactly one of --values or --values-json")
	}
	var values []string
	if f.Changed("values-json") {
		raw, _ := f.GetString("values-json")
		if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) == 0 {
			return nil, fmt.Errorf("--values-json must be a non-empty JSON array of strings")
		}
	} else {
		raw, _ := f.GetString("values")
		values = strings.Split(raw, ",")
		for i, v := range values {
			values[i] = strings.TrimSpace(v)
		}
	}
	for i, v := range values {
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, fmt.Errorf("list entry %d is empty, supply a non-empty value", i+1)
		}
		if strings.HasPrefix(s, "=") || strings.HasPrefix(s, "+") {
			return nil, fmt.Errorf("list entry %d starts with a formula marker, use literal values or --rule one-of-range", i+1)
		}
	}
	return values, nil
}

var validationDecimal = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// A leading + can also introduce a formula. Keep single numeric tokens
// (including Go literals like +0x1p+4) on the decimal validation path,
// while leaving expressions such as +A1 and +1+2 to Sheets.
var validationPlusNumber = regexp.MustCompile(`(?i)^\+\s*(?:nan|inf(?:inity)?|[0-9.](?:[ep][+-]|[\w.,%\s])*)$`)

func validationRule(cmd *cobra.Command) (*sheets.DataValidationRule, *validationRange, error) {
	f := cmd.Flags()
	name, _ := f.GetString("rule")
	list := name == "one-of-list" || name == "one-of-range"
	switch {
	case name != "one-of-list" && (f.Changed("values") || f.Changed("values-json")):
		return nil, nil, fmt.Errorf("--values and --values-json require --rule one-of-list")
	case name != "one-of-range" && f.Changed("source"):
		return nil, nil, fmt.Errorf("--source requires --rule one-of-range")
	case list && f.Changed("value"):
		return nil, nil, fmt.Errorf("remove --value for %s", name)
	case !list && f.Changed("no-dropdown"):
		return nil, nil, fmt.Errorf("--no-dropdown requires one-of-list or one-of-range")
	}
	rule := &sheets.DataValidationRule{Condition: &sheets.BooleanCondition{}, ForceSendFields: []string{"Strict", "ShowCustomUi"}}
	rule.Strict, _ = f.GetBool("strict")
	rule.InputMessage, _ = f.GetString("help-text")
	hide, _ := f.GetBool("no-dropdown")
	rule.ShowCustomUi = list && !hide
	condition := rule.Condition
	switch name {
	case "one-of-list":
		values, err := validationListValues(cmd)
		if err != nil {
			return nil, nil, err
		}
		condition.Type = "ONE_OF_LIST"
		for _, v := range values {
			condition.Values = append(condition.Values, &sheets.ConditionValue{UserEnteredValue: v})
		}
	case "one-of-range":
		s, _ := f.GetString("source")
		source, err := parseValidationRange(strings.TrimPrefix(s, "="))
		if err != nil {
			return nil, nil, fmt.Errorf("one-of-range requires --source: %w", err)
		}
		condition.Type = "ONE_OF_RANGE"
		return rule, &source, nil
	case "blank", "not-blank":
		return nil, nil, fmt.Errorf("use --rule formula with --value because Sheets does not support --rule %s for validation", name)
	default:
		kind, err := mapConditionType(name)
		if err != nil {
			return nil, nil, fmt.Errorf("choose --rule one-of-list, one-of-range, >, <, =, !=, contains, not-contains or formula")
		}
		value, _ := f.GetString("value")
		s := strings.TrimSpace(value)
		if s == "" {
			return nil, nil, fmt.Errorf("--rule %s requires a non-empty --value", name)
		}
		formula := value[0] == '=' || value[0] == '+'
		if name == "formula" && !formula {
			return nil, nil, fmt.Errorf("start the formula in --value with = or +")
		}
		numeric := strings.HasPrefix(kind, "NUMBER_")
		// Text rules can search for literal markers such as "++".
		if formula && (name == "formula" || numeric) {
			body := strings.TrimLeftFunc(value, func(r rune) bool {
				return r == '=' || r == '+' || unicode.IsSpace(r)
			})
			if body == "" {
				return nil, nil, fmt.Errorf("provide an expression after = or + in --value")
			}
		}
		if numeric && (!formula || validationPlusNumber.MatchString(s)) {
			// ParseFloat catches overflow but also accepts non-decimal syntax.
			if _, err := strconv.ParseFloat(value, 64); err != nil || !validationDecimal.MatchString(value) {
				return nil, nil, fmt.Errorf("--rule %s requires a decimal number (such as -5, .5 or 1e3) or a formula in --value", name)
			}
		}
		condition.Type = kind
		condition.Values = []*sheets.ConditionValue{{UserEnteredValue: value}}
	}
	return rule, nil, nil
}

func validationMetadata(svc *sheets.Service, id string) *sheets.SpreadsheetsGetCall {
	return svc.Spreadsheets.Get(id).Fields("sheets(properties(sheetId,title,sheetType,gridProperties(rowCount,columnCount)))")
}

func validationSheets(book *sheets.Spreadsheet, err error) ([]*sheets.SheetProperties, error) {
	if err != nil {
		return nil, fmt.Errorf("failed to get sheets: %w", err)
	}
	if len(book.Sheets) == 0 {
		return nil, fmt.Errorf("spreadsheet has no sheets")
	}
	var tabs []*sheets.SheetProperties
	for _, tab := range book.Sheets {
		if tab == nil || tab.Properties == nil || tab.Properties.Title == "" {
			return nil, fmt.Errorf("incomplete sheet metadata")
		}
		tabs = append(tabs, tab.Properties)
	}
	return tabs, nil
}

func (r *validationRange) resolve(tabs []*sheets.SheetProperties) error {
	for _, tab := range tabs {
		if r.sheet != "" && tab.Title != r.sheet {
			continue
		}
		if tab.SheetType == "OBJECT" {
			return fmt.Errorf("sheet %q has no grid", tab.Title)
		}
		size := tab.GridProperties
		if size == nil {
			return fmt.Errorf("missing grid size for sheet %q", tab.Title)
		}
		if r.grid.EndColumnIndex > size.ColumnCount || r.grid.EndRowIndex > size.RowCount {
			return fmt.Errorf("range %s exceeds the grid on sheet %q", validationA1(r.grid, false), tab.Title)
		}
		r.grid.SheetId = tab.SheetId
		r.sheet = tab.Title
		return nil
	}
	return fmt.Errorf("sheet %q not found", r.sheet)
}

func (service validationService) setValidation(cmd *cobra.Command, args []string, rule *sheets.DataValidationRule, source *validationRange) error {
	target, err := parseValidationRange(args[1])
	if err != nil {
		return usageErrorf("invalid range: %v", err)
	}
	ctx := cmd.Context()
	p := GetPrinter()
	svc, err := service(ctx)
	if err != nil {
		return p.PrintError(err)
	}
	tabs, err := validationSheets(validationMetadata(svc, args[0]).Context(ctx).Do())
	if err != nil {
		return p.PrintError(err)
	}
	if err := target.resolve(tabs); err != nil {
		return p.PrintError(err)
	}
	if source != nil {
		if source.sheet == "" {
			source.sheet = target.sheet
		}
		if err := source.resolve(tabs); err != nil {
			return p.PrintError(fmt.Errorf("--source: %w", err))
		}
		// Lock both coordinates so every cell uses the same dropdown.
		ref := "=" + quoteValidationSheet(source.sheet) + "!" + validationA1(source.grid, true)
		rule.Condition.Values = []*sheets.ConditionValue{{UserEnteredValue: ref}}
	}
	// Omitting rule clears only validation, including on filtered rows.
	change := &sheets.SetDataValidationRequest{Range: target.grid, Rule: rule, FilteredRowsIncluded: true}
	_, err = svc.Spreadsheets.BatchUpdate(args[0], &sheets.BatchUpdateSpreadsheetRequest{
		Requests: []*sheets.Request{{SetDataValidation: change}},
	}).Context(ctx).Do()
	if err != nil {
		return p.PrintError(fmt.Errorf("failed to set data validation: %w", err))
	}
	out := map[string]any{"status": "deleted", "spreadsheet": args[0], "range": args[1]}
	if rule != nil {
		out["status"] = "added"
		out["condition_type"] = rule.Condition.Type
	}
	return p.Print(out)
}

// Keep one rectangle per contiguous run of equal rules, extending it
// vertically only while its column span stays the same. Holes stay holes.
type validationRectangle struct {
	grid sheets.GridRange
	rule *sheets.DataValidationRule
}

func (r *validationRectangle) summary(title string) map[string]any {
	condition := r.rule.Condition
	values := make([]string, 0, len(condition.Values))
	for _, v := range condition.Values {
		value := v.UserEnteredValue
		if value == "" {
			value = v.RelativeDate
		}
		values = append(values, value)
	}
	return map[string]any{
		"sheet": title, "range": validationA1(&r.grid, false),
		"condition":      map[string]any{"type": condition.Type, "values": values},
		"strict":         r.rule.Strict,
		"show_custom_ui": r.rule.ShowCustomUi,
		"help_text":      r.rule.InputMessage,
	}
}

func cellValidation(cell *sheets.CellData) *sheets.DataValidationRule {
	if cell == nil {
		return nil
	}
	return cell.DataValidation
}

type validationScan struct {
	rectangles []*validationRectangle
	active     map[int64]*validationRectangle
}

func (scan *validationScan) addRow(row *sheets.RowData, y, startColumn int64) error {
	for i := 0; i < len(row.Values); {
		rule := cellValidation(row.Values[i])
		if rule == nil {
			i++
			continue
		}
		if rule.Condition == nil || rule.Condition.Type == "" {
			return fmt.Errorf("incomplete validation")
		}
		for _, v := range rule.Condition.Values {
			if v == nil {
				return fmt.Errorf("missing condition value")
			}
		}
		left := startColumn + int64(i)
		i++
		for i < len(row.Values) && reflect.DeepEqual(rule, cellValidation(row.Values[i])) {
			i++
		}
		right := startColumn + int64(i)
		prev := scan.active[left]
		if prev != nil && prev.grid.EndRowIndex == y && prev.grid.EndColumnIndex == right && reflect.DeepEqual(prev.rule, rule) {
			prev.grid.EndRowIndex++
			continue
		}
		rect := &validationRectangle{rule: rule, grid: sheets.GridRange{
			StartRowIndex: y, EndRowIndex: y + 1, StartColumnIndex: left, EndColumnIndex: right,
		}}
		scan.rectangles = append(scan.rectangles, rect)
		scan.active[left] = rect
	}
	return nil
}

// Chunking limits the cells per response. The scan retains all distinct
// rectangles until the listing succeeds, so result memory grows with them.
func (r *validationReads) sheetValidations(ctx context.Context, svc *sheets.Service, id string, tab *sheets.SheetProperties) ([]map[string]any, error) {
	if tab.SheetType == "DATA_SOURCE" {
		return nil, fmt.Errorf("connected data sources do not support range reads, select a grid sheet with --sheet")
	}
	size := tab.GridProperties
	if size == nil || size.ColumnCount < 1 || size.RowCount < 1 {
		return nil, fmt.Errorf("missing grid size")
	}
	rowsPerRead := max(int64(1), 100000/size.ColumnCount)
	scan := validationScan{active: make(map[int64]*validationRectangle)}
	for start := int64(0); start < size.RowCount; start += rowsPerRead {
		end := min(start+rowsPerRead, size.RowCount)
		area := quoteValidationSheet(tab.Title) + "!" + validationA1(&sheets.GridRange{
			StartRowIndex: start, EndRowIndex: end, EndColumnIndex: size.ColumnCount,
		}, false)
		call := svc.Spreadsheets.Get(id).Ranges(area).
			Fields("sheets(properties(sheetId,title,gridProperties(rowCount,columnCount)),data(startRow,startColumn,rowData(values(dataValidation))))")
		book, err := r.get(ctx, call)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", area, err)
		}
		if len(book.Sheets) != 1 || book.Sheets[0] == nil {
			return nil, fmt.Errorf("incomplete response for %s", area)
		}
		sheet := book.Sheets[0]
		if sheet.Properties == nil || sheet.Properties.SheetId != tab.SheetId || sheet.Properties.Title != tab.Title ||
			!reflect.DeepEqual(sheet.Properties.GridProperties, size) {
			return nil, fmt.Errorf("sheet changed while reading %s, retry", area)
		}
		// One requested range produces one GridData block. An empty
		// block is valid, but a missing block cannot prove an empty range.
		if len(sheet.Data) != 1 {
			return nil, fmt.Errorf("incomplete grid response for %s", area)
		}
		block := sheet.Data[0]
		if block == nil || block.StartRow < start || block.StartRow > end-int64(len(block.RowData)) || block.StartColumn < 0 || block.StartColumn >= size.ColumnCount {
			return nil, fmt.Errorf("invalid grid data for %s", area)
		}
		for offset, row := range block.RowData {
			if row == nil {
				continue
			}
			y := block.StartRow + int64(offset)
			if block.StartColumn+int64(len(row.Values)) > size.ColumnCount {
				return nil, fmt.Errorf("invalid row width for %s", area)
			}
			if err := scan.addRow(row, y, block.StartColumn); err != nil {
				return nil, fmt.Errorf("reading %s: %w", area, err)
			}
		}
	}
	out := make([]map[string]any, 0, len(scan.rectangles))
	for _, rect := range scan.rectangles {
		out = append(out, rect.summary(tab.Title))
	}
	return out, nil
}
