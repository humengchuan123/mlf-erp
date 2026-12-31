//go:build integration

package api_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

// ---------- Stage 4F helpers ----------

func stage4FDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Fatal("DATABASE_URL is required for Stage 4F database assertions")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect DATABASE_URL: %v", err)
	}
	if err := db.Ping(ctx); err != nil {
		db.Close()
		t.Fatalf("ping DATABASE_URL: %v", err)
	}
	var databaseName string
	if err := db.QueryRow(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil {
		db.Close()
		t.Fatalf("read current_database from DATABASE_URL: %v", err)
	}
	if !strings.HasSuffix(databaseName, "_test") && !strings.HasSuffix(databaseName, "_clean") {
		db.Close()
		t.Fatalf("refusing to run Stage 4F integration tests against database %q: DATABASE_URL must point to a dedicated database ending in _test or _clean (for example mlf_erp_stage4f_test or mlf_erp_stage4f_clean)", databaseName)
	}
	t.Cleanup(db.Close)
	return db
}

func stage4FQueryString(t *testing.T, db *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var value string
	if err := db.QueryRow(ctx, query, args...).Scan(&value); err != nil {
		t.Fatalf("stage4f query string failed: %v\nquery: %s", err, query)
	}
	return value
}

func stage4FQueryInt(t *testing.T, db *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var value int
	if err := db.QueryRow(ctx, query, args...).Scan(&value); err != nil {
		t.Fatalf("stage4f query int failed: %v\nquery: %s", err, query)
	}
	return value
}

func stage4FStringValues(values []any) []string {
	result := make([]string, len(values))
	for i, value := range values {
		switch v := value.(type) {
		case nil:
			result[i] = ""
		case string:
			result[i] = v
		case []byte:
			result[i] = string(v)
		case int16:
			result[i] = strconv.Itoa(int(v))
		case int32:
			result[i] = strconv.FormatInt(int64(v), 10)
		case int64:
			result[i] = strconv.FormatInt(v, 10)
		case bool:
			result[i] = strconv.FormatBool(v)
		default:
			result[i] = fmt.Sprint(v)
		}
	}
	return result
}

func stage4FQueryRow(t *testing.T, db *pgxpool.Pool, query string, args ...any) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		t.Fatalf("stage4f query row failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			t.Fatalf("stage4f query row failed: %v\nquery: %s", err, query)
		}
		t.Fatalf("stage4f query row returned no rows\nquery: %s", query)
	}
	values, err := rows.Values()
	if err != nil {
		t.Fatalf("stage4f scan query row: %v\nquery: %s", err, query)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("stage4f iterate query row: %v", err)
	}
	return stage4FStringValues(values)
}

func stage4FQueryRows(t *testing.T, db *pgxpool.Pool, query string, args ...any) [][]string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		t.Fatalf("stage4f query rows failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	result := make([][]string, 0)
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			t.Fatalf("stage4f scan query rows: %v\nquery: %s", err, query)
		}
		result = append(result, stage4FStringValues(values))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("stage4f iterate query rows: %v", err)
	}
	return result
}

func stage4FQueryColumn(t *testing.T, db *pgxpool.Pool, query string, args ...any) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		t.Fatalf("stage4f query column failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	result := make([]string, 0)
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			t.Fatalf("stage4f scan query column: %v", err)
		}
		if len(values) == 0 || values[0] == nil {
			result = append(result, "")
			continue
		}
		switch v := values[0].(type) {
		case string:
			result = append(result, v)
		case []byte:
			result = append(result, string(v))
		default:
			result = append(result, fmt.Sprint(v))
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("stage4f iterate query column: %v", err)
	}
	return result
}

func stage4FExec(t *testing.T, db *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := db.Exec(ctx, query, args...); err != nil {
		t.Fatalf("stage4f exec failed: %v\nquery: %s", err, query)
	}
}

func stage4FParseDecimalString(t *testing.T, raw, label string) decimal.Decimal {
	t.Helper()
	value, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		t.Fatalf("%s = %q is not a decimal: %v", label, raw, err)
	}
	return value
}

func stage4FDecimalValue(t *testing.T, value any, label string) decimal.Decimal {
	t.Helper()
	switch v := value.(type) {
	case string:
		return stage4FParseDecimalString(t, v, label)
	case float64:
		return decimal.NewFromFloat(v)
	case int:
		return decimal.NewFromInt(int64(v))
	case int32:
		return decimal.NewFromInt(int64(v))
	case int64:
		return decimal.NewFromInt(v)
	case json.Number:
		return stage4FParseDecimalString(t, v.String(), label)
	default:
		return stage4FParseDecimalString(t, fmt.Sprint(value), label)
	}
}

func stage4FDecimal(t *testing.T, m map[string]any, key string) decimal.Decimal {
	t.Helper()
	value, ok := m[key]
	if !ok {
		t.Fatalf("field %s missing in %v", key, m)
	}
	return stage4FDecimalValue(t, value, "field "+key)
}

func stage4FRequireDecimalEqual(t *testing.T, label string, got, want decimal.Decimal) {
	t.Helper()
	if !got.Equal(want) {
		t.Fatalf("%s = %s, want %s", label, got.String(), want.String())
	}
}

func stage4FAtoi(t *testing.T, raw, label string) int {
	t.Helper()
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		t.Fatalf("%s = %q is not an integer: %v", label, raw, err)
	}
	return value
}

func stage4FParams(kv ...string) url.Values {
	values := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		values.Set(kv[i], kv[i+1])
	}
	return values
}

func stage4FParamsFromMap(params map[string]string) url.Values {
	values := url.Values{}
	for key, value := range params {
		if value != "" {
			values.Set(key, value)
		}
	}
	return values
}

func stage4FMustData(t *testing.T, c *client, key string, params url.Values) map[string]any {
	t.Helper()
	path := "/reports/" + key + "/data"
	if encoded := params.Encode(); encoded != "" {
		path += "?" + encoded
	}
	data, _ := stage4EMustDo(t, c, http.MethodGet, path, nil, http.StatusOK)
	if got := text(data, "report_key"); got != key {
		t.Fatalf("GET %s report_key = %q, want %q", path, got, key)
	}
	return data
}

func stage4FTotals(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	totals, ok := data["totals"].(map[string]any)
	if !ok {
		t.Fatalf("data.totals = %v, want object", data["totals"])
	}
	return totals
}

func stage4FFetchAll(t *testing.T, c *client, key string, params url.Values) ([]map[string]any, map[string]any) {
	t.Helper()
	items := make([]map[string]any, 0)
	var last map[string]any
	expectedTotal := -1
	firstTotals := ""
	for page := 1; ; page++ {
		query := url.Values{}
		for k, values := range params {
			for _, value := range values {
				query.Add(k, value)
			}
		}
		query.Set("page", strconv.Itoa(page))
		query.Set("page_size", "200")
		data := stage4FMustData(t, c, key, query)
		total := stage4BInt(t, data, "total")
		if expectedTotal < 0 {
			expectedTotal = total
		} else if total != expectedTotal {
			t.Fatalf("%s page %d total = %d, want %d", key, page, total, expectedTotal)
		}
		if got := stage4BInt(t, data, "page"); got != page {
			t.Fatalf("%s page echo = %d, want %d", key, got, page)
		}
		if got := stage4BInt(t, data, "page_size"); got != 200 {
			t.Fatalf("%s page_size echo = %d, want 200", key, got)
		}
		encodedTotals, err := json.Marshal(data["totals"])
		if err != nil {
			t.Fatalf("%s marshal totals: %v", key, err)
		}
		if page == 1 {
			firstTotals = string(encodedTotals)
		} else if string(encodedTotals) != firstTotals {
			t.Fatalf("%s totals changed on page %d: %s, want %s", key, page, string(encodedTotals), firstTotals)
		}
		pageItems := stage4EArrayField(t, data, "items")
		items = append(items, pageItems...)
		last = data
		if len(pageItems) < 200 {
			break
		}
		if page >= 1000 {
			t.Fatalf("%s pagination did not terminate", key)
		}
	}
	if len(items) != expectedTotal {
		t.Fatalf("%s fetch-all items = %d, total = %d", key, len(items), expectedTotal)
	}
	return items, last
}

func stage4FDownload(t *testing.T, c *client, path string) ([]byte, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, c.baseURL+apiPrefix+path, nil)
	if err != nil {
		t.Fatalf("build download request %s: %v", path, err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s body: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d, body = %s", path, resp.StatusCode, string(body))
	}
	return body, resp.Header
}

func stage4FParseCSV(t *testing.T, body []byte) [][]string {
	t.Helper()
	if !bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("CSV export missing UTF-8 BOM")
	}
	reader := csv.NewReader(bytes.NewReader(body[3:]))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("parse CSV export: %v", err)
	}
	return records
}

type stage4FXLSXCell struct {
	Type string `xml:"t,attr"`
	Text string `xml:"is>t"`
}

type stage4FXLSXRow struct {
	Cells []stage4FXLSXCell `xml:"c"`
}

type stage4FXLSXWorksheet struct {
	Rows []stage4FXLSXRow `xml:"sheetData>row"`
}

type stage4FXLSXWorkbook struct {
	Sheets []struct {
		Name string `xml:"name,attr"`
	} `xml:"sheets>sheet"`
}

func stage4FParseXLSX(t *testing.T, body []byte) [][]string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("open XLSX zip: %v", err)
	}
	members := make(map[string]*zip.File, len(archive.File))
	for _, file := range archive.File {
		members[file.Name] = file
	}
	for _, name := range []string{
		"[Content_Types].xml",
		"_rels/.rels",
		"xl/workbook.xml",
		"xl/_rels/workbook.xml.rels",
		"xl/worksheets/sheet1.xml",
	} {
		if members[name] == nil {
			t.Fatalf("XLSX missing required zip member %s", name)
		}
	}
	readMember := func(name string) []byte {
		reader, err := members[name].Open()
		if err != nil {
			t.Fatalf("open xlsx member %s: %v", name, err)
		}
		raw, readErr := io.ReadAll(reader)
		reader.Close()
		if readErr != nil {
			t.Fatalf("read xlsx member %s: %v", name, readErr)
		}
		return raw
	}
	var workbook stage4FXLSXWorkbook
	if err := xml.Unmarshal(readMember("xl/workbook.xml"), &workbook); err != nil {
		t.Fatalf("parse XLSX workbook XML: %v", err)
	}
	hasDataSheet := false
	for _, sheet := range workbook.Sheets {
		if sheet.Name == "数据" {
			hasDataSheet = true
			break
		}
	}
	if !hasDataSheet {
		t.Fatalf("XLSX workbook.xml does not declare sheet name 数据: %+v", workbook.Sheets)
	}
	sheet := readMember("xl/worksheets/sheet1.xml")
	var worksheet stage4FXLSXWorksheet
	if err := xml.Unmarshal(sheet, &worksheet); err != nil {
		t.Fatalf("parse XLSX sheet XML: %v", err)
	}
	rows := make([][]string, 0, len(worksheet.Rows))
	for _, row := range worksheet.Rows {
		cells := make([]string, 0, len(row.Cells))
		for _, cell := range row.Cells {
			if cell.Type != "inlineStr" {
				t.Fatalf("XLSX cell type = %q, want inlineStr", cell.Type)
			}
			cells = append(cells, cell.Text)
		}
		rows = append(rows, cells)
	}
	return rows
}

func stage4FCell(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		if value == math.Trunc(value) {
			return strconv.FormatInt(int64(value), 10)
		}
		return strconv.FormatFloat(value, 'f', -1, 64)
	case int:
		return strconv.Itoa(value)
	case int32:
		return strconv.FormatInt(int64(value), 10)
	case int64:
		return strconv.FormatInt(value, 10)
	case bool:
		return strconv.FormatBool(value)
	default:
		return fmt.Sprint(value)
	}
}

func stage4FDrilldown(t *testing.T, row map[string]any) (string, map[string]string) {
	t.Helper()
	raw, ok := row["drilldown"]
	if !ok {
		t.Fatalf("row missing drilldown: %v", row)
	}
	mapped, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("row drilldown = %v, want object", raw)
	}
	key := text(mapped, "report_key")
	if key == "" {
		t.Fatalf("drilldown report_key empty: %v", mapped)
	}
	paramsRaw, ok := mapped["params"].(map[string]any)
	if !ok {
		t.Fatalf("drilldown params = %v, want object", mapped["params"])
	}
	params := make(map[string]string, len(paramsRaw))
	for k, value := range paramsRaw {
		params[k] = stage4FCell(value)
	}
	return key, params
}

func stage4FMatchSubject(subjectType, subjectID string, roleSet, userSet, orgSet map[string]bool) bool {
	switch subjectType {
	case "role":
		return roleSet[subjectID]
	case "user":
		return userSet[subjectID]
	case "org":
		return orgSet[subjectID]
	default:
		return false
	}
}

func stage4FCleanupReportingState(t *testing.T, admin *client, roleIDs []string, userIDs []string, orgIDs []string) {
	t.Helper()
	roleSet := make(map[string]bool, len(roleIDs))
	for _, id := range roleIDs {
		roleSet[id] = true
	}
	userSet := make(map[string]bool, len(userIDs))
	for _, id := range userIDs {
		userSet[id] = true
	}
	orgSet := make(map[string]bool, len(orgIDs))
	for _, id := range orgIDs {
		orgSet[id] = true
	}
	for _, policy := range stage4EListPolicies(t, admin) {
		if stage4FMatchSubject(text(policy, "subject_type"), text(policy, "subject_id"), roleSet, userSet, orgSet) {
			stage4EDeletePolicy(t, admin, text(policy, "id"))
		}
	}
	for _, rule := range stage4EObjects(t, mustRawArray(t, admin, "/system/data-scope/rules")) {
		subjectType := text(rule, "subject_type")
		subjectID := text(rule, "subject_id")
		if stage4FMatchSubject(subjectType, subjectID, roleSet, userSet, orgSet) {
			stage4EMustDo(t, admin, http.MethodDelete,
				"/system/data-scope/rules/"+subjectType+"/"+subjectID, nil, http.StatusOK)
		}
	}
}

func stage4FFindTrialBalanceClosing(t *testing.T, admin *client, asOf, code string) decimal.Decimal {
	t.Helper()
	data, _ := stage4EMustDo(t, admin, http.MethodGet,
		"/finance/reports/trial-balance?start_date=2000-01-01&end_date="+url.QueryEscape(asOf), nil, http.StatusOK)
	rows := stage4EArrayField(t, data, "rows")
	for _, row := range rows {
		if text(row, "code") == code {
			return stage4FDecimal(t, row, "closing")
		}
	}
	t.Fatalf("trial balance row with code %s not found (%d rows)", code, len(rows))
	return decimal.Zero
}

func stage4FFindReportExportAudit(
	t *testing.T,
	admin *client,
	resourceID, format, userID string,
	match func(after map[string]any) bool,
) (map[string]any, map[string]any) {
	t.Helper()
	var foundItem, foundAfter map[string]any
	for _, item := range stage4EAuditLogs(t, admin) {
		if text(item, "action") != "report.export" || text(item, "resource_id") != resourceID {
			continue
		}
		if userID != "" && text(item, "user_id") != userID {
			continue
		}
		after := stage4EDecodeJSONField(t, item, "after_data")
		if text(after, "format") != format {
			continue
		}
		if match != nil && !match(after) {
			continue
		}
		if foundItem == nil {
			foundItem = item
			foundAfter = after
		}
	}
	if foundItem == nil {
		t.Fatalf("audit log not found: action=report.export resource_id=%s format=%s user_id=%s", resourceID, format, userID)
	}
	return foundItem, foundAfter
}

func stage4FRequireKeySet(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	want := make(map[string]bool, len(keys))
	for _, key := range keys {
		want[key] = true
	}
	if len(m) != len(want) {
		t.Fatalf("key set = %v, want %v", m, keys)
	}
	for _, key := range keys {
		if _, ok := m[key]; !ok {
			t.Fatalf("key %s missing in %v", key, m)
		}
	}
}

func stage4FMetaColumns(t *testing.T, metadata map[string]any) []map[string]any {
	t.Helper()
	return stage4EArrayField(t, metadata, "columns")
}

func stage4FMetaColumnKeys(t *testing.T, metadata map[string]any) map[string]bool {
	t.Helper()
	keys := make(map[string]bool)
	for _, col := range stage4FMetaColumns(t, metadata) {
		keys[text(col, "key")] = true
	}
	return keys
}

func stage4FMetaTitles(t *testing.T, metadata map[string]any) []string {
	t.Helper()
	columns := stage4FMetaColumns(t, metadata)
	titles := make([]string, len(columns))
	for i, col := range columns {
		titles[i] = text(col, "title")
	}
	return titles
}

func stage4FParamDefault(t *testing.T, metadata map[string]any, name string) string {
	t.Helper()
	for _, param := range stage4EArrayField(t, metadata, "params") {
		if text(param, "name") == name {
			return text(param, "default_value")
		}
	}
	t.Fatalf("metadata param %s not found", name)
	return ""
}

func stage4FParamOptions(t *testing.T, metadata map[string]any, name string) []string {
	t.Helper()
	for _, param := range stage4EArrayField(t, metadata, "params") {
		if text(param, "name") != name {
			continue
		}
		options := make([]string, 0)
		for _, option := range stage4EArrayField(t, param, "options") {
			options = append(options, text(option, "value"))
		}
		return options
	}
	t.Fatalf("metadata param %s not found", name)
	return nil
}

func stage4FHeaderIndex(t *testing.T, header []string, title string) int {
	t.Helper()
	for i, value := range header {
		if value == title {
			return i
		}
	}
	t.Fatalf("header missing %q in %v", title, header)
	return -1
}

func stage4FStringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

func stage4FAssertTableExport(
	t *testing.T,
	label string,
	columns []map[string]any,
	items []map[string]any,
	totals map[string]any,
	records [][]string,
) {
	t.Helper()
	if len(records) != len(items)+2 {
		t.Fatalf("%s export rows = %d, want header + %d data + totals", label, len(records), len(items))
	}
	if len(records[0]) != len(columns) {
		t.Fatalf("%s header columns = %d, want %d", label, len(records[0]), len(columns))
	}
	for i, col := range columns {
		if records[0][i] != text(col, "title") {
			t.Fatalf("%s header[%d] = %q, want %q", label, i, records[0][i], text(col, "title"))
		}
	}
	for rowIndex, item := range items {
		row := records[rowIndex+1]
		if len(row) != len(columns) {
			t.Fatalf("%s data row %d columns = %d, want %d", label, rowIndex, len(row), len(columns))
		}
		for i, col := range columns {
			key := text(col, "key")
			value, ok := item[key]
			if !ok {
				t.Fatalf("%s data row %d missing item key %s: %v", label, rowIndex, key, item)
			}
			want := stage4FCell(value)
			if row[i] != want {
				t.Fatalf("%s data row %d col %s = %q, want %q", label, rowIndex, key, row[i], want)
			}
		}
	}
	totalsRow := records[len(records)-1]
	if len(totalsRow) != len(columns) {
		t.Fatalf("%s totals row columns = %d, want %d", label, len(totalsRow), len(columns))
	}
	if totalsRow[0] != "合计" {
		t.Fatalf("%s totals first cell = %q, want 合计", label, totalsRow[0])
	}
	for i := 1; i < len(columns); i++ {
		key := text(columns[i], "key")
		want := ""
		if value, ok := totals[key]; ok {
			want = stage4FCell(value)
		}
		if totalsRow[i] != want {
			t.Fatalf("%s totals cell %s = %q, want %q", label, key, totalsRow[i], want)
		}
	}
}

func stage4FMonthRange(t *testing.T, month string) (string, string) {
	t.Helper()
	parsed, err := time.Parse("2006-01", month)
	if err != nil {
		t.Fatalf("parse month %q: %v", month, err)
	}
	start := time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, -1)
	return start.Format("2006-01-02"), end.Format("2006-01-02")
}

func stage4FMarginPercent(revenue, gross decimal.Decimal) string {
	if revenue.IsZero() {
		return "0.00"
	}
	return gross.Div(revenue).Mul(decimal.NewFromInt(100)).Round(2).StringFixed(2)
}

func stage4FReconSubledger(
	t *testing.T,
	db *pgxpool.Pool,
	tenantID, orgFilter, asOf, account string,
) decimal.Decimal {
	t.Helper()
	if account == "inventory" {
		raw := stage4FQueryString(t, db, `
SELECT round(COALESCE(SUM(round(ib.on_hand * ib.avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances ib
WHERE ib.tenant_id = $1 AND ($2 = '' OR ib.org_id::text = $2)`, tenantID, orgFilter)
		return stage4FParseDecimalString(t, raw, "inventory subledger")
	}
	invoiceType, creditType, paymentType := "receivable", "sales_return", "receipt"
	if account == "ap" {
		invoiceType, creditType, paymentType = "payable", "purchase_return", "payment"
	}
	raw := stage4FQueryString(t, db, `
SELECT round(
    COALESCE((SELECT SUM(i.base_total_amount) FROM erp.finance_invoices i
              WHERE i.tenant_id = $1 AND i.invoice_type = $3 AND i.invoice_date <= $4::date
                AND ($2 = '' OR i.org_id::text = $2)), 0)
    - COALESCE((SELECT SUM(c.base_amount) FROM erp.finance_credit_notes c
              WHERE c.tenant_id = $1 AND c.credit_type = $5 AND c.note_date <= $4::date
                AND ($2 = '' OR c.org_id::text = $2)), 0)
    + COALESCE((SELECT SUM(rf.base_amount) FROM erp.finance_credit_note_refunds rf
              JOIN erp.finance_credit_notes c ON c.tenant_id = rf.tenant_id AND c.id = rf.credit_note_id
              WHERE rf.tenant_id = $1 AND rf.status = 'posted' AND rf.refund_date <= $4::date
                AND c.credit_type = $5 AND ($2 = '' OR rf.org_id::text = $2)), 0)
    - COALESCE((SELECT SUM(p.base_amount) FROM erp.finance_payments p
              WHERE p.tenant_id = $1 AND p.payment_type = $6 AND p.payment_date <= $4::date
                AND ($2 = '' OR p.org_id::text = $2)), 0)
, 4)::text`, tenantID, orgFilter, invoiceType, asOf, creditType, paymentType)
	return stage4FParseDecimalString(t, raw, account+" subledger")
}

func stage4FReconGL(
	t *testing.T,
	db *pgxpool.Pool,
	tenantID, orgFilter, asOf, account, code string,
) decimal.Decimal {
	t.Helper()
	// Spec §3.2.10: AR/AP GL amounts are cut off at as_of, while the inventory
	// GL balance is cumulative over all posted/reversed vouchers regardless of
	// voucher_date (matching the existing /inventory/reconciliation endpoint).
	raw := stage4FQueryString(t, db, `
SELECT round(COALESCE(SUM(CASE WHEN $3 THEN l.credit - l.debit ELSE l.debit - l.credit END), 0), 4)::text
FROM erp.gl_accounts a
JOIN erp.gl_voucher_lines l ON l.tenant_id = a.tenant_id AND l.account_id = a.id
JOIN erp.gl_vouchers v ON v.tenant_id = l.tenant_id AND v.id = l.voucher_id
WHERE a.tenant_id = $1 AND a.code = $4 AND v.status IN ('posted', 'reversed')
  AND ($2 = '' OR v.org_id::text = $2)
  AND ($6 = 'inventory' OR v.voucher_date <= $5::date)`,
		tenantID, orgFilter, account == "ap", code, asOf, account)
	return stage4FParseDecimalString(t, raw, account+" gl")
}

func stage4FFindMaster(t *testing.T, admin *client, path, code string) map[string]any {
	t.Helper()
	item := findItem(listItems(admin, path, http.StatusOK), "code", code)
	if item == nil {
		t.Fatalf("master data %s not found via %s", code, path)
	}
	return item
}

func stage4FEnsureEastData(t *testing.T, admin *client, today string) {
	t.Helper()
	warehouse := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-EAST&page_size=20", "WH-EAST")
	material := stage4FFindMaster(t, admin, "/masterdata/materials?keyword=MAT-DEMO-011&page_size=20", "MAT-DEMO-011")
	customer := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=CUS-EAST-001&page_size=20", "CUS-EAST-001")
	supplier := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", "SUP-DEMO-001")
	taxRate := stage4FFindMaster(t, admin, "/masterdata/tax-rates?keyword=VAT13&page_size=20", "VAT13")
	warehouseID := text(warehouse, "id")
	materialID := text(material, "id")
	taxRateID := text(taxRate, "id")
	stage3ICreatePurchaseReceipt(t, admin, text(supplier, "id"), warehouseID, materialID, taxRateID,
		"10", "20.00", false, "CNY", "", today, today, stage4BUnique("stage4f-east-purchase"))
	createShippedOrder(t, admin, text(customer, "id"), warehouseID, materialID, taxRateID,
		"2", "30.00", false, stage4BUnique("stage4f-east-sale"))
}

func stage4FPostPostedRefund(t *testing.T, admin *client, creditNoteID, expectedType, today, reference string) {
	t.Helper()
	response := admin.mustPost("/finance/credit-notes/"+creditNoteID+"/refunds", map[string]any{
		"refund_date": today,
		"amount":      "10.00",
		"method":      "bank",
		"reference":   reference,
		"remark":      "stage4f fixture refund",
	}, http.StatusOK)
	if got := text(response, "credit_type"); got != expectedType {
		t.Fatalf("refunded credit note credit_type = %q, want %q", got, expectedType)
	}
	found := false
	for _, refund := range stage4EArrayField(t, response, "refunds") {
		if text(refund, "status") == "posted" && text(refund, "credit_note_id") == creditNoteID {
			if amount := stage4FDecimal(t, refund, "amount"); amount.Equal(decimal.RequireFromString("10")) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("credit note %s missing posted refund of 10.00: %v", creditNoteID, response)
	}
}

func stage4FCreateSalesReturnFixture(t *testing.T, admin *client, today string) {
	t.Helper()
	customer := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", "CUS-DEMO-001")
	supplier := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", "SUP-DEMO-001")
	warehouse := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", "WH-SH")
	material := stage4FFindMaster(t, admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", "MAT-DEMO-004")
	tax := stage4FFindMaster(t, admin, "/masterdata/tax-rates?keyword=VAT13&page_size=20", "VAT13")
	customerID, supplierID := text(customer, "id"), text(supplier, "id")
	warehouseID, materialID, taxID := text(warehouse, "id"), text(material, "id"), text(tax, "id")
	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
	_, shipmentID, lineID, invoiceID, _ := createShippedOrder(t, admin, customerID, warehouseID, materialID, taxID,
		"1", "113.00", true, stage4BUnique("4F-SALE-RET-SHIP"))
	if shipmentID == "" || lineID == "" || invoiceID == "" {
		t.Fatalf("sales return fixture incomplete: shipment=%q line=%q invoice=%q", shipmentID, lineID, invoiceID)
	}
	payment := admin.mustPost("/finance/payments", map[string]any{
		"payment_type": "receipt", "partner_id": customerID, "payment_date": today,
		"currency": "CNY", "amount": "113.00", "method": "bank",
		"reference": stage4BUnique("4F-SALE-RET-PAY"), "remark": "stage4f sales return fixture settle",
	}, http.StatusCreated)
	admin.mustPost("/finance/payments/"+text(payment, "id")+"/allocate", map[string]any{
		"allocations": []map[string]any{{"invoice_id": invoiceID, "amount": "113.00"}},
	}, http.StatusOK)
	returned := postReturn(t, admin, shipmentID, lineID, "1", today, stage4BUnique("4F-SALE-RET"))
	returnID, creditNoteID := text(returned, "id"), text(returned, "credit_note_id")
	if returnID == "" || creditNoteID == "" {
		t.Fatalf("sales return fixture missing return/credit note id: %v", returned)
	}
	stage4FPostPostedRefund(t, admin, creditNoteID, "sales_return", today, stage4BUnique("4F-SALE-RET-REFUND"))
}

func stage4FCreatePurchaseReturnFixture(t *testing.T, admin *client, today string) {
	t.Helper()
	supplier := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", "SUP-DEMO-001")
	warehouse := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", "WH-SH")
	material := stage4FFindMaster(t, admin, "/masterdata/materials?keyword=MAT-DEMO-005&page_size=20", "MAT-DEMO-005")
	tax := stage4FFindMaster(t, admin, "/masterdata/tax-rates?keyword=VAT13&page_size=20", "VAT13")
	supplierID, warehouseID := text(supplier, "id"), text(warehouse, "id")
	materialID, taxID := text(material, "id"), text(tax, "id")
	receiptID, lineID, _, invoiceID, _ := stage3ICreatePurchaseReceipt(t, admin, supplierID, warehouseID, materialID, taxID,
		"1", "113.00", true, "CNY", "", today, today, stage4BUnique("4F-PUR-RET-RECEIPT"))
	if receiptID == "" || lineID == "" || invoiceID == "" {
		t.Fatalf("purchase return fixture incomplete: receipt=%q line=%q invoice=%q", receiptID, lineID, invoiceID)
	}
	payment := admin.mustPost("/finance/payments", map[string]any{
		"payment_type": "payment", "partner_id": supplierID, "payment_date": today,
		"currency": "CNY", "amount": "113.00", "method": "bank",
		"reference": stage4BUnique("4F-PUR-RET-PAY"), "remark": "stage4f purchase return fixture settle",
	}, http.StatusCreated)
	admin.mustPost("/finance/payments/"+text(payment, "id")+"/allocate", map[string]any{
		"allocations": []map[string]any{{"invoice_id": invoiceID, "amount": "113.00"}},
	}, http.StatusOK)
	returned := stage3IPostPurchaseReturn(t, admin, receiptID, lineID, "1", today,
		"stage4f purchase return fixture", stage4BUnique("4F-PUR-RET"))
	returnID, creditNoteID := text(returned, "id"), text(returned, "credit_note_id")
	if returnID == "" || creditNoteID == "" {
		t.Fatalf("purchase return fixture missing return/credit note id: %v", returned)
	}
	stage4FPostPostedRefund(t, admin, creditNoteID, "purchase_return", today, stage4BUnique("4F-PUR-RET-REFUND"))
}

func stage4FBackdateInvoiceDueDate(t *testing.T, db *pgxpool.Pool, tenantID, invoiceID, today string, days int) {
	t.Helper()
	stage4FExec(t, db, `
UPDATE erp.finance_invoices
SET due_date = ($3::date - $4::int), updated_at = now()
WHERE tenant_id = $1 AND id = $2::uuid`, tenantID, invoiceID, today, days)
}

func stage4FSetupAgingFixtures(t *testing.T, admin *client, db *pgxpool.Pool, tenantID, today string) {
	t.Helper()
	customer := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", "CUS-DEMO-001")
	supplier := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", "SUP-DEMO-001")
	warehouse := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", "WH-SH")
	arMaterial := stage4FFindMaster(t, admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", "MAT-DEMO-004")
	apMaterial := stage4FFindMaster(t, admin, "/masterdata/materials?keyword=MAT-DEMO-005&page_size=20", "MAT-DEMO-005")
	tax := stage4FFindMaster(t, admin, "/masterdata/tax-rates?keyword=VAT13&page_size=20", "VAT13")
	customerID, supplierID := text(customer, "id"), text(supplier, "id")
	warehouseID := text(warehouse, "id")
	arMaterialID, apMaterialID, taxID := text(arMaterial, "id"), text(apMaterial, "id"), text(tax, "id")
	ensureStage3HStock(t, admin, supplierID, warehouseID, arMaterialID, today)
	offsets := []int{10, 45, 75, 100}
	for _, days := range offsets {
		_, _, _, invoiceID, _ := createShippedOrder(t, admin, customerID, warehouseID, arMaterialID, taxID,
			"1", "100.00", false, stage4BUnique("4F-AGE-AR"))
		if invoiceID == "" {
			t.Fatalf("AR aging fixture did not return an invoice id for offset %d", days)
		}
		stage4FBackdateInvoiceDueDate(t, db, tenantID, invoiceID, today, days)
	}
	for _, days := range offsets {
		_, _, _, invoiceID, _ := stage3ICreatePurchaseReceipt(t, admin, supplierID, warehouseID, apMaterialID, taxID,
			"1", "100.00", false, "CNY", "", today, today, stage4BUnique("4F-AGE-AP"))
		if invoiceID == "" {
			t.Fatalf("AP aging fixture did not return an invoice id for offset %d", days)
		}
		stage4FBackdateInvoiceDueDate(t, db, tenantID, invoiceID, today, days)
	}
}

func stage4FSetupBatchAgingFixtures(t *testing.T, admin *client, db *pgxpool.Pool, tenantID, today string) {
	t.Helper()
	unit := stage4FFindMaster(t, admin, "/masterdata/units?keyword=PCS&page_size=20", "PCS")
	supplier := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", "SUP-DEMO-001")
	warehouse := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", "WH-SH")
	tax := stage4FFindMaster(t, admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", "VAT0")
	material := stage4D2CreateMaterial(t, admin, text(unit, "id"), text(tax, "id"), "4F-AGE-BK", true, false, 0)
	materialID := text(material, "id")
	for _, days := range []int{15, 45, 75, 100} {
		batchNo := stage4BUnique("4F-AGE-BK")
		stage4D2CreateBatchStock(t, admin, text(supplier, "id"), text(warehouse, "id"), materialID,
			text(tax, "id"), "1", "10", batchNo, "", "")
		stage4FExec(t, db, `
UPDATE erp.inventory_batches
SET created_at = ($3::date - $4::int)::timestamp + interval '12 hours', updated_at = now()
WHERE tenant_id = $1 AND batch_no = $2`, tenantID, batchNo, today, days)
	}
}

// TestStage4F exercises the reporting center catalog, permissions, report
// correctness, field/data-scope filtering, exports, drilldowns and performance.
func TestStage4F(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	db := stage4FDB(t)
	now := time.Now().UTC()
	today := todayUTC()
	ensureTestYear(t, admin, now.Year())
	stage4D1EnsureGLPeriodOpen(t, admin, now.Year(), int(now.Month()))
	stage4C2EnsurePeriodOpen(t, admin, now.Year(), int(now.Month()))
	stage4B2ADeactivateActiveFlows(t, admin)

	orgs := getArray(admin, "/system/orgs", http.StatusOK)
	hq := stage4EFindOrgByCode(orgs, "HQ")
	east := stage4EFindOrgByCode(orgs, "DEPT-EAST")
	south := stage4EFindOrgByCode(orgs, "DEPT-SOUTH")
	if hq == nil || east == nil || south == nil {
		t.Fatal("demo organizations HQ / DEPT-EAST / DEPT-SOUTH not found")
	}
	eastID := text(east, "id")
	tenantID := stage4FQueryString(t, db, `SELECT id::text FROM erp.tenants LIMIT 1`)

	// Shared fixtures are created before any subtest so each subtest (including
	// standalone runs via -run 'TestStage4F/<subtest>') sees the same dataset.
	stage4FEnsureEastData(t, admin, today)
	stage4FCreateSalesReturnFixture(t, admin, today)
	stage4FCreatePurchaseReturnFixture(t, admin, today)
	stage4FSetupAgingFixtures(t, admin, db, tenantID, today)
	stage4FSetupBatchAgingFixtures(t, admin, db, tenantID, today)

	t.Run("catalog_permissions_and_parameter_validation", func(t *testing.T) {
		catalog, headers := stage4EMustDo(t, admin, http.MethodGet, "/reports", nil, http.StatusOK)
		if version := headers.Get("X-Permission-Version"); version == "" {
			t.Fatal("GET /reports missing X-Permission-Version header")
		}
		items := stage4EArrayField(t, catalog, "items")
		wantOrder := []string{
			"sales-detail", "sales-gross-profit", "sales-summary",
			"purchase-detail", "purchase-summary",
			"inventory-aging", "inventory-balance", "inventory-transactions",
			"ap-aging", "ar-aging", "subledger-gl-reconciliation",
		}
		if len(items) != len(wantOrder) {
			t.Fatalf("catalog items = %d, want %d", len(items), len(wantOrder))
		}
		for i, key := range wantOrder {
			item := items[i]
			if text(item, "key") != key {
				t.Fatalf("catalog[%d].key = %q, want %q", i, text(item, "key"), key)
			}
			for _, field := range []string{"key", "title", "category", "description"} {
				if text(item, field) == "" {
					t.Fatalf("catalog[%d].%s empty: %v", i, field, item)
				}
			}
		}

		metadata, _ := stage4EMustDo(t, admin, http.MethodGet, "/reports/sales-detail", nil, http.StatusOK)
		for _, field := range []string{"key", "title", "category", "description"} {
			if text(metadata, field) == "" {
				t.Fatalf("sales-detail metadata %s empty", field)
			}
		}
		if !stage4BBool(t, metadata, "exportable") {
			t.Fatal("admin sales-detail metadata exportable = false, want true")
		}
		options := stage4FParamOptions(t, metadata, "doc_type")
		if !stage4EContainsString(options, "shipment") || !stage4EContainsString(options, "return") {
			t.Fatalf("sales-detail doc_type options = %v, want shipment/return", options)
		}
		salesDetailColumns := stage4FMetaColumnKeys(t, metadata)
		if !salesDetailColumns["unit_cost"] || !salesDetailColumns["cost_amount"] {
			t.Fatalf("admin sales-detail columns missing cost columns: %v", salesDetailColumns)
		}

		status, envelope, dataHeaders := stage4ERaw(t, admin, http.MethodGet, "/reports/inventory-balance/data?page_size=1", nil)
		if status != http.StatusOK {
			t.Fatalf("inventory-balance data status = %d, code=%s message=%s", status, envelope.Code, envelope.Message)
		}
		versionRaw := dataHeaders.Get("X-Permission-Version")
		version, err := strconv.ParseInt(versionRaw, 10, 64)
		if err != nil || version <= 0 {
			t.Fatalf("inventory-balance X-Permission-Version = %q, want positive integer", versionRaw)
		}
		data := stage4EMap(t, envelope)
		if text(data, "report_key") != "inventory-balance" {
			t.Fatalf("report_key = %q", text(data, "report_key"))
		}
		for _, field := range []string{"columns", "items", "total", "page", "page_size", "totals", "generated_at"} {
			if _, ok := data[field]; !ok {
				t.Fatalf("inventory-balance data missing field %s", field)
			}
		}
		if total := stage4BInt(t, data, "total"); total <= 0 {
			t.Fatalf("inventory-balance total = %d, want > 0", total)
		}
		if page := stage4BInt(t, data, "page"); page != 1 {
			t.Fatalf("inventory-balance page = %d, want 1", page)
		}
		if size := stage4BInt(t, data, "page_size"); size != 1 {
			t.Fatalf("inventory-balance page_size = %d, want 1", size)
		}
		if items := stage4EArrayField(t, data, "items"); len(items) != 1 {
			t.Fatalf("inventory-balance items for page_size=1 = %d, want 1", len(items))
		}
		if text(data, "generated_at") == "" {
			t.Fatal("generated_at empty")
		}

		for _, path := range []string{"/reports/unknown", "/reports/unknown/data", "/reports/unknown/export?format=csv"} {
			stage4EExpectError(t, admin, http.MethodGet, path, nil, http.StatusNotFound, "NOT_FOUND")
		}

		optionsData, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-options", nil, http.StatusOK)
		for _, field := range []string{"customers", "suppliers", "warehouses", "materials"} {
			entries := stage4EArrayField(t, optionsData, field)
			if len(entries) == 0 {
				t.Fatalf("report-options %s empty", field)
			}
			for _, entry := range entries {
				if text(entry, "id") == "" || text(entry, "code") == "" || text(entry, "name") == "" {
					t.Fatalf("report-options %s entry missing id/code/name: %v", field, entry)
				}
			}
		}
		allCustomers := stage4EArrayField(t, optionsData, "customers")
		assertOptionsMatch := func(label string, entries []map[string]any, keyword string) {
			needle := strings.ToLower(keyword)
			for _, entry := range entries {
				haystack := strings.ToLower(text(entry, "code") + " " + text(entry, "name"))
				if !strings.Contains(haystack, needle) {
					t.Fatalf("%s entry %v does not match keyword %q", label, entry, keyword)
				}
			}
		}
		demoData, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-options?keyword=DEMO", nil, http.StatusOK)
		demoCustomers := stage4EArrayField(t, demoData, "customers")
		demoSuppliers := stage4EArrayField(t, demoData, "suppliers")
		demoMaterials := stage4EArrayField(t, demoData, "materials")
		assertOptionsMatch("DEMO customers", demoCustomers, "DEMO")
		assertOptionsMatch("DEMO suppliers", demoSuppliers, "DEMO")
		assertOptionsMatch("DEMO warehouses", stage4EArrayField(t, demoData, "warehouses"), "DEMO")
		assertOptionsMatch("DEMO materials", demoMaterials, "DEMO")
		if len(demoCustomers) == 0 || len(demoSuppliers) == 0 || len(demoMaterials) == 0 {
			t.Fatalf("keyword=DEMO options unexpectedly empty: customers=%d suppliers=%d materials=%d",
				len(demoCustomers), len(demoSuppliers), len(demoMaterials))
		}
		if len(demoCustomers) >= len(allCustomers) {
			t.Fatalf("keyword=DEMO customers = %d, want fewer than all customers %d", len(demoCustomers), len(allCustomers))
		}
		if findItem(demoCustomers, "code", "CUS-DEMO-001") == nil || findItem(demoSuppliers, "code", "SUP-DEMO-001") == nil {
			t.Fatalf("keyword=DEMO options missing demo customer/supplier: customers=%v suppliers=%v", demoCustomers, demoSuppliers)
		}

		filteredData, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-options?keyword=CUS-DEMO-001", nil, http.StatusOK)
		filteredCustomers := stage4EArrayField(t, filteredData, "customers")
		filteredSuppliers := stage4EArrayField(t, filteredData, "suppliers")
		assertOptionsMatch("CUS-DEMO-001 customers", filteredCustomers, "CUS-DEMO-001")
		assertOptionsMatch("CUS-DEMO-001 suppliers", filteredSuppliers, "CUS-DEMO-001")
		if findItem(filteredCustomers, "code", "CUS-DEMO-001") == nil {
			t.Fatalf("filtered customers missing CUS-DEMO-001: %v", filteredCustomers)
		}
		if len(filteredCustomers) > len(allCustomers) {
			t.Fatalf("filtered customers = %d > all = %d", len(filteredCustomers), len(allCustomers))
		}
		if findItem(filteredCustomers, "code", "SUP-DEMO-001") != nil {
			t.Fatal("filtered customers unexpectedly include SUP-DEMO-001")
		}
		if findItem(filteredSuppliers, "code", "CUS-DEMO-001") != nil {
			t.Fatal("filtered suppliers unexpectedly include CUS-DEMO-001")
		}

		supplierFilterData, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-options?keyword=SUP-DEMO-001", nil, http.StatusOK)
		supplierFilteredCustomers := stage4EArrayField(t, supplierFilterData, "customers")
		supplierFilteredSuppliers := stage4EArrayField(t, supplierFilterData, "suppliers")
		assertOptionsMatch("SUP-DEMO-001 customers", supplierFilteredCustomers, "SUP-DEMO-001")
		assertOptionsMatch("SUP-DEMO-001 suppliers", supplierFilteredSuppliers, "SUP-DEMO-001")
		if findItem(supplierFilteredSuppliers, "code", "SUP-DEMO-001") == nil {
			t.Fatalf("filtered suppliers missing SUP-DEMO-001: %v", supplierFilteredSuppliers)
		}
		if findItem(supplierFilteredCustomers, "code", "SUP-DEMO-001") != nil {
			t.Fatal("filtered customers unexpectedly include SUP-DEMO-001")
		}

		const (
			roleCode     = "stage4f_perm_role"
			username     = "stage4f_perm_user"
			userPassword = "Demo@123456"
		)
		roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4F permission role")
		userID := stage4EEnsureUser(t, admin, username, "Stage 4F Permission User", eastID, []string{roleID}, userPassword)
		cleanup := func() {
			stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
		}
		cleanup()
		t.Cleanup(cleanup)

		stage4ESetRolePermissions(t, admin, roleID, []string{})
		noPerm := newClient(t).login(username, userPassword)
		for _, path := range []string{
			"/reports", "/reports/sales-summary", "/reports/sales-summary/data",
			"/report-options", "/reports/sales-summary/export?format=csv",
		} {
			stage4EExpectError(t, noPerm, http.MethodGet, path, nil, http.StatusForbidden, "FORBIDDEN")
		}

		stage4ESetRolePermissions(t, admin, roleID, []string{"report.read"})
		versionRead := stage4EVersion(t, noPerm)
		stage4EMustDo(t, noPerm, http.MethodGet, "/reports", nil, http.StatusOK)
		readMeta, _ := stage4EMustDo(t, noPerm, http.MethodGet, "/reports/sales-detail", nil, http.StatusOK)
		if stage4BBool(t, readMeta, "exportable") {
			t.Fatal("metadata exportable = true with only report.read")
		}
		stage4EMustDo(t, noPerm, http.MethodGet, "/reports/sales-summary/data", nil, http.StatusOK)
		stage4EMustDo(t, noPerm, http.MethodGet, "/report-options", nil, http.StatusOK)
		stage4EExpectError(t, noPerm, http.MethodGet, "/reports/inventory-balance/export?format=csv", nil, http.StatusForbidden, "FORBIDDEN")

		stage4ESetRolePermissions(t, admin, roleID, []string{"report.read", "report.export"})
		versionExport := stage4EVersion(t, noPerm)
		if versionExport <= versionRead {
			t.Fatalf("permission version did not advance after report.export grant: %d <= %d", versionExport, versionRead)
		}
		exportMeta, _ := stage4EMustDo(t, noPerm, http.MethodGet, "/reports/inventory-balance", nil, http.StatusOK)
		if !stage4BBool(t, exportMeta, "exportable") {
			t.Fatal("metadata exportable = false after report.export grant")
		}
		body, exportHeaders := stage4FDownload(t, noPerm, "/reports/inventory-balance/export?format=csv")
		if len(body) == 0 {
			t.Fatal("export body is empty")
		}
		if contentType := exportHeaders.Get("Content-Type"); !strings.HasPrefix(contentType, "text/csv") {
			t.Fatalf("export Content-Type = %q, want text/csv", contentType)
		}
		disposition := exportHeaders.Get("Content-Disposition")
		if !strings.Contains(disposition, "report-inventory-balance-") || !strings.Contains(disposition, ".csv") {
			t.Fatalf("export Content-Disposition = %q", disposition)
		}
		if exportHeaders.Get("X-Permission-Version") == "" {
			t.Fatal("export missing X-Permission-Version header")
		}

		type invalidCase struct {
			path string
			part string
		}
		invalidCases := []invalidCase{
			{"/reports/sales-summary/data?start_date=bad", "start_date"},
			{"/reports/sales-summary/data?start_date=2026-12-31&end_date=2026-12-01", "start_date"},
			{"/reports/sales-summary/data?customer_id=not-a-uuid", "customer_id"},
			{"/reports/sales-detail/data?doc_type=receipt", "doc_type"},
			{"/reports/purchase-detail/data?doc_type=shipment", "doc_type"},
			{"/reports/inventory-transactions/data?direction=sideways", "direction"},
			{"/reports/ar-aging/data?as_of=2026-13-01", "as_of"},
			{"/reports/inventory-balance/data?page=0", "page"},
			{"/reports/inventory-balance/data?page=abc", "page"},
			{"/reports/inventory-balance/data?page_size=0", "page_size"},
			{"/reports/inventory-balance/data?page_size=201", "page_size"},
			{"/reports/inventory-balance/export?format=pdf", "format"},
			{"/reports/inventory-balance/export", "format"},
		}
		for _, tc := range invalidCases {
			stage4EExpectErrorMention(t, admin, http.MethodGet, tc.path, nil, http.StatusBadRequest, "BAD_REQUEST", tc.part)
		}

		firstOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		salesSummaryMeta, _ := stage4EMustDo(t, admin, http.MethodGet, "/reports/sales-summary", nil, http.StatusOK)
		if got := stage4FParamDefault(t, salesSummaryMeta, "start_date"); got != firstOfMonth {
			t.Fatalf("sales-summary start_date default = %q, want %q", got, firstOfMonth)
		}
		if got := stage4FParamDefault(t, salesSummaryMeta, "end_date"); got != today {
			t.Fatalf("sales-summary end_date default = %q, want %q", got, today)
		}
		arMeta, _ := stage4EMustDo(t, admin, http.MethodGet, "/reports/ar-aging", nil, http.StatusOK)
		if got := stage4FParamDefault(t, arMeta, "as_of"); got != today {
			t.Fatalf("ar-aging as_of default = %q, want %q", got, today)
		}
		defaultData := stage4FMustData(t, admin, "sales-summary", nil)
		if page := stage4BInt(t, defaultData, "page"); page != 1 {
			t.Fatalf("default sales-summary page = %d, want 1", page)
		}
		if size := stage4BInt(t, defaultData, "page_size"); size != 20 {
			t.Fatalf("default sales-summary page_size = %d, want 20", size)
		}
	})

	t.Run("core_reports_reconcile_with_subledger_and_gl", func(t *testing.T) {
		unit := findItem(listItems(admin, "/masterdata/units?keyword=PCS&page_size=20", http.StatusOK), "code", "PCS")
		supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
		warehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", http.StatusOK), "code", "WH-SH")
		vat0 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", http.StatusOK), "code", "VAT0")
		if unit == nil || supplier == nil || warehouse == nil || vat0 == nil {
			t.Fatal("demo master data for batch aging fixture not found")
		}
		batchMaterial := stage4D2CreateMaterial(t, admin, text(unit, "id"), text(vat0, "id"), "4F-AGE", true, false, 0)
		batchNo := stage4BUnique("4F-BATCH")
		stage4D2CreateBatchStock(t, admin, text(supplier, "id"), text(warehouse, "id"), text(batchMaterial, "id"),
			text(vat0, "id"), "3", "10", batchNo, "", "")

		salesRange := stage4FQueryRow(t, db, `
SELECT to_char(LEAST(
  (SELECT min(shipment_date) FROM erp.sales_shipments WHERE tenant_id = $1),
  (SELECT min(return_date) FROM erp.sales_returns WHERE tenant_id = $1)), 'YYYY-MM-DD'),
 to_char(GREATEST(
  (SELECT max(shipment_date) FROM erp.sales_shipments WHERE tenant_id = $1),
  (SELECT max(return_date) FROM erp.sales_returns WHERE tenant_id = $1)), 'YYYY-MM-DD')`, tenantID)
		salesStart, salesEnd := salesRange[0], salesRange[1]
		purchaseRange := stage4FQueryRow(t, db, `
SELECT to_char(LEAST(
  (SELECT min(receipt_date) FROM erp.purchase_receipts WHERE tenant_id = $1),
  (SELECT min(return_date) FROM erp.purchase_returns WHERE tenant_id = $1)), 'YYYY-MM-DD'),
 to_char(GREATEST(
  (SELECT max(receipt_date) FROM erp.purchase_receipts WHERE tenant_id = $1),
  (SELECT max(return_date) FROM erp.purchase_returns WHERE tenant_id = $1)), 'YYYY-MM-DD')`, tenantID)
		purchaseStart, purchaseEnd := purchaseRange[0], purchaseRange[1]

		// (a) Sales
		summaryItems, summaryRes := stage4FFetchAll(t, admin, "sales-summary",
			stage4FParams("start_date", salesStart, "end_date", salesEnd))
		summaryTotals := stage4FTotals(t, summaryRes)
		if len(summaryItems) == 0 {
			t.Fatal("sales-summary returned no rows")
		}
		if total := stage4BInt(t, summaryRes, "total"); total != len(summaryItems) {
			t.Fatalf("sales-summary total = %d, len(items) = %d", total, len(summaryItems))
		}
		salesExpected := stage4FQueryRow(t, db, `
SELECT
  (SELECT count(DISTINCT s.id) FROM erp.sales_shipments s
     JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
     WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date),
  COALESCE((SELECT round(SUM(l.base_amount), 4)::text FROM erp.sales_shipments s
     JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
     WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_tax_amount), 4)::text FROM erp.sales_shipments s
     JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
     WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_gross_amount), 4)::text FROM erp.sales_shipments s
     JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
     WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date), '0'),
  (SELECT count(DISTINCT r.id) FROM erp.sales_returns r
     JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date),
  COALESCE((SELECT round(SUM(l.base_amount), 4)::text FROM erp.sales_returns r
     JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_tax_amount), 4)::text FROM erp.sales_returns r
     JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_gross_amount), 4)::text FROM erp.sales_returns r
     JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date), '0')
`, tenantID, salesStart, salesEnd)
		wantShipCount := stage4FAtoi(t, salesExpected[0], "sales shipment_count")
		wantReturnCount := stage4FAtoi(t, salesExpected[4], "sales return_count")
		wantShipNet := stage4FParseDecimalString(t, salesExpected[1], "sales shipment net")
		wantShipTax := stage4FParseDecimalString(t, salesExpected[2], "sales shipment tax")
		wantShipTotal := stage4FParseDecimalString(t, salesExpected[3], "sales shipment total")
		wantReturnNet := stage4FParseDecimalString(t, salesExpected[5], "sales return net")
		wantReturnTax := stage4FParseDecimalString(t, salesExpected[6], "sales return tax")
		wantReturnTotal := stage4FParseDecimalString(t, salesExpected[7], "sales return total")
		if wantReturnCount <= 0 || !wantReturnNet.IsPositive() {
			t.Fatalf("sales-summary return fixture not reflected: return_count=%d return_base_net=%s", wantReturnCount, wantReturnNet.String())
		}
		returnLineAgg := stage4FQueryRow(t, db, `
SELECT round(COALESCE(SUM(l.base_amount), 0), 4)::text,
       round(COALESCE(SUM(l.cost_amount), 0), 4)::text
FROM erp.sales_returns r
JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date`,
			tenantID, salesStart, salesEnd)
		wantReturnCost := stage4FParseDecimalString(t, returnLineAgg[1], "sales return cost_amount")
		if !wantReturnCost.IsPositive() {
			t.Fatalf("sales return line cost_amount = %s, want >0", wantReturnCost.String())
		}
		if got := stage4BInt(t, summaryTotals, "shipment_count"); got != wantShipCount {
			t.Fatalf("sales-summary totals.shipment_count = %d, want %d", got, wantShipCount)
		}
		if got := stage4BInt(t, summaryTotals, "return_count"); got != wantReturnCount {
			t.Fatalf("sales-summary totals.return_count = %d, want %d", got, wantReturnCount)
		}
		stage4FRequireDecimalEqual(t, "sales-summary shipment_base_net", stage4FDecimal(t, summaryTotals, "shipment_base_net"), wantShipNet)
		stage4FRequireDecimalEqual(t, "sales-summary shipment_base_tax", stage4FDecimal(t, summaryTotals, "shipment_base_tax"), wantShipTax)
		stage4FRequireDecimalEqual(t, "sales-summary shipment_base_total", stage4FDecimal(t, summaryTotals, "shipment_base_total"), wantShipTotal)
		stage4FRequireDecimalEqual(t, "sales-summary return_base_net", stage4FDecimal(t, summaryTotals, "return_base_net"), wantReturnNet)
		stage4FRequireDecimalEqual(t, "sales-summary return_base_tax", stage4FDecimal(t, summaryTotals, "return_base_tax"), wantReturnTax)
		stage4FRequireDecimalEqual(t, "sales-summary return_base_total", stage4FDecimal(t, summaryTotals, "return_base_total"), wantReturnTotal)
		stage4FRequireDecimalEqual(t, "sales-summary net_sales_base", stage4FDecimal(t, summaryTotals, "net_sales_base"), wantShipNet.Sub(wantReturnNet))
		if got := stage4BInt(t, summaryTotals, "return_count"); got <= 0 {
			t.Fatalf("sales-summary totals.return_count = %d, want >0", got)
		}
		if got := stage4FDecimal(t, summaryTotals, "return_base_net"); !got.IsPositive() {
			t.Fatalf("sales-summary totals.return_base_net = %s, want >0", got.String())
		}

		rowSums := map[string]decimal.Decimal{
			"shipment_base_net": {}, "shipment_base_tax": {}, "shipment_base_total": {},
			"return_base_net": {}, "return_base_tax": {}, "return_base_total": {}, "net_sales_base": {},
		}
		rowShipCount, rowReturnCount := 0, 0
		for _, item := range summaryItems {
			rowShipCount += stage4BInt(t, item, "shipment_count")
			rowReturnCount += stage4BInt(t, item, "return_count")
			for key := range rowSums {
				rowSums[key] = rowSums[key].Add(stage4FDecimal(t, item, key))
			}
			itemShipNet := stage4FDecimal(t, item, "shipment_base_net")
			itemReturnNet := stage4FDecimal(t, item, "return_base_net")
			stage4FRequireDecimalEqual(t, "sales-summary row net_sales_base", stage4FDecimal(t, item, "net_sales_base"), itemShipNet.Sub(itemReturnNet))
		}
		if rowShipCount != wantShipCount || rowReturnCount != wantReturnCount {
			t.Fatalf("sales-summary row count sums = %d/%d, want %d/%d", rowShipCount, rowReturnCount, wantShipCount, wantReturnCount)
		}
		for key, sum := range rowSums {
			stage4FRequireDecimalEqual(t, "sales-summary row sum "+key, sum, stage4FDecimal(t, summaryTotals, key))
		}

		// Drilldown from every summary row.
		firstSummary := summaryItems[0]
		firstMonth := text(firstSummary, "month")
		var firstDrillParams map[string]string
		for index, summaryRow := range summaryItems {
			month := text(summaryRow, "month")
			monthStart, monthEnd := stage4FMonthRange(t, month)
			drillKey, drillParams := stage4FDrilldown(t, summaryRow)
			if drillKey != "sales-detail" {
				t.Fatalf("sales-summary drilldown key = %q, want sales-detail", drillKey)
			}
			if drillParams["start_date"] != monthStart || drillParams["end_date"] != monthEnd || drillParams["customer_id"] == "" {
				t.Fatalf("sales-summary drilldown params = %v, want month %s..%s and customer_id", drillParams, monthStart, monthEnd)
			}
			if index == 0 {
				firstDrillParams = drillParams
			}
			drillItems, _ := stage4FFetchAll(t, admin, drillKey, stage4FParamsFromMap(drillParams))
			if len(drillItems) == 0 {
				t.Fatalf("sales-summary drilldown for %s/%s returned no detail rows", month, text(summaryRow, "customer_code"))
			}
			drillShipNet, drillReturnNet := decimal.Zero, decimal.Zero
			for _, item := range drillItems {
				switch text(item, "doc_type") {
				case "shipment":
					drillShipNet = drillShipNet.Add(stage4FDecimal(t, item, "base_net"))
				case "return":
					drillReturnNet = drillReturnNet.Add(stage4FDecimal(t, item, "base_net"))
				default:
					t.Fatalf("sales drilldown unexpected doc_type %q", text(item, "doc_type"))
				}
			}
			stage4FRequireDecimalEqual(t, "sales-summary drilldown shipment base_net", drillShipNet, stage4FDecimal(t, summaryRow, "shipment_base_net"))
			stage4FRequireDecimalEqual(t, "sales-summary drilldown return base_net", drillReturnNet, stage4FDecimal(t, summaryRow, "return_base_net"))
		}

		// Sales detail
		detailItems, detailRes := stage4FFetchAll(t, admin, "sales-detail",
			stage4FParams("start_date", salesStart, "end_date", salesEnd))
		detailTotals := stage4FTotals(t, detailRes)
		detailCount := stage4FQueryInt(t, db, `
SELECT (
  (SELECT count(*) FROM erp.sales_shipments s
     JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
     WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date)
  + (SELECT count(*) FROM erp.sales_returns r
     JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date)
)::int`, tenantID, salesStart, salesEnd)
		if total := stage4BInt(t, detailRes, "total"); total != detailCount || len(detailItems) != detailCount {
			t.Fatalf("sales-detail total=%d len=%d, want %d", total, len(detailItems), detailCount)
		}
		detailExpected := stage4FQueryRow(t, db, `
WITH lines AS (
  SELECT l.quantity, l.base_amount AS base_net, l.base_tax_amount AS base_tax,
         l.base_gross_amount AS base_gross, l.cost_amount
  FROM erp.sales_shipments s
  JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
  WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date
  UNION ALL
  SELECT l.quantity, l.base_amount, l.base_tax_amount, l.base_gross_amount, l.cost_amount
  FROM erp.sales_returns r
  JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
  WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date
)
SELECT round(COALESCE(SUM(quantity), 0), 6)::text,
       round(COALESCE(SUM(base_net), 0), 4)::text,
       round(COALESCE(SUM(base_tax), 0), 4)::text,
       round(COALESCE(SUM(base_gross), 0), 4)::text,
       round(COALESCE(SUM(cost_amount), 0), 4)::text
FROM lines`, tenantID, salesStart, salesEnd)
		for i, key := range []string{"quantity", "base_net", "base_tax", "base_gross", "cost_amount"} {
			stage4FRequireDecimalEqual(t, "sales-detail totals."+key,
				stage4FDecimal(t, detailTotals, key),
				stage4FParseDecimalString(t, detailExpected[i], "sales-detail expected "+key))
		}
		for _, item := range detailItems {
			if _, hasDrilldown := item["drilldown"]; hasDrilldown {
				t.Fatalf("sales-detail row should not have drilldown: %v", item)
			}
			docType := text(item, "doc_type")
			if docType != "shipment" && docType != "return" {
				t.Fatalf("sales-detail unexpected doc_type %q", docType)
			}
		}
		shipmentCount := stage4FQueryInt(t, db, `
SELECT count(*)::int FROM erp.sales_shipments s
JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date`, tenantID, salesStart, salesEnd)
		returnCount := stage4FQueryInt(t, db, `
SELECT count(*)::int FROM erp.sales_returns r
JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date`, tenantID, salesStart, salesEnd)
		shipmentItems, shipmentRes := stage4FFetchAll(t, admin, "sales-detail",
			stage4FParams("start_date", salesStart, "end_date", salesEnd, "doc_type", "shipment"))
		if total := stage4BInt(t, shipmentRes, "total"); total != shipmentCount || len(shipmentItems) != shipmentCount {
			t.Fatalf("sales-detail doc_type=shipment total=%d len=%d, want %d", total, len(shipmentItems), shipmentCount)
		}
		for _, item := range shipmentItems {
			if text(item, "doc_type") != "shipment" {
				t.Fatalf("sales-detail doc_type=shipment returned %q", text(item, "doc_type"))
			}
		}
		returnItems, returnRes := stage4FFetchAll(t, admin, "sales-detail",
			stage4FParams("start_date", salesStart, "end_date", salesEnd, "doc_type", "return"))
		if returnCount <= 0 || len(returnItems) == 0 {
			t.Fatalf("sales-detail doc_type=return rows = %d (total sql %d), want >0 return fixture rows", len(returnItems), returnCount)
		}
		if total := stage4BInt(t, returnRes, "total"); total != returnCount || len(returnItems) != returnCount {
			t.Fatalf("sales-detail doc_type=return total=%d len=%d, want %d", total, len(returnItems), returnCount)
		}
		for _, item := range returnItems {
			if text(item, "doc_type") != "return" {
				t.Fatalf("sales-detail doc_type=return returned %q", text(item, "doc_type"))
			}
			if cost := stage4FDecimal(t, item, "cost_amount"); !cost.IsPositive() {
				t.Fatalf("sales-detail doc_type=return cost_amount = %s, want >0", cost.String())
			}
		}
		customerItems, customerRes := stage4FFetchAll(t, admin, "sales-detail", stage4FParamsFromMap(firstDrillParams))
		if total := stage4BInt(t, customerRes, "total"); total == 0 || len(customerItems) != total {
			t.Fatalf("sales-detail customer filter total=%d len=%d, want > 0", total, len(customerItems))
		}
		for _, item := range customerItems {
			if text(item, "customer_name") != text(firstSummary, "customer_name") {
				t.Fatalf("sales-detail customer filter returned customer %q, want %q", text(item, "customer_name"), text(firstSummary, "customer_name"))
			}
			if !strings.HasPrefix(text(item, "date"), firstMonth) {
				t.Fatalf("sales-detail customer filter date %q outside month %q", text(item, "date"), firstMonth)
			}
		}

		// Sales gross profit
		gpItems, gpRes := stage4FFetchAll(t, admin, "sales-gross-profit",
			stage4FParams("start_date", salesStart, "end_date", salesEnd))
		if len(gpItems) == 0 {
			t.Fatal("sales-gross-profit returned no rows")
		}
		gpTotals := stage4FTotals(t, gpRes)
		gpExpected := stage4FQueryRow(t, db, `
WITH ship AS (
  SELECT COALESCE(SUM(l.base_amount), 0) AS revenue, COALESCE(SUM(l.cost_amount), 0) AS cost
  FROM erp.sales_shipments s
  JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
  WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date
), ret AS (
  SELECT COALESCE(SUM(l.base_amount), 0) AS revenue, COALESCE(SUM(l.cost_amount), 0) AS cost
  FROM erp.sales_returns r
  JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
  WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date
)
SELECT round(ship.revenue - ret.revenue, 4)::text, round(ship.cost - ret.cost, 4)::text
FROM ship, ret`, tenantID, salesStart, salesEnd)
		wantRevenue := stage4FParseDecimalString(t, gpExpected[0], "gross profit revenue")
		wantCost := stage4FParseDecimalString(t, gpExpected[1], "gross profit cost")
		wantGrossProfit := wantRevenue.Sub(wantCost)
		stage4FRequireDecimalEqual(t, "sales-gross-profit totals.net_revenue_base", stage4FDecimal(t, gpTotals, "net_revenue_base"), wantRevenue)
		stage4FRequireDecimalEqual(t, "sales-gross-profit totals.cost_base", stage4FDecimal(t, gpTotals, "cost_base"), wantCost)
		stage4FRequireDecimalEqual(t, "sales-gross-profit totals.gross_profit_base", stage4FDecimal(t, gpTotals, "gross_profit_base"), wantGrossProfit)
		if got := stage4FDecimal(t, gpTotals, "gross_margin_pct").StringFixed(2); got != stage4FMarginPercent(wantRevenue, wantGrossProfit) {
			t.Fatalf("sales-gross-profit totals.gross_margin_pct = %s, want %s", got, stage4FMarginPercent(wantRevenue, wantGrossProfit))
		}
		gpExpectedRows := stage4FQueryRows(t, db, `
WITH lines AS (
  SELECT to_char(s.shipment_date, 'YYYY-MM') AS month, o.customer_id, l.material_id,
         l.base_amount AS revenue, l.cost_amount AS cost
  FROM erp.sales_shipments s
  JOIN erp.sales_orders o ON o.tenant_id = s.tenant_id AND o.id = s.order_id
  JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
  WHERE s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date
  UNION ALL
  SELECT to_char(r.return_date, 'YYYY-MM'), r.customer_id, l.material_id,
         -l.base_amount, -l.cost_amount
  FROM erp.sales_returns r
  JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
  WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date
), grouped AS (
  SELECT month, customer_id, material_id, SUM(revenue) AS revenue, SUM(cost) AS cost
  FROM lines
  GROUP BY month, customer_id, material_id
)
SELECT g.month, p.code, m.code,
       round(g.revenue, 4)::text, round(g.cost, 4)::text,
       round(g.revenue - g.cost, 4)::text
FROM grouped g
JOIN erp.partners p ON p.tenant_id = $1 AND p.id = g.customer_id
JOIN erp.materials m ON m.tenant_id = $1 AND m.id = g.material_id
ORDER BY g.month, p.code, m.code, g.customer_id, g.material_id`, tenantID, salesStart, salesEnd)
		type stage4FExpectedGrossProfit struct {
			revenue decimal.Decimal
			cost    decimal.Decimal
			gross   decimal.Decimal
		}
		expectedGP := make(map[string]stage4FExpectedGrossProfit, len(gpExpectedRows))
		for _, row := range gpExpectedRows {
			key := row[0] + "|" + row[1] + "|" + row[2]
			expectedGP[key] = stage4FExpectedGrossProfit{
				revenue: stage4FParseDecimalString(t, row[3], "gross profit row revenue"),
				cost:    stage4FParseDecimalString(t, row[4], "gross profit row cost"),
				gross:   stage4FParseDecimalString(t, row[5], "gross profit row gross"),
			}
		}
		if len(expectedGP) != len(gpItems) {
			t.Fatalf("sales-gross-profit rows = %d, SQL grouped rows = %d", len(gpItems), len(expectedGP))
		}
		seenGP := make(map[string]bool, len(gpItems))
		rowRevenueSum, rowCostSum := decimal.Zero, decimal.Zero
		for _, item := range gpItems {
			key := text(item, "month") + "|" + text(item, "customer_code") + "|" + text(item, "material_code")
			expected, ok := expectedGP[key]
			if !ok {
				t.Fatalf("sales-gross-profit row %s not found in SQL grouped expectations", key)
			}
			if seenGP[key] {
				t.Fatalf("sales-gross-profit returned duplicate grouped row %s", key)
			}
			seenGP[key] = true
			revenue := stage4FDecimal(t, item, "net_revenue_base")
			cost := stage4FDecimal(t, item, "cost_base")
			gross := stage4FDecimal(t, item, "gross_profit_base")
			stage4FRequireDecimalEqual(t, "sales-gross-profit row "+key+" revenue vs SQL", revenue, expected.revenue)
			stage4FRequireDecimalEqual(t, "sales-gross-profit row "+key+" cost vs SQL", cost, expected.cost)
			stage4FRequireDecimalEqual(t, "sales-gross-profit row "+key+" gross vs SQL", gross, expected.gross)
			stage4FRequireDecimalEqual(t, "sales-gross-profit row gross", gross, revenue.Sub(cost))
			wantMargin := stage4FMarginPercent(revenue, gross)
			if got := stage4FDecimal(t, item, "gross_margin_pct").StringFixed(2); got != wantMargin {
				t.Fatalf("sales-gross-profit row margin = %s, want %s", got, wantMargin)
			}
			rowRevenueSum = rowRevenueSum.Add(revenue)
			rowCostSum = rowCostSum.Add(cost)
			target, params := stage4FDrilldown(t, item)
			if target != "sales-detail" {
				t.Fatalf("sales-gross-profit drilldown = %q, want sales-detail", target)
			}
			start, end := stage4FMonthRange(t, text(item, "month"))
			if params["start_date"] != start || params["end_date"] != end || params["customer_id"] == "" || params["material_id"] == "" {
				t.Fatalf("sales-gross-profit drilldown params = %v", params)
			}
		}
		if len(seenGP) != len(expectedGP) {
			t.Fatalf("sales-gross-profit matched rows = %d, want %d", len(seenGP), len(expectedGP))
		}
		stage4FRequireDecimalEqual(t, "sales-gross-profit row revenue sum", rowRevenueSum, stage4FDecimal(t, gpTotals, "net_revenue_base"))
		stage4FRequireDecimalEqual(t, "sales-gross-profit row cost sum", rowCostSum, stage4FDecimal(t, gpTotals, "cost_base"))

		// (b) Purchase
		pSumItems, pSumRes := stage4FFetchAll(t, admin, "purchase-summary",
			stage4FParams("start_date", purchaseStart, "end_date", purchaseEnd))
		pSumTotals := stage4FTotals(t, pSumRes)
		if len(pSumItems) == 0 {
			t.Fatal("purchase-summary returned no rows")
		}
		if total := stage4BInt(t, pSumRes, "total"); total != len(pSumItems) {
			t.Fatalf("purchase-summary total = %d, len(items) = %d", total, len(pSumItems))
		}
		pExpected := stage4FQueryRow(t, db, `
SELECT
  (SELECT count(DISTINCT pr.id) FROM erp.purchase_receipts pr
     JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
     WHERE pr.tenant_id = $1 AND pr.status = 'posted' AND pr.receipt_date BETWEEN $2::date AND $3::date),
  COALESCE((SELECT round(SUM(l.base_amount), 4)::text FROM erp.purchase_receipts pr
     JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
     WHERE pr.tenant_id = $1 AND pr.status = 'posted' AND pr.receipt_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_tax_amount), 4)::text FROM erp.purchase_receipts pr
     JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
     WHERE pr.tenant_id = $1 AND pr.status = 'posted' AND pr.receipt_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_gross_amount), 4)::text FROM erp.purchase_receipts pr
     JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
     WHERE pr.tenant_id = $1 AND pr.status = 'posted' AND pr.receipt_date BETWEEN $2::date AND $3::date), '0'),
  (SELECT count(DISTINCT r.id) FROM erp.purchase_returns r
     JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date),
  COALESCE((SELECT round(SUM(l.base_amount), 4)::text FROM erp.purchase_returns r
     JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_tax_amount), 4)::text FROM erp.purchase_returns r
     JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date), '0'),
  COALESCE((SELECT round(SUM(l.base_gross_amount), 4)::text FROM erp.purchase_returns r
     JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date), '0')
`, tenantID, purchaseStart, purchaseEnd)
		wantReceiptCount := stage4FAtoi(t, pExpected[0], "purchase receipt_count")
		wantPReturnCount := stage4FAtoi(t, pExpected[4], "purchase return_count")
		wantReceiptNet := stage4FParseDecimalString(t, pExpected[1], "purchase receipt net")
		wantReceiptTax := stage4FParseDecimalString(t, pExpected[2], "purchase receipt tax")
		wantReceiptTotal := stage4FParseDecimalString(t, pExpected[3], "purchase receipt total")
		wantPReturnNet := stage4FParseDecimalString(t, pExpected[5], "purchase return net")
		wantPReturnTax := stage4FParseDecimalString(t, pExpected[6], "purchase return tax")
		wantPReturnTotal := stage4FParseDecimalString(t, pExpected[7], "purchase return total")
		if wantPReturnCount <= 0 || !wantPReturnNet.IsPositive() {
			t.Fatalf("purchase-summary return fixture not reflected: return_count=%d return_base_net=%s", wantPReturnCount, wantPReturnNet.String())
		}
		pReturnLineAgg := stage4FQueryRow(t, db, `
SELECT round(COALESCE(SUM(l.base_amount), 0), 4)::text,
       round(COALESCE(SUM(l.cost_amount), 0), 4)::text
FROM erp.purchase_returns r
JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date`,
			tenantID, purchaseStart, purchaseEnd)
		wantPReturnCost := stage4FParseDecimalString(t, pReturnLineAgg[1], "purchase return cost_amount")
		if !wantPReturnCost.IsPositive() {
			t.Fatalf("purchase return line cost_amount = %s, want >0", wantPReturnCost.String())
		}
		if got := stage4BInt(t, pSumTotals, "receipt_count"); got != wantReceiptCount {
			t.Fatalf("purchase-summary receipt_count = %d, want %d", got, wantReceiptCount)
		}
		if got := stage4BInt(t, pSumTotals, "return_count"); got != wantPReturnCount {
			t.Fatalf("purchase-summary return_count = %d, want %d", got, wantPReturnCount)
		}
		stage4FRequireDecimalEqual(t, "purchase-summary receipt_base_net", stage4FDecimal(t, pSumTotals, "receipt_base_net"), wantReceiptNet)
		stage4FRequireDecimalEqual(t, "purchase-summary receipt_base_tax", stage4FDecimal(t, pSumTotals, "receipt_base_tax"), wantReceiptTax)
		stage4FRequireDecimalEqual(t, "purchase-summary receipt_base_total", stage4FDecimal(t, pSumTotals, "receipt_base_total"), wantReceiptTotal)
		stage4FRequireDecimalEqual(t, "purchase-summary return_base_net", stage4FDecimal(t, pSumTotals, "return_base_net"), wantPReturnNet)
		stage4FRequireDecimalEqual(t, "purchase-summary return_base_tax", stage4FDecimal(t, pSumTotals, "return_base_tax"), wantPReturnTax)
		stage4FRequireDecimalEqual(t, "purchase-summary return_base_total", stage4FDecimal(t, pSumTotals, "return_base_total"), wantPReturnTotal)
		stage4FRequireDecimalEqual(t, "purchase-summary net_purchase_base", stage4FDecimal(t, pSumTotals, "net_purchase_base"), wantReceiptNet.Sub(wantPReturnNet))
		if got := stage4BInt(t, pSumTotals, "return_count"); got <= 0 {
			t.Fatalf("purchase-summary totals.return_count = %d, want >0", got)
		}
		if got := stage4FDecimal(t, pSumTotals, "return_base_net"); !got.IsPositive() {
			t.Fatalf("purchase-summary totals.return_base_net = %s, want >0", got.String())
		}
		for _, item := range pSumItems {
			stage4FRequireDecimalEqual(t, "purchase-summary row net_purchase_base",
				stage4FDecimal(t, item, "net_purchase_base"),
				stage4FDecimal(t, item, "receipt_base_net").Sub(stage4FDecimal(t, item, "return_base_net")))
		}
		for _, purchaseRow := range pSumItems {
			pDrillKey, pDrillParams := stage4FDrilldown(t, purchaseRow)
			if pDrillKey != "purchase-detail" {
				t.Fatalf("purchase-summary drilldown = %q, want purchase-detail", pDrillKey)
			}
			pStart, pEnd := stage4FMonthRange(t, text(purchaseRow, "month"))
			if pDrillParams["start_date"] != pStart || pDrillParams["end_date"] != pEnd || pDrillParams["supplier_id"] == "" {
				t.Fatalf("purchase-summary drilldown params = %v", pDrillParams)
			}
			pDrillItems, _ := stage4FFetchAll(t, admin, pDrillKey, stage4FParamsFromMap(pDrillParams))
			if len(pDrillItems) == 0 {
				t.Fatalf("purchase-summary drilldown for %s/%s returned no detail rows", text(purchaseRow, "month"), text(purchaseRow, "supplier_code"))
			}
			pDrillReceiptNet, pDrillReturnNet := decimal.Zero, decimal.Zero
			for _, item := range pDrillItems {
				switch text(item, "doc_type") {
				case "receipt":
					pDrillReceiptNet = pDrillReceiptNet.Add(stage4FDecimal(t, item, "base_net"))
				case "return":
					pDrillReturnNet = pDrillReturnNet.Add(stage4FDecimal(t, item, "base_net"))
				default:
					t.Fatalf("purchase drilldown unexpected doc_type %q", text(item, "doc_type"))
				}
			}
			stage4FRequireDecimalEqual(t, "purchase-summary drilldown receipt base_net", pDrillReceiptNet, stage4FDecimal(t, purchaseRow, "receipt_base_net"))
			stage4FRequireDecimalEqual(t, "purchase-summary drilldown return base_net", pDrillReturnNet, stage4FDecimal(t, purchaseRow, "return_base_net"))
		}

		pDetailItems, pDetailRes := stage4FFetchAll(t, admin, "purchase-detail",
			stage4FParams("start_date", purchaseStart, "end_date", purchaseEnd))
		pDetailTotals := stage4FTotals(t, pDetailRes)
		pDetailCount := stage4FQueryInt(t, db, `
SELECT (
  (SELECT count(*) FROM erp.purchase_receipts pr
     JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
     WHERE pr.tenant_id = $1 AND pr.status = 'posted' AND pr.receipt_date BETWEEN $2::date AND $3::date)
  + (SELECT count(*) FROM erp.purchase_returns r
     JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
     WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date)
)::int`, tenantID, purchaseStart, purchaseEnd)
		if total := stage4BInt(t, pDetailRes, "total"); total != pDetailCount || len(pDetailItems) != pDetailCount {
			t.Fatalf("purchase-detail total=%d len=%d, want %d", total, len(pDetailItems), pDetailCount)
		}
		pDetailExpected := stage4FQueryRow(t, db, `
WITH lines AS (
  SELECT l.quantity, l.base_amount AS base_net, l.base_tax_amount AS base_tax,
         l.base_gross_amount AS base_gross, l.base_amount AS cost_amount
  FROM erp.purchase_receipts pr
  JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
  WHERE pr.tenant_id = $1 AND pr.status = 'posted' AND pr.receipt_date BETWEEN $2::date AND $3::date
  UNION ALL
  SELECT l.quantity, l.base_amount, l.base_tax_amount, l.base_gross_amount, l.cost_amount
  FROM erp.purchase_returns r
  JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
  WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date
)
SELECT round(COALESCE(SUM(quantity), 0), 6)::text,
       round(COALESCE(SUM(base_net), 0), 4)::text,
       round(COALESCE(SUM(base_tax), 0), 4)::text,
       round(COALESCE(SUM(base_gross), 0), 4)::text,
       round(COALESCE(SUM(cost_amount), 0), 4)::text
FROM lines`, tenantID, purchaseStart, purchaseEnd)
		for i, key := range []string{"quantity", "base_net", "base_tax", "base_gross", "cost_amount"} {
			stage4FRequireDecimalEqual(t, "purchase-detail totals."+key,
				stage4FDecimal(t, pDetailTotals, key),
				stage4FParseDecimalString(t, pDetailExpected[i], "purchase-detail expected "+key))
		}
		for _, item := range pDetailItems {
			if _, hasDrilldown := item["drilldown"]; hasDrilldown {
				t.Fatalf("purchase-detail row should not have drilldown: %v", item)
			}
			docType := text(item, "doc_type")
			if docType != "receipt" && docType != "return" {
				t.Fatalf("purchase-detail unexpected doc_type %q", docType)
			}
		}
		pReceiptCount := stage4FQueryInt(t, db, `
SELECT count(*)::int FROM erp.purchase_receipts pr
JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
WHERE pr.tenant_id = $1 AND pr.status = 'posted' AND pr.receipt_date BETWEEN $2::date AND $3::date`, tenantID, purchaseStart, purchaseEnd)
		pReturnCount := stage4FQueryInt(t, db, `
SELECT count(*)::int FROM erp.purchase_returns r
JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
WHERE r.tenant_id = $1 AND r.status = 'posted' AND r.return_date BETWEEN $2::date AND $3::date`, tenantID, purchaseStart, purchaseEnd)
		pReceiptItems, pReceiptRes := stage4FFetchAll(t, admin, "purchase-detail",
			stage4FParams("start_date", purchaseStart, "end_date", purchaseEnd, "doc_type", "receipt"))
		if total := stage4BInt(t, pReceiptRes, "total"); total != pReceiptCount || len(pReceiptItems) != pReceiptCount {
			t.Fatalf("purchase-detail doc_type=receipt total=%d len=%d, want %d", total, len(pReceiptItems), pReceiptCount)
		}
		for _, item := range pReceiptItems {
			if text(item, "doc_type") != "receipt" {
				t.Fatalf("purchase-detail doc_type=receipt returned %q", text(item, "doc_type"))
			}
		}
		pReturnItems, pReturnRes := stage4FFetchAll(t, admin, "purchase-detail",
			stage4FParams("start_date", purchaseStart, "end_date", purchaseEnd, "doc_type", "return"))
		if pReturnCount <= 0 || len(pReturnItems) == 0 {
			t.Fatalf("purchase-detail doc_type=return rows = %d (total sql %d), want >0 return fixture rows", len(pReturnItems), pReturnCount)
		}
		if total := stage4BInt(t, pReturnRes, "total"); total != pReturnCount || len(pReturnItems) != pReturnCount {
			t.Fatalf("purchase-detail doc_type=return total=%d len=%d, want %d", total, len(pReturnItems), pReturnCount)
		}
		positiveReturnCost := false
		for _, item := range pReturnItems {
			if text(item, "doc_type") != "return" {
				t.Fatalf("purchase-detail doc_type=return returned %q", text(item, "doc_type"))
			}
			cost := stage4FDecimal(t, item, "cost_amount")
			if cost.IsNegative() {
				t.Fatalf("purchase-detail doc_type=return cost_amount = %s, want >= 0", cost.String())
			}
			if cost.IsPositive() {
				positiveReturnCost = true
			}
		}
		if !positiveReturnCost {
			t.Fatal("purchase-detail doc_type=return has no positive cost_amount row for fixture return")
		}

		// (c) Inventory
		balanceItems, balanceRes := stage4FFetchAll(t, admin, "inventory-balance", nil)
		balanceTotals := stage4FTotals(t, balanceRes)
		balanceExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(on_hand), 0), 6)::text,
       round(COALESCE(SUM(reserved), 0), 6)::text,
       round(COALESCE(SUM(available), 0), 6)::text,
       round(COALESCE(SUM(round(on_hand * avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances WHERE tenant_id = $1`, tenantID)
		if total := stage4BInt(t, balanceRes, "total"); total != stage4FAtoi(t, balanceExpected[0], "balance count") || len(balanceItems) != total {
			t.Fatalf("inventory-balance total=%d len=%d, want %s", total, len(balanceItems), balanceExpected[0])
		}
		for i, key := range []string{"on_hand", "reserved", "available", "inventory_value"} {
			stage4FRequireDecimalEqual(t, "inventory-balance totals."+key,
				stage4FDecimal(t, balanceTotals, key),
				stage4FParseDecimalString(t, balanceExpected[i+1], "inventory-balance expected "+key))
		}
		for _, item := range balanceItems {
			onHand := stage4FDecimal(t, item, "on_hand")
			avgCost := stage4FDecimal(t, item, "avg_cost")
			stage4FRequireDecimalEqual(t, "inventory-balance row inventory_value",
				stage4FDecimal(t, item, "inventory_value"), onHand.Mul(avgCost).Round(4))
		}

		txItems, txRes := stage4FFetchAll(t, admin, "inventory-transactions", nil)
		txTotals := stage4FTotals(t, txRes)
		txExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(quantity), 0), 6)::text,
       round(COALESCE(SUM(amount), 0), 4)::text
FROM erp.inventory_transactions WHERE tenant_id = $1`, tenantID)
		if total := stage4BInt(t, txRes, "total"); total != stage4FAtoi(t, txExpected[0], "transaction count") || len(txItems) != total {
			t.Fatalf("inventory-transactions total=%d len=%d, want %s", total, len(txItems), txExpected[0])
		}
		stage4FRequireDecimalEqual(t, "inventory-transactions totals.quantity",
			stage4FDecimal(t, txTotals, "quantity"), stage4FParseDecimalString(t, txExpected[1], "tx quantity"))
		stage4FRequireDecimalEqual(t, "inventory-transactions totals.amount",
			stage4FDecimal(t, txTotals, "amount"), stage4FParseDecimalString(t, txExpected[2], "tx amount"))
		sqlTxKeys := stage4FQueryColumn(t, db, `
SELECT t.biz_code || '|' || t.direction || '|' || w.code || '|' || m.code || '|' ||
       round(t.quantity, 6)::text || '|' || round(t.unit_cost, 6)::text || '|' ||
       round(t.amount, 4)::text
FROM erp.inventory_transactions t
JOIN erp.materials m ON m.tenant_id = t.tenant_id AND m.id = t.material_id
JOIN erp.warehouses w ON w.tenant_id = t.tenant_id AND w.id = t.warehouse_id
WHERE t.tenant_id = $1`, tenantID)
		sqlTxKeyCounts := make(map[string]int, len(sqlTxKeys))
		for _, key := range sqlTxKeys {
			sqlTxKeyCounts[key]++
		}
		if len(sqlTxKeys) != len(txItems) {
			t.Fatalf("sql inventory transaction tuples = %d, api items = %d", len(sqlTxKeys), len(txItems))
		}
		for _, item := range txItems {
			key := text(item, "biz_code") + "|" + text(item, "direction") + "|" + text(item, "warehouse_code") + "|" +
				text(item, "material_code") + "|" + text(item, "quantity") + "|" +
				text(item, "unit_cost") + "|" + text(item, "amount")
			if sqlTxKeyCounts[key] == 0 {
				t.Fatalf("inventory-transactions row not found in SQL: %s", key)
			}
			sqlTxKeyCounts[key]--
		}

		agingItems, agingRes := stage4FFetchAll(t, admin, "inventory-aging", stage4FParams("as_of", today))
		agingTotals := stage4FTotals(t, agingRes)
		stage4FRequireDecimalEqual(t, "inventory-aging totals.on_hand vs balance",
			stage4FDecimal(t, agingTotals, "on_hand"), stage4FDecimal(t, balanceTotals, "on_hand"))
		stage4FRequireDecimalEqual(t, "inventory-aging totals.inventory_value vs balance",
			stage4FDecimal(t, agingTotals, "inventory_value"), stage4FDecimal(t, balanceTotals, "inventory_value"))
		hasBatch, hasFallback := false, false
		var batchAging, fallbackAging map[string]any
		agingOnHandSum, agingValueSum := decimal.Zero, decimal.Zero
		bucketCounts := map[string]int{"0-30": 0, "31-60": 0, "61-90": 0, "90+": 0}
		for _, item := range agingItems {
			if text(item, "batch_no") != "" {
				hasBatch = true
				if batchAging == nil {
					batchAging = item
				}
			} else {
				hasFallback = true
				if fallbackAging == nil {
					fallbackAging = item
				}
			}
			ageDays := stage4BInt(t, item, "age_days")
			if ageDays < 0 {
				t.Fatalf("inventory-aging age_days = %d, want >= 0", ageDays)
			}
			wantBucket := "90+"
			switch {
			case ageDays <= 30:
				wantBucket = "0-30"
			case ageDays <= 60:
				wantBucket = "31-60"
			case ageDays <= 90:
				wantBucket = "61-90"
			}
			if got := text(item, "bucket"); got != wantBucket {
				t.Fatalf("inventory-aging bucket = %q for age_days=%d, want %q", got, ageDays, wantBucket)
			}
			bucketCounts[wantBucket]++
			target, params := stage4FDrilldown(t, item)
			if target != "inventory-transactions" || params["warehouse_id"] == "" || params["material_id"] == "" {
				t.Fatalf("inventory-aging drilldown = %q %v", target, params)
			}
			agingOnHandSum = agingOnHandSum.Add(stage4FDecimal(t, item, "on_hand"))
			agingValueSum = agingValueSum.Add(stage4FDecimal(t, item, "inventory_value"))
		}
		if !hasBatch {
			t.Fatalf("inventory-aging missing batch rows (batch fixture %s)", batchNo)
		}
		if !hasFallback {
			t.Fatal("inventory-aging missing non-batch fallback rows")
		}
		_, fallbackParams := stage4FDrilldown(t, fallbackAging)
		sqlFallbackReceipt := stage4FQueryString(t, db, `
SELECT to_char(COALESCE(
    (SELECT MAX(t.occurred_at)::date
     FROM erp.inventory_transactions t
     WHERE t.tenant_id = $1 AND t.warehouse_id = $2::uuid AND t.material_id = $3::uuid
       AND t.direction = 'in'),
    ib.updated_at::date
), 'YYYY-MM-DD')
FROM erp.inventory_balances ib
WHERE ib.tenant_id = $1 AND ib.warehouse_id = $2::uuid AND ib.material_id = $3::uuid`,
			tenantID, fallbackParams["warehouse_id"], fallbackParams["material_id"])
		if got := text(fallbackAging, "receipt_date"); got != sqlFallbackReceipt {
			t.Fatalf("inventory-aging fallback receipt_date = %q, want %q", got, sqlFallbackReceipt)
		}
		for _, bucket := range []string{"0-30", "31-60", "61-90", "90+"} {
			if bucketCounts[bucket] == 0 {
				t.Fatalf("inventory-aging bucket %q has no rows (counts=%v)", bucket, bucketCounts)
			}
		}
		stage4FRequireDecimalEqual(t, "inventory-aging row on_hand sum", agingOnHandSum, stage4FDecimal(t, agingTotals, "on_hand"))
		stage4FRequireDecimalEqual(t, "inventory-aging row inventory_value sum", agingValueSum, stage4FDecimal(t, agingTotals, "inventory_value"))
		_, batchParams := stage4FDrilldown(t, batchAging)
		sqlBatchReceipt := stage4FQueryString(t, db, `
SELECT to_char(b.created_at::date, 'YYYY-MM-DD')
FROM erp.inventory_batches b
JOIN erp.inventory_batch_balances bb ON bb.tenant_id = b.tenant_id AND bb.batch_id = b.id
WHERE b.tenant_id = $1 AND b.batch_no = $2
  AND bb.warehouse_id = $3::uuid AND bb.material_id = $4::uuid
LIMIT 1`, tenantID, text(batchAging, "batch_no"), batchParams["warehouse_id"], batchParams["material_id"])
		if got := text(batchAging, "receipt_date"); got != sqlBatchReceipt {
			t.Fatalf("inventory-aging batch receipt_date = %q, want %q", got, sqlBatchReceipt)
		}
		agingFiltered, agingFilteredRes := stage4FFetchAll(t, admin, "inventory-aging",
			stage4FParams("as_of", today, "warehouse_id", batchParams["warehouse_id"], "material_id", batchParams["material_id"]))
		if len(agingFiltered) == 0 {
			t.Fatal("inventory-aging warehouse/material filter returned no rows")
		}
		balanceFiltered, balanceFilteredRes := stage4FFetchAll(t, admin, "inventory-balance",
			stage4FParams("warehouse_id", batchParams["warehouse_id"], "material_id", batchParams["material_id"]))
		if len(balanceFiltered) != 1 {
			t.Fatalf("inventory-balance warehouse/material filter rows = %d, want 1", len(balanceFiltered))
		}
		stage4FRequireDecimalEqual(t, "filtered aging on_hand vs balance",
			stage4FDecimal(t, stage4FTotals(t, agingFilteredRes), "on_hand"),
			stage4FDecimal(t, stage4FTotals(t, balanceFilteredRes), "on_hand"))
		stage4FRequireDecimalEqual(t, "filtered aging inventory_value vs balance",
			stage4FDecimal(t, stage4FTotals(t, agingFilteredRes), "inventory_value"),
			stage4FDecimal(t, stage4FTotals(t, balanceFilteredRes), "inventory_value"))

		// (d) Invoice aging
		agingReports := []struct {
			key         string
			invoiceType string
		}{
			{"ar-aging", "receivable"},
			{"ap-aging", "payable"},
		}
		for _, report := range agingReports {
			items, res := stage4FFetchAll(t, admin, report.key, stage4FParams("as_of", today))
			totals := stage4FTotals(t, res)
			expected := stage4FQueryRow(t, db, `
WITH f AS (
  SELECT i.partner_id,
         (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) AS outstanding,
         ($3::date - i.due_date) AS overdue_days
  FROM erp.finance_invoices i
  WHERE i.tenant_id = $1 AND i.invoice_type = $2 AND i.status IN ('open', 'partially_paid')
    AND i.invoice_date <= $3::date
    AND (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) > 0
)
SELECT count(*)::text,
       count(DISTINCT partner_id)::text,
       round(COALESCE(SUM(outstanding), 0), 4)::text,
       round(COALESCE(SUM(CASE WHEN overdue_days <= 0 THEN outstanding ELSE 0 END), 0), 4)::text,
       round(COALESCE(SUM(CASE WHEN overdue_days BETWEEN 1 AND 30 THEN outstanding ELSE 0 END), 0), 4)::text,
       round(COALESCE(SUM(CASE WHEN overdue_days BETWEEN 31 AND 60 THEN outstanding ELSE 0 END), 0), 4)::text,
       round(COALESCE(SUM(CASE WHEN overdue_days BETWEEN 61 AND 90 THEN outstanding ELSE 0 END), 0), 4)::text,
       round(COALESCE(SUM(CASE WHEN overdue_days > 90 THEN outstanding ELSE 0 END), 0), 4)::text
FROM f`, tenantID, report.invoiceType, today)
			wantInvoices := stage4FAtoi(t, expected[0], report.key+" invoice_count")
			wantPartners := stage4FAtoi(t, expected[1], report.key+" partner_count")
			if len(items) != wantPartners {
				t.Fatalf("%s rows = %d, want %d partners", report.key, len(items), wantPartners)
			}
			if len(items) == 0 {
				t.Fatalf("%s returned no rows", report.key)
			}
			if total := stage4BInt(t, res, "total"); total != wantPartners {
				t.Fatalf("%s total = %d, want %d", report.key, total, wantPartners)
			}
			if got := stage4BInt(t, totals, "invoice_count"); got != wantInvoices {
				t.Fatalf("%s totals.invoice_count = %d, want %d", report.key, got, wantInvoices)
			}
			bucketKeys := []string{"current", "days_1_30", "days_31_60", "days_61_90", "days_90_plus"}
			wantBuckets := make(map[string]decimal.Decimal, len(bucketKeys))
			for i, key := range bucketKeys {
				want := stage4FParseDecimalString(t, expected[3+i], report.key+" "+key)
				wantBuckets[key] = want
				stage4FRequireDecimalEqual(t, report.key+" totals."+key, stage4FDecimal(t, totals, key), want)
			}
			for _, key := range []string{"days_1_30", "days_31_60", "days_61_90", "days_90_plus"} {
				if !wantBuckets[key].IsPositive() {
					t.Fatalf("%s expected bucket %s = %s, want >0 from aging bucket fixture", report.key, key, wantBuckets[key].String())
				}
				if got := stage4FDecimal(t, totals, key); !got.IsPositive() {
					t.Fatalf("%s totals.%s = %s, want >0", report.key, key, got.String())
				}
			}
			wantOutstanding := stage4FParseDecimalString(t, expected[2], report.key+" outstanding")
			stage4FRequireDecimalEqual(t, report.key+" totals.total_outstanding",
				stage4FDecimal(t, totals, "total_outstanding"), wantOutstanding)
			rowInvoices := 0
			rowBuckets := make(map[string]decimal.Decimal, len(bucketKeys))
			rowTotal := decimal.Zero
			for _, item := range items {
				rowInvoices += stage4BInt(t, item, "invoice_count")
				itemTotal := stage4FDecimal(t, item, "total_outstanding")
				rowTotal = rowTotal.Add(itemTotal)
				sum := decimal.Zero
				for _, key := range bucketKeys {
					value := stage4FDecimal(t, item, key)
					sum = sum.Add(value)
					rowBuckets[key] = rowBuckets[key].Add(value)
				}
				stage4FRequireDecimalEqual(t, report.key+" row bucket sum vs total_outstanding", sum, itemTotal)
			}
			if rowInvoices != wantInvoices {
				t.Fatalf("%s row invoice_count sum = %d, want %d", report.key, rowInvoices, wantInvoices)
			}
			stage4FRequireDecimalEqual(t, report.key+" row total_outstanding sum", rowTotal, wantOutstanding)
			for _, key := range bucketKeys {
				stage4FRequireDecimalEqual(t, report.key+" row bucket sum "+key, rowBuckets[key], wantBuckets[key])
			}
			for _, key := range []string{"days_1_30", "days_31_60", "days_61_90", "days_90_plus"} {
				if !rowBuckets[key].IsPositive() {
					t.Fatalf("%s row bucket %s sum = %s, want >0", report.key, key, rowBuckets[key].String())
				}
			}
			sqlPartners := stage4FQueryColumn(t, db, `
SELECT DISTINCT p.code
FROM erp.finance_invoices i
JOIN erp.partners p ON p.tenant_id = i.tenant_id AND p.id = i.partner_id
WHERE i.tenant_id = $1 AND i.invoice_type = $2 AND i.status IN ('open', 'partially_paid')
  AND i.invoice_date <= $3::date
  AND (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) > 0
ORDER BY p.code`, tenantID, report.invoiceType, today)
			itemPartners := make([]string, 0, len(items))
			for _, item := range items {
				itemPartners = append(itemPartners, text(item, "partner_code"))
			}
			if strings.Join(itemPartners, ",") != strings.Join(sqlPartners, ",") {
				t.Fatalf("%s partner codes = %v, want %v", report.key, itemPartners, sqlPartners)
			}
		}

		// (e) Reconciliation
		for _, creditType := range []string{"sales_return", "purchase_return"} {
			creditSum := stage4FParseDecimalString(t, stage4FQueryString(t, db, `
SELECT COALESCE(SUM(base_amount), 0)::text FROM erp.finance_credit_notes
WHERE tenant_id = $1 AND credit_type = $2`, tenantID, creditType), creditType+" credit notes")
			if !creditSum.IsPositive() {
				t.Fatalf("%s credit note sum = %s, want >0 fixture credit note", creditType, creditSum.String())
			}
			refundSum := stage4FParseDecimalString(t, stage4FQueryString(t, db, `
SELECT COALESCE(SUM(rf.base_amount), 0)::text
FROM erp.finance_credit_note_refunds rf
JOIN erp.finance_credit_notes c ON c.tenant_id = rf.tenant_id AND c.id = rf.credit_note_id
WHERE rf.tenant_id = $1 AND rf.status = 'posted' AND c.credit_type = $2`, tenantID, creditType), creditType+" posted refunds")
			if !refundSum.IsPositive() {
				t.Fatalf("%s posted refund sum = %s, want >0 fixture posted refund", creditType, refundSum.String())
			}
		}
		reconData := stage4FMustData(t, admin, "subledger-gl-reconciliation", stage4FParams("as_of", today))
		reconItems := stage4EArrayField(t, reconData, "items")
		if len(reconItems) != 3 {
			t.Fatalf("reconciliation rows = %d, want 3", len(reconItems))
		}
		wantAccounts := []string{"ap", "ar", "inventory"}
		wantCodes := map[string]string{"ap": "2202", "ar": "1122", "inventory": "1405"}
		for i, row := range reconItems {
			account := text(row, "account")
			if account != wantAccounts[i] {
				t.Fatalf("reconciliation row %d account = %q, want %q", i, account, wantAccounts[i])
			}
			for _, field := range []string{"account", "account_code", "account_name", "subledger_amount", "gl_amount", "difference", "status"} {
				if _, ok := row[field]; !ok {
					t.Fatalf("reconciliation row %s missing %s: %v", account, field, row)
				}
			}
			if text(row, "account_code") != wantCodes[account] || text(row, "account_name") == "" {
				t.Fatalf("reconciliation row %s code/name = %q/%q", account, text(row, "account_code"), text(row, "account_name"))
			}
			sub := stage4FDecimal(t, row, "subledger_amount")
			gl := stage4FDecimal(t, row, "gl_amount")
			diff := stage4FDecimal(t, row, "difference")
			stage4FRequireDecimalEqual(t, "reconciliation "+account+" difference", diff, sub.Sub(gl))
			wantStatus := "mismatch"
			if diff.Abs().LessThanOrEqual(decimal.RequireFromString("0.01")) {
				wantStatus = "balanced"
			}
			if got := text(row, "status"); got != wantStatus {
				t.Fatalf("reconciliation %s status = %q, want %q (difference=%s)", account, got, wantStatus, diff)
			}
			expectedSub := stage4FReconSubledger(t, db, tenantID, "", today, account)
			stage4FRequireDecimalEqual(t, "reconciliation "+account+" subledger_amount", sub, expectedSub)
			glExpected := stage4FReconGL(t, db, tenantID, "", today, account, wantCodes[account])
			stage4FRequireDecimalEqual(t, "reconciliation "+account+" gl_amount SQL", gl, glExpected)
			// Inventory GL is cumulative over all posted/reversed vouchers regardless of
			// voucher_date (spec §3.2.10), so compare it with a far-future trial balance
			// rather than the as_of cut-off used by AR/AP. Other suites may leave
			// future-dated vouchers in the shared clean database.
			trialAsOf := today
			if account == "inventory" {
				trialAsOf = "2099-12-31"
			}
			trialClosing := stage4FFindTrialBalanceClosing(t, admin, trialAsOf, wantCodes[account])
			wantTrial := trialClosing
			if account == "ap" {
				wantTrial = trialClosing.Neg()
			}
			stage4FRequireDecimalEqual(t, "reconciliation "+account+" gl_amount trial balance", gl, wantTrial)
			target, params := stage4FDrilldown(t, row)
			switch account {
			case "ar":
				if target != "ar-aging" || params["as_of"] != today {
					t.Fatalf("reconciliation ar drilldown = %q %v", target, params)
				}
			case "ap":
				if target != "ap-aging" || params["as_of"] != today {
					t.Fatalf("reconciliation ap drilldown = %q %v", target, params)
				}
			case "inventory":
				if target != "inventory-balance" {
					t.Fatalf("reconciliation inventory drilldown = %q", target)
				}
			}
			targetData := stage4FMustData(t, admin, target, stage4FParamsFromMap(params))
			if text(targetData, "report_key") != target {
				t.Fatalf("reconciliation drilldown target report_key = %q, want %q", text(targetData, "report_key"), target)
			}
		}
	})

	t.Run("field_permissions_mask_and_deny_api_and_exports", func(t *testing.T) {
		const (
			roleCode     = "stage4f_field_role"
			username     = "stage4f_field_user"
			userPassword = "Demo@123456"
		)
		roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4F field role")
		userID := stage4EEnsureUser(t, admin, username, "Stage 4F Field User", eastID, []string{roleID}, userPassword)
		stage4ESetRolePermissions(t, admin, roleID, []string{"report.read", "report.export"})
		cleanup := func() {
			stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
		}
		cleanup()
		t.Cleanup(cleanup)

		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.balance", "avg_cost", "mask", false)
		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "unit_cost", "mask", false)
		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "amount", "deny", false)
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "total_amount", "mask", false)

		limited := newClient(t).login(username, userPassword)

		// Metadata visibility
		balanceMeta, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/inventory-balance", nil, http.StatusOK)
		balanceKeys := stage4FMetaColumnKeys(t, balanceMeta)
		if !balanceKeys["avg_cost"] || !balanceKeys["inventory_value"] {
			t.Fatalf("limited inventory-balance columns missing protected columns: %v", balanceKeys)
		}
		if !stage4BBool(t, balanceMeta, "exportable") {
			t.Fatal("limited inventory-balance exportable = false, want true")
		}
		salesDetailMeta, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/sales-detail", nil, http.StatusOK)
		salesDetailKeys := stage4FMetaColumnKeys(t, salesDetailMeta)
		if !salesDetailKeys["unit_cost"] || salesDetailKeys["cost_amount"] {
			t.Fatalf("limited sales-detail columns = %v, want unit_cost present and cost_amount absent", salesDetailKeys)
		}
		gpMeta, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/sales-gross-profit", nil, http.StatusOK)
		gpKeys := stage4FMetaColumnKeys(t, gpMeta)
		if gpKeys["cost_base"] || gpKeys["gross_profit_base"] || gpKeys["gross_margin_pct"] || !gpKeys["net_revenue_base"] {
			t.Fatalf("limited sales-gross-profit columns = %v", gpKeys)
		}
		txMeta, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/inventory-transactions", nil, http.StatusOK)
		txKeys := stage4FMetaColumnKeys(t, txMeta)
		if !txKeys["unit_cost"] || txKeys["amount"] {
			t.Fatalf("limited inventory-transactions columns = %v, want unit_cost present and amount absent", txKeys)
		}
		arMeta, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/ar-aging", nil, http.StatusOK)
		arKeys := stage4FMetaColumnKeys(t, arMeta)
		for _, key := range []string{"current", "days_1_30", "days_31_60", "days_61_90", "days_90_plus", "total_outstanding"} {
			if !arKeys[key] {
				t.Fatalf("limited ar-aging columns missing %s: %v", key, arKeys)
			}
		}
		reconMeta, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/subledger-gl-reconciliation", nil, http.StatusOK)
		reconKeys := stage4FMetaColumnKeys(t, reconMeta)
		for _, key := range []string{"subledger_amount", "gl_amount", "difference", "status"} {
			if !reconKeys[key] {
				t.Fatalf("limited reconciliation columns missing %s: %v", key, reconKeys)
			}
		}

		// API rows and totals
		balanceItems, balanceRes := stage4FFetchAll(t, limited, "inventory-balance", nil)
		if len(balanceItems) == 0 {
			t.Fatal("limited inventory-balance returned no rows for DEPT-EAST")
		}
		balanceDataColumns := stage4FMetaColumnKeys(t, balanceRes)
		if !balanceDataColumns["avg_cost"] || !balanceDataColumns["inventory_value"] {
			t.Fatalf("limited inventory-balance data.columns missing protected columns: %v", balanceDataColumns)
		}
		balanceTotals := stage4FTotals(t, balanceRes)
		for _, item := range balanceItems {
			if text(item, "avg_cost") != "***" || text(item, "inventory_value") != "***" {
				t.Fatalf("limited inventory-balance item not masked: %v", item)
			}
			if _, ok := item["on_hand"].(string); !ok {
				t.Fatalf("limited inventory-balance on_hand = %v, want numeric string", item["on_hand"])
			}
			_ = stage4FDecimal(t, item, "on_hand")
		}
		if text(balanceTotals, "inventory_value") != "***" {
			t.Fatalf("limited inventory-balance totals.inventory_value = %v, want ***", balanceTotals["inventory_value"])
		}
		stage4ERequireAbsent(t, balanceTotals, "avg_cost")
		_ = stage4FDecimal(t, balanceTotals, "on_hand")

		txItems, txRes := stage4FFetchAll(t, limited, "inventory-transactions", nil)
		if len(txItems) == 0 {
			t.Fatal("limited inventory-transactions returned no rows for DEPT-EAST")
		}
		txDataColumns := stage4FMetaColumnKeys(t, txRes)
		if !txDataColumns["unit_cost"] || txDataColumns["amount"] {
			t.Fatalf("limited inventory-transactions data.columns = %v, want unit_cost present and amount absent", txDataColumns)
		}
		txTotals := stage4FTotals(t, txRes)
		for _, item := range txItems {
			if text(item, "unit_cost") != "***" {
				t.Fatalf("limited inventory-transactions unit_cost = %v, want ***", item["unit_cost"])
			}
			stage4ERequireAbsent(t, item, "amount")
		}
		stage4ERequireAbsent(t, txTotals, "unit_cost", "amount")
		_ = stage4FDecimal(t, txTotals, "quantity")

		salesDetailItems, salesDetailRes := stage4FFetchAll(t, limited, "sales-detail", nil)
		if len(salesDetailItems) == 0 {
			t.Fatal("limited sales-detail returned no rows for DEPT-EAST")
		}
		sdDataColumns := stage4FMetaColumnKeys(t, salesDetailRes)
		if !sdDataColumns["unit_cost"] || sdDataColumns["cost_amount"] {
			t.Fatalf("limited sales-detail data.columns = %v, want unit_cost present and cost_amount absent", sdDataColumns)
		}
		sdTotals := stage4FTotals(t, salesDetailRes)
		for _, item := range salesDetailItems {
			if text(item, "unit_cost") != "***" {
				t.Fatalf("limited sales-detail unit_cost = %v, want ***", item["unit_cost"])
			}
			stage4ERequireAbsent(t, item, "cost_amount")
		}
		stage4ERequireAbsent(t, sdTotals, "cost_amount")

		gpItems, gpRes := stage4FFetchAll(t, limited, "sales-gross-profit", nil)
		if len(gpItems) == 0 {
			t.Fatal("limited sales-gross-profit returned no rows for DEPT-EAST")
		}
		gpDataColumns := stage4FMetaColumnKeys(t, gpRes)
		if gpDataColumns["cost_base"] || gpDataColumns["gross_profit_base"] || gpDataColumns["gross_margin_pct"] || !gpDataColumns["net_revenue_base"] {
			t.Fatalf("limited sales-gross-profit data.columns = %v", gpDataColumns)
		}
		gpTotals := stage4FTotals(t, gpRes)
		for _, item := range gpItems {
			stage4ERequireAbsent(t, item, "cost_base", "gross_profit_base", "gross_margin_pct")
		}
		stage4ERequireAbsent(t, gpTotals, "cost_base", "gross_profit_base", "gross_margin_pct")
		stage4ERequirePresent(t, gpTotals, "net_revenue_base")

		arItems, arRes := stage4FFetchAll(t, limited, "ar-aging", nil)
		if len(arItems) == 0 {
			t.Fatal("limited ar-aging returned no rows for DEPT-EAST")
		}
		arTotals := stage4FTotals(t, arRes)
		arProtected := []string{"current", "days_1_30", "days_31_60", "days_61_90", "days_90_plus", "total_outstanding"}
		for _, item := range arItems {
			for _, key := range arProtected {
				if text(item, key) != "***" {
					t.Fatalf("limited ar-aging %s = %v, want ***", key, item[key])
				}
			}
			_ = stage4BInt(t, item, "invoice_count")
		}
		for _, key := range arProtected {
			if text(arTotals, key) != "***" {
				t.Fatalf("limited ar-aging totals.%s = %v, want ***", key, arTotals[key])
			}
		}
		_ = stage4BInt(t, arTotals, "invoice_count")

		reconItems, _ := stage4FFetchAll(t, limited, "subledger-gl-reconciliation", nil)
		if len(reconItems) != 3 {
			t.Fatalf("limited reconciliation rows = %d, want 3", len(reconItems))
		}
		reconProtected := []string{"subledger_amount", "gl_amount", "difference", "status"}
		for _, item := range reconItems {
			if text(item, "account") == "" || text(item, "account_code") == "" || text(item, "account_name") == "" {
				t.Fatalf("limited reconciliation row missing account columns: %v", item)
			}
			for _, key := range reconProtected {
				if text(item, key) != "***" {
					t.Fatalf("limited reconciliation %s %s = %v, want ***", text(item, "account"), key, item[key])
				}
			}
		}

		// Exports
		balanceCSV, balanceHeaders := stage4FDownload(t, limited, "/reports/inventory-balance/export?format=csv")
		if contentType := balanceHeaders.Get("Content-Type"); !strings.HasPrefix(contentType, "text/csv") {
			t.Fatalf("limited inventory-balance CSV Content-Type = %q", contentType)
		}
		disposition := balanceHeaders.Get("Content-Disposition")
		if !strings.Contains(disposition, "report-inventory-balance-") || !strings.Contains(disposition, ".csv") {
			t.Fatalf("limited inventory-balance CSV Content-Disposition = %q", disposition)
		}
		if balanceHeaders.Get("X-Permission-Version") == "" {
			t.Fatal("limited inventory-balance CSV missing X-Permission-Version")
		}
		balanceRecords := stage4FParseCSV(t, balanceCSV)
		stage4FAssertTableExport(t, "limited inventory-balance", stage4FMetaColumns(t, balanceMeta),
			balanceItems, balanceTotals, balanceRecords)
		avgCostCol := stage4FHeaderIndex(t, balanceRecords[0], "平均成本")
		valueCol := stage4FHeaderIndex(t, balanceRecords[0], "库存价值")
		if len(balanceRecords) != len(balanceItems)+2 {
			t.Fatalf("limited inventory-balance CSV rows = %d, want %d", len(balanceRecords), len(balanceItems)+2)
		}
		for _, row := range balanceRecords[1 : len(balanceRecords)-1] {
			if row[avgCostCol] != "***" || row[valueCol] != "***" {
				t.Fatalf("limited inventory-balance CSV row not masked: %v", row)
			}
		}
		if got := balanceRecords[len(balanceRecords)-1][valueCol]; got != "***" {
			t.Fatalf("limited inventory-balance CSV totals inventory_value = %q, want ***", got)
		}
		if got := balanceRecords[len(balanceRecords)-1][avgCostCol]; got != "" {
			t.Fatalf("limited inventory-balance CSV totals avg_cost = %q, want empty", got)
		}

		salesDetailCSV, _ := stage4FDownload(t, limited, "/reports/sales-detail/export?format=csv")
		salesDetailRecords := stage4FParseCSV(t, salesDetailCSV)
		stage4FAssertTableExport(t, "limited sales-detail", stage4FMetaColumns(t, salesDetailMeta),
			salesDetailItems, sdTotals, salesDetailRecords)
		salesDetailHeader := salesDetailRecords[0]
		for _, title := range salesDetailHeader {
			if title == "成本金额" {
				t.Fatal("limited sales-detail CSV header should not contain 成本金额")
			}
		}
		unitCostCol := stage4FHeaderIndex(t, salesDetailHeader, "单位成本")
		for _, row := range salesDetailRecords[1 : len(salesDetailRecords)-1] {
			if row[unitCostCol] != "***" {
				t.Fatalf("limited sales-detail CSV unit_cost row = %q, want ***", row[unitCostCol])
			}
		}
		if got := salesDetailRecords[len(salesDetailRecords)-1][unitCostCol]; got != "" {
			t.Fatalf("limited sales-detail CSV totals unit_cost = %q, want empty", got)
		}

		gpCSV, _ := stage4FDownload(t, limited, "/reports/sales-gross-profit/export?format=csv")
		gpRecords := stage4FParseCSV(t, gpCSV)
		stage4FAssertTableExport(t, "limited sales-gross-profit", stage4FMetaColumns(t, gpMeta),
			gpItems, gpTotals, gpRecords)
		wantGPHeader := []string{"月份", "客户编码", "客户名称", "物料编码", "物料名称", "净收入"}
		if len(gpRecords[0]) != len(wantGPHeader) {
			t.Fatalf("limited sales-gross-profit CSV header = %v, want %v", gpRecords[0], wantGPHeader)
		}
		for i, title := range wantGPHeader {
			if gpRecords[0][i] != title {
				t.Fatalf("limited sales-gross-profit CSV header[%d] = %q, want %q", i, gpRecords[0][i], title)
			}
		}
		for _, title := range gpRecords[0] {
			if strings.Contains(title, "成本") || strings.Contains(title, "毛利") {
				t.Fatalf("limited sales-gross-profit CSV header unexpectedly contains %q", title)
			}
		}

		balanceXLSX, xlsxHeaders := stage4FDownload(t, limited, "/reports/inventory-balance/export?format=xlsx")
		if got := xlsxHeaders.Get("Content-Type"); got != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
			t.Fatalf("limited inventory-balance XLSX Content-Type = %q", got)
		}
		xlsxDisposition := xlsxHeaders.Get("Content-Disposition")
		if !strings.Contains(xlsxDisposition, "report-inventory-balance-") || !strings.Contains(xlsxDisposition, ".xlsx") {
			t.Fatalf("limited inventory-balance XLSX Content-Disposition = %q", xlsxDisposition)
		}
		if xlsxHeaders.Get("X-Permission-Version") == "" {
			t.Fatal("limited inventory-balance XLSX missing X-Permission-Version")
		}
		xlsxRows := stage4FParseXLSX(t, balanceXLSX)
		if len(xlsxRows) != len(balanceItems)+2 {
			t.Fatalf("limited inventory-balance XLSX rows = %d, want %d", len(xlsxRows), len(balanceItems)+2)
		}
		xlsxValueCol := stage4FHeaderIndex(t, xlsxRows[0], "库存价值")
		for _, row := range xlsxRows[1:] {
			if row[xlsxValueCol] != "***" {
				t.Fatalf("limited inventory-balance XLSX inventory value cell = %q, want ***", row[xlsxValueCol])
			}
		}

		// Audit for the CSV inventory-balance export (not merely the latest entry).
		auditItem, auditAfter := stage4FFindReportExportAudit(t, admin, "inventory-balance", "csv", userID, nil)
		if text(auditItem, "resource_type") != "report" {
			t.Fatalf("report export audit resource_type = %q, want report", text(auditItem, "resource_type"))
		}
		stage4FRequireKeySet(t, auditAfter, "report_key", "format", "params", "row_count")
		if text(auditAfter, "report_key") != "inventory-balance" || text(auditAfter, "format") != "csv" {
			t.Fatalf("report export audit after_data = %v", auditAfter)
		}
		if got := stage4FAtoi(t, stage4FCell(auditAfter["row_count"]), "audit row_count"); got != len(balanceItems) {
			t.Fatalf("report export audit row_count = %d, want %d", got, len(balanceItems))
		}
		if _, ok := auditAfter["params"].(map[string]any); !ok {
			t.Fatalf("report export audit params = %v, want object", auditAfter["params"])
		}
		serializedAudit, err := json.Marshal(auditAfter)
		if err != nil {
			t.Fatalf("marshal audit after_data: %v", err)
		}
		if strings.Contains(string(serializedAudit), "material_code") ||
			strings.Contains(string(serializedAudit), "items") ||
			strings.Contains(string(serializedAudit), text(balanceItems[0], "material_name")) {
			t.Fatalf("report export audit after_data leaks row data: %s", string(serializedAudit))
		}

		// Deny finance.invoice.total_amount: reconciliation hides AR/AP protected cells only.
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "total_amount", "deny", false)
		reconMetaDeny, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/subledger-gl-reconciliation", nil, http.StatusOK)
		reconKeysDeny := stage4FMetaColumnKeys(t, reconMetaDeny)
		for _, key := range reconProtected {
			if !reconKeysDeny[key] {
				t.Fatalf("reconciliation metadata missing %s while inventory row still masked: %v", key, reconKeysDeny)
			}
		}
		reconDenyData := stage4FMustData(t, limited, "subledger-gl-reconciliation", stage4FParams("as_of", today))
		reconDenyItems := stage4EArrayField(t, reconDenyData, "items")
		if len(reconDenyItems) != 3 {
			t.Fatalf("reconciliation deny rows = %d, want 3", len(reconDenyItems))
		}
		wantReconOrder := []string{"ap", "ar", "inventory"}
		for i, item := range reconDenyItems {
			account := text(item, "account")
			if account != wantReconOrder[i] {
				t.Fatalf("reconciliation deny row %d account = %q, want %q", i, account, wantReconOrder[i])
			}
			if account == "inventory" {
				for _, key := range reconProtected {
					if text(item, key) != "***" {
						t.Fatalf("reconciliation inventory row %s = %v, want ***", key, item[key])
					}
				}
			} else {
				stage4ERequireAbsent(t, item, reconProtected...)
			}
		}
		reconCSV, _ := stage4FDownload(t, limited, "/reports/subledger-gl-reconciliation/export?format=csv")
		reconRecords := stage4FParseCSV(t, reconCSV)
		reconHeader := reconRecords[0]
		for _, title := range []string{"子账金额", "总账金额", "差额", "状态"} {
			_ = stage4FHeaderIndex(t, reconHeader, title)
		}
		if len(reconRecords) != 5 {
			t.Fatalf("reconciliation CSV rows = %d, want 5 (header + 3 + totals)", len(reconRecords))
		}
		accountCol := stage4FHeaderIndex(t, reconHeader, "科目")
		protectedCols := make([]int, 0, 4)
		for _, title := range []string{"子账金额", "总账金额", "差额", "状态"} {
			protectedCols = append(protectedCols, stage4FHeaderIndex(t, reconHeader, title))
		}
		for _, row := range reconRecords[1:4] {
			account := row[accountCol]
			for _, col := range protectedCols {
				if account == "inventory" {
					if row[col] != "***" {
						t.Fatalf("reconciliation CSV inventory row cell = %q, want ***", row[col])
					}
				} else if row[col] != "" {
					t.Fatalf("reconciliation CSV %s row protected cell = %q, want empty", account, row[col])
				}
			}
		}
		reconTotalsRow := reconRecords[4]
		if reconTotalsRow[0] != "合计" {
			t.Fatalf("reconciliation CSV totals first cell = %q, want 合计", reconTotalsRow[0])
		}
		for _, cell := range reconTotalsRow[1:] {
			if cell != "" {
				t.Fatalf("reconciliation CSV totals row should only contain 合计: %v", reconTotalsRow)
			}
		}

		// Also deny inventory.balance.avg_cost: every reconciliation protected column disappears.
		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.balance", "avg_cost", "deny", false)
		reconMetaAllDeny, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/subledger-gl-reconciliation", nil, http.StatusOK)
		reconKeysAllDeny := stage4FMetaColumnKeys(t, reconMetaAllDeny)
		for _, key := range reconProtected {
			if reconKeysAllDeny[key] {
				t.Fatalf("reconciliation metadata still contains %s after both denies: %v", key, reconKeysAllDeny)
			}
		}
		reconAllDenyData := stage4FMustData(t, limited, "subledger-gl-reconciliation", stage4FParams("as_of", today))
		reconAllDenyColumns := stage4FMetaColumnKeys(t, reconAllDenyData)
		for _, key := range reconProtected {
			if reconAllDenyColumns[key] {
				t.Fatalf("reconciliation data.columns still contains %s after both denies: %v", key, reconAllDenyColumns)
			}
		}
		for _, item := range stage4EArrayField(t, reconAllDenyData, "items") {
			if text(item, "account") == "" {
				t.Fatalf("reconciliation all-deny row missing account: %v", item)
			}
			stage4ERequireAbsent(t, item, reconProtected...)
		}
		balanceMetaDeny, _ := stage4EMustDo(t, limited, http.MethodGet, "/reports/inventory-balance", nil, http.StatusOK)
		balanceKeysDeny := stage4FMetaColumnKeys(t, balanceMetaDeny)
		if balanceKeysDeny["avg_cost"] || balanceKeysDeny["inventory_value"] {
			t.Fatalf("inventory-balance metadata still contains protected columns after deny: %v", balanceKeysDeny)
		}
		balanceDenyData := stage4FMustData(t, limited, "inventory-balance", nil)
		balanceDenyColumns := stage4FMetaColumnKeys(t, balanceDenyData)
		if balanceDenyColumns["avg_cost"] || balanceDenyColumns["inventory_value"] {
			t.Fatalf("inventory-balance data.columns still contains protected columns after deny: %v", balanceDenyColumns)
		}
		for _, item := range stage4EArrayField(t, balanceDenyData, "items") {
			stage4ERequireAbsent(t, item, "avg_cost", "inventory_value")
		}
		balanceDenyCSV, _ := stage4FDownload(t, limited, "/reports/inventory-balance/export?format=csv")
		balanceDenyHeader := stage4FParseCSV(t, balanceDenyCSV)[0]
		for _, title := range balanceDenyHeader {
			if title == "平均成本" || title == "库存价值" {
				t.Fatalf("inventory-balance CSV header still contains denied title %q", title)
			}
		}
	})

	t.Run("data_scope_filters_reports_and_exports", func(t *testing.T) {
		const (
			roleCode     = "stage4f_scope_role"
			username     = "stage4f_scope_user"
			userPassword = "Demo@123456"
		)
		roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4F scope role")
		userID := stage4EEnsureUser(t, admin, username, "Stage 4F Scope User", eastID, []string{roleID}, userPassword)
		stage4ESetRolePermissions(t, admin, roleID, []string{"report.read", "report.export"})
		cleanup := func() {
			stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
		}
		cleanup()
		t.Cleanup(cleanup)

		for _, field := range []struct{ resource, key string }{
			{"inventory.balance", "avg_cost"},
			{"inventory.transaction", "unit_cost"},
			{"inventory.transaction", "amount"},
			{"finance.invoice", "total_amount"},
		} {
			stage4EUpsertPolicy(t, admin, "role", roleID, field.resource, field.key, "allow", false)
		}
		scoped := newClient(t).login(username, userPassword)

		effective, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effective, "effective_scope") != "self" || text(effective, "effective_source") != "default" {
			t.Fatalf("scope user initial effective = %v, want self/default", effective)
		}

		// Self scope: DEPT-EAST only.
		eastBalanceCodes := stage4FQueryColumn(t, db, `
SELECT DISTINCT w.code
FROM erp.inventory_balances b
JOIN erp.warehouses w ON w.tenant_id = b.tenant_id AND w.id = b.warehouse_id
WHERE b.tenant_id = $1 AND b.org_id = $2
ORDER BY w.code`, tenantID, eastID)
		eastBalanceCodeSet := stage4FStringSet(eastBalanceCodes)
		if len(eastBalanceCodeSet) == 0 {
			t.Fatal("no DEPT-EAST inventory balances available for scope test")
		}
		selfBalanceExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(on_hand), 0), 6)::text,
       round(COALESCE(SUM(round(on_hand * avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances
WHERE tenant_id = $1 AND org_id = $2`, tenantID, eastID)
		selfBalanceItems, selfBalanceRes := stage4FFetchAll(t, scoped, "inventory-balance", nil)
		selfBalanceTotals := stage4FTotals(t, selfBalanceRes)
		selfBalanceTotal := stage4BInt(t, selfBalanceRes, "total")
		if want := stage4FAtoi(t, selfBalanceExpected[0], "east balance count"); selfBalanceTotal != want || len(selfBalanceItems) != want {
			t.Fatalf("self inventory-balance total=%d len=%d, want %d", selfBalanceTotal, len(selfBalanceItems), want)
		}
		if selfBalanceTotal <= 0 {
			t.Fatalf("self inventory-balance total = %d, want >0 from DEPT-EAST fixture", selfBalanceTotal)
		}
		stage4FRequireDecimalEqual(t, "self inventory-balance totals.on_hand",
			stage4FDecimal(t, selfBalanceTotals, "on_hand"), stage4FParseDecimalString(t, selfBalanceExpected[1], "east on_hand"))
		stage4FRequireDecimalEqual(t, "self inventory-balance totals.inventory_value",
			stage4FDecimal(t, selfBalanceTotals, "inventory_value"), stage4FParseDecimalString(t, selfBalanceExpected[2], "east inventory_value"))
		seenBalanceCodes := make(map[string]bool)
		for _, item := range selfBalanceItems {
			code := text(item, "warehouse_code")
			if !eastBalanceCodeSet[code] {
				t.Fatalf("self inventory-balance returned warehouse %q outside DEPT-EAST set %v", code, eastBalanceCodes)
			}
			seenBalanceCodes[code] = true
		}
		if len(seenBalanceCodes) != len(eastBalanceCodeSet) {
			t.Fatalf("self inventory-balance warehouses = %v, want %v", seenBalanceCodes, eastBalanceCodeSet)
		}
		adminBalanceItems, adminBalanceRes := stage4FFetchAll(t, admin, "inventory-balance", nil)
		adminBalanceTotal := stage4BInt(t, adminBalanceRes, "total")
		if adminBalanceTotal != len(adminBalanceItems) || adminBalanceTotal <= selfBalanceTotal {
			t.Fatalf("admin inventory-balance total=%d (items=%d), want > self total %d", adminBalanceTotal, len(adminBalanceItems), selfBalanceTotal)
		}

		eastTxCodes := stage4FStringSet(stage4FQueryColumn(t, db, `
SELECT DISTINCT w.code
FROM erp.inventory_transactions t
JOIN erp.warehouses w ON w.tenant_id = t.tenant_id AND w.id = t.warehouse_id
WHERE t.tenant_id = $1 AND t.org_id = $2`, tenantID, eastID))
		selfTxExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(quantity), 0), 6)::text,
       round(COALESCE(SUM(amount), 0), 4)::text
FROM erp.inventory_transactions
WHERE tenant_id = $1 AND org_id = $2`, tenantID, eastID)
		selfTxItems, selfTxRes := stage4FFetchAll(t, scoped, "inventory-transactions", nil)
		selfTxTotals := stage4FTotals(t, selfTxRes)
		if want := stage4FAtoi(t, selfTxExpected[0], "east tx count"); stage4BInt(t, selfTxRes, "total") != want || len(selfTxItems) != want {
			t.Fatalf("self inventory-transactions total=%d len=%d, want %d", stage4BInt(t, selfTxRes, "total"), len(selfTxItems), want)
		}
		if len(selfTxItems) == 0 {
			t.Fatal("self inventory-transactions returned no rows for DEPT-EAST")
		}
		stage4FRequireDecimalEqual(t, "self inventory-transactions totals.quantity",
			stage4FDecimal(t, selfTxTotals, "quantity"), stage4FParseDecimalString(t, selfTxExpected[1], "east tx quantity"))
		stage4FRequireDecimalEqual(t, "self inventory-transactions totals.amount",
			stage4FDecimal(t, selfTxTotals, "amount"), stage4FParseDecimalString(t, selfTxExpected[2], "east tx amount"))
		for _, item := range selfTxItems {
			if !eastTxCodes[text(item, "warehouse_code")] {
				t.Fatalf("self inventory-transactions returned warehouse %q outside DEPT-EAST set %v", text(item, "warehouse_code"), eastTxCodes)
			}
		}

		eastARExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(base_total_amount - base_paid_amount - base_credited_amount + base_revalued_amount), 0), 4)::text
FROM erp.finance_invoices
WHERE tenant_id = $1 AND org_id = $2 AND invoice_type = 'receivable'
  AND status IN ('open', 'partially_paid') AND invoice_date <= $3::date
  AND (base_total_amount - base_paid_amount - base_credited_amount + base_revalued_amount) > 0`, tenantID, eastID, today)
		arItems, arRes := stage4FFetchAll(t, scoped, "ar-aging", stage4FParams("as_of", today))
		arTotals := stage4FTotals(t, arRes)
		if len(arItems) == 0 {
			t.Fatal("self ar-aging returned no rows for DEPT-EAST")
		}
		if got := stage4BInt(t, arTotals, "invoice_count"); got != stage4FAtoi(t, eastARExpected[0], "east AR invoice count") {
			t.Fatalf("self ar-aging invoice_count = %d, want %s", got, eastARExpected[0])
		}
		stage4FRequireDecimalEqual(t, "self ar-aging total_outstanding",
			stage4FDecimal(t, arTotals, "total_outstanding"), stage4FParseDecimalString(t, eastARExpected[1], "east AR outstanding"))

		reconEastData := stage4FMustData(t, scoped, "subledger-gl-reconciliation", stage4FParams("as_of", today))
		reconEastItems := stage4EArrayField(t, reconEastData, "items")
		if len(reconEastItems) != 3 {
			t.Fatalf("self reconciliation rows = %d, want 3", len(reconEastItems))
		}
		reconCodes := map[string]string{"ap": "2202", "ar": "1122", "inventory": "1405"}
		for _, row := range reconEastItems {
			account := text(row, "account")
			code, ok := reconCodes[account]
			if !ok {
				t.Fatalf("self reconciliation unexpected account %q", account)
			}
			sub := stage4FDecimal(t, row, "subledger_amount")
			gl := stage4FDecimal(t, row, "gl_amount")
			diff := stage4FDecimal(t, row, "difference")
			stage4FRequireDecimalEqual(t, "self reconciliation "+account+" subledger_amount",
				sub, stage4FReconSubledger(t, db, tenantID, eastID, today, account))
			stage4FRequireDecimalEqual(t, "self reconciliation "+account+" gl_amount",
				gl, stage4FReconGL(t, db, tenantID, eastID, today, account, code))
			stage4FRequireDecimalEqual(t, "self reconciliation "+account+" difference", diff, sub.Sub(gl))
			wantStatus := "mismatch"
			if diff.Abs().LessThanOrEqual(decimal.RequireFromString("0.01")) {
				wantStatus = "balanced"
			}
			if got := text(row, "status"); got != wantStatus {
				t.Fatalf("self reconciliation %s status = %q, want %q", account, got, wantStatus)
			}
		}

		// Scoped CSV export only contains DEPT-EAST rows and same totals.
		scopedCSV, scopedHeaders := stage4FDownload(t, scoped, "/reports/inventory-balance/export?format=csv")
		if !strings.HasPrefix(scopedHeaders.Get("Content-Type"), "text/csv") {
			t.Fatalf("scoped CSV Content-Type = %q", scopedHeaders.Get("Content-Type"))
		}
		scopedRecords := stage4FParseCSV(t, scopedCSV)
		scopedMeta, _ := stage4EMustDo(t, scoped, http.MethodGet, "/reports/inventory-balance", nil, http.StatusOK)
		stage4FAssertTableExport(t, "scoped inventory-balance", stage4FMetaColumns(t, scopedMeta),
			selfBalanceItems, selfBalanceTotals, scopedRecords)
		scopedWarehouseCol := stage4FHeaderIndex(t, scopedRecords[0], "仓库编码")
		for _, row := range scopedRecords[1 : len(scopedRecords)-1] {
			if !eastBalanceCodeSet[row[scopedWarehouseCol]] {
				t.Fatalf("scoped CSV row warehouse %q outside DEPT-EAST set %v", row[scopedWarehouseCol], eastBalanceCodes)
			}
		}
		if len(scopedRecords) != selfBalanceTotal+2 {
			t.Fatalf("scoped CSV rows = %d, want %d", len(scopedRecords), selfBalanceTotal+2)
		}

		// Rule change takes effect on the next request with the same token.
		stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "company",
		}, http.StatusOK)
		effectiveCompany, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effectiveCompany, "effective_scope") != "company" || text(effectiveCompany, "effective_source") != "role" {
			t.Fatalf("company effective = %v, want company/role", effectiveCompany)
		}
		accessibleIDs := make([]string, 0)
		for _, org := range stage4EArrayField(t, effectiveCompany, "accessible_organizations") {
			accessibleIDs = append(accessibleIDs, text(org, "id"))
		}
		if len(accessibleIDs) == 0 {
			t.Fatal("company accessible_organizations empty")
		}
		companyExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(on_hand), 0), 6)::text,
       round(COALESCE(SUM(round(on_hand * avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances
WHERE tenant_id = $1 AND org_id::text = ANY($2::text[])`, tenantID, accessibleIDs)
		companyItems, companyRes := stage4FFetchAll(t, scoped, "inventory-balance", nil)
		companyTotals := stage4FTotals(t, companyRes)
		companyTotal := stage4BInt(t, companyRes, "total")
		if companyTotal != stage4FAtoi(t, companyExpected[0], "company balance count") || len(companyItems) != companyTotal {
			t.Fatalf("company inventory-balance total=%d len=%d, want %s", companyTotal, len(companyItems), companyExpected[0])
		}
		stage4FRequireDecimalEqual(t, "company inventory-balance totals.on_hand",
			stage4FDecimal(t, companyTotals, "on_hand"), stage4FParseDecimalString(t, companyExpected[1], "company on_hand"))
		stage4FRequireDecimalEqual(t, "company inventory-balance totals.inventory_value",
			stage4FDecimal(t, companyTotals, "inventory_value"), stage4FParseDecimalString(t, companyExpected[2], "company inventory_value"))
		if companyTotal <= selfBalanceTotal {
			t.Fatalf("company inventory-balance total = %d, want > self total %d", companyTotal, selfBalanceTotal)
		}
		foundOutsideEast := false
		for _, item := range companyItems {
			if !eastBalanceCodeSet[text(item, "warehouse_code")] {
				foundOutsideEast = true
				break
			}
		}
		if !foundOutsideEast {
			t.Fatal("company inventory-balance did not include any warehouse outside DEPT-EAST")
		}

		stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "dept",
		}, http.StatusOK)
		effectiveDept, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effectiveDept, "effective_scope") != "dept" || text(effectiveDept, "effective_source") != "role" {
			t.Fatalf("dept effective = %v, want dept/role", effectiveDept)
		}
		deptAccessibleIDs := make([]string, 0)
		for _, org := range stage4EArrayField(t, effectiveDept, "accessible_organizations") {
			deptAccessibleIDs = append(deptAccessibleIDs, text(org, "id"))
		}
		if len(deptAccessibleIDs) == 0 {
			t.Fatal("dept accessible_organizations empty")
		}
		eastPath := stage4FQueryString(t, db, `SELECT path FROM erp.organizations WHERE tenant_id = $1 AND id = $2`, tenantID, eastID)
		deptPathExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(b.on_hand), 0), 6)::text,
       round(COALESCE(SUM(round(b.on_hand * b.avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances b
WHERE b.tenant_id = $1
  AND EXISTS (
    SELECT 1 FROM erp.organizations o
    WHERE o.tenant_id = b.tenant_id AND o.id = b.org_id
      AND (o.path = $2 OR o.path LIKE $2 || '/%')
  )`, tenantID, eastPath)
		deptIDsExpected := stage4FQueryRow(t, db, `
SELECT count(*)::text,
       round(COALESCE(SUM(b.on_hand), 0), 6)::text,
       round(COALESCE(SUM(round(b.on_hand * b.avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances b
WHERE b.tenant_id = $1 AND b.org_id::text = ANY($2::text[])`, tenantID, deptAccessibleIDs)
		for i := range deptPathExpected {
			if deptPathExpected[i] != deptIDsExpected[i] {
				t.Fatalf("dept accessible org SQL %v != path SQL %v", deptIDsExpected, deptPathExpected)
			}
		}
		deptItems, deptRes := stage4FFetchAll(t, scoped, "inventory-balance", nil)
		deptTotals := stage4FTotals(t, deptRes)
		deptTotal := stage4BInt(t, deptRes, "total")
		if want := stage4FAtoi(t, deptPathExpected[0], "dept balance count"); deptTotal != want || len(deptItems) != want {
			t.Fatalf("dept inventory-balance total=%d len=%d, want %d", deptTotal, len(deptItems), want)
		}
		if deptTotal <= 0 {
			t.Fatalf("dept inventory-balance total = %d, want >0 from DEPT-EAST subtree fixture", deptTotal)
		}
		stage4FRequireDecimalEqual(t, "dept inventory-balance totals.on_hand",
			stage4FDecimal(t, deptTotals, "on_hand"), stage4FParseDecimalString(t, deptPathExpected[1], "dept on_hand"))
		stage4FRequireDecimalEqual(t, "dept inventory-balance totals.inventory_value",
			stage4FDecimal(t, deptTotals, "inventory_value"), stage4FParseDecimalString(t, deptPathExpected[2], "dept inventory_value"))
	})

	t.Run("pagination_export_drilldown_empty_and_errors", func(t *testing.T) {
		page1 := stage4FMustData(t, admin, "inventory-transactions", stage4FParams("page", "1", "page_size", "2"))
		page2 := stage4FMustData(t, admin, "inventory-transactions", stage4FParams("page", "2", "page_size", "2"))
		total := stage4BInt(t, page1, "total")
		if total <= 2 {
			t.Fatalf("inventory-transactions total = %d, want > 2", total)
		}
		if got := stage4BInt(t, page2, "total"); got != total {
			t.Fatalf("page2 total = %d, want %d", got, total)
		}
		if page := stage4BInt(t, page1, "page"); page != 1 {
			t.Fatalf("page1 echo = %d", page)
		}
		if page := stage4BInt(t, page2, "page"); page != 2 {
			t.Fatalf("page2 echo = %d", page)
		}
		if size := stage4BInt(t, page1, "page_size"); size != 2 {
			t.Fatalf("page1 page_size = %d", size)
		}
		if size := stage4BInt(t, page2, "page_size"); size != 2 {
			t.Fatalf("page2 page_size = %d", size)
		}
		totals1, err := json.Marshal(stage4FTotals(t, page1))
		if err != nil {
			t.Fatalf("marshal page1 totals: %v", err)
		}
		totals2, err := json.Marshal(stage4FTotals(t, page2))
		if err != nil {
			t.Fatalf("marshal page2 totals: %v", err)
		}
		if string(totals1) != string(totals2) {
			t.Fatalf("totals changed across pages: %s vs %s", totals1, totals2)
		}
		page1Items := stage4EArrayField(t, page1, "items")
		page2Items := stage4EArrayField(t, page2, "items")
		if len(page1Items) != 2 || len(page2Items) == 0 || len(page2Items) > 2 {
			t.Fatalf("page sizes = %d/%d, want 2 and 1..2", len(page1Items), len(page2Items))
		}
		seenTx := make(map[string]bool)
		txTuple := func(item map[string]any) string {
			return text(item, "date") + "|" + text(item, "biz_code") + "|" + text(item, "material_code") + "|" + text(item, "quantity")
		}
		for _, item := range append(append([]map[string]any{}, page1Items...), page2Items...) {
			key := txTuple(item)
			if seenTx[key] {
				t.Fatalf("duplicate inventory transaction row across pages: %s", key)
			}
			seenTx[key] = true
		}

		allTxItems, allTxRes := stage4FFetchAll(t, admin, "inventory-transactions", nil)
		if got := stage4BInt(t, allTxRes, "total"); got != total || len(allTxItems) != total {
			t.Fatalf("fetch-all inventory-transactions total=%d len=%d, want %d", got, len(allTxItems), total)
		}
		txMeta, _ := stage4EMustDo(t, admin, http.MethodGet, "/reports/inventory-transactions", nil, http.StatusOK)
		txColumns := stage4FMetaColumns(t, txMeta)
		titles := stage4FMetaTitles(t, txMeta)
		txTotals := stage4FTotals(t, allTxRes)

		// CSV export ignores page params and contains all filtered rows.
		csvBody, csvHeaders := stage4FDownload(t, admin,
			"/reports/inventory-transactions/export?format=csv&page=2&page_size=2")
		if contentType := csvHeaders.Get("Content-Type"); !strings.Contains(contentType, "text/csv") {
			t.Fatalf("inventory-transactions CSV Content-Type = %q", contentType)
		}
		disposition := csvHeaders.Get("Content-Disposition")
		dispositionPattern := regexp.MustCompile(`attachment; filename="report-inventory-transactions-\d{8}-\d{6}\.csv"`)
		if !dispositionPattern.MatchString(disposition) {
			t.Fatalf("inventory-transactions CSV Content-Disposition = %q", disposition)
		}
		if csvHeaders.Get("X-Permission-Version") == "" {
			t.Fatal("inventory-transactions CSV missing X-Permission-Version")
		}
		csvRecords := stage4FParseCSV(t, csvBody)
		if len(csvRecords[0]) != len(titles) {
			t.Fatalf("CSV header columns = %d, want %d", len(csvRecords[0]), len(titles))
		}
		stage4FAssertTableExport(t, "admin inventory-transactions CSV", txColumns, allTxItems, txTotals, csvRecords)

		// XLSX matches CSV cell-for-cell.
		xlsxBody, xlsxHeaders := stage4FDownload(t, admin, "/reports/inventory-transactions/export?format=xlsx")
		if got := xlsxHeaders.Get("Content-Type"); got != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
			t.Fatalf("inventory-transactions XLSX Content-Type = %q", got)
		}
		xlsxDisposition := xlsxHeaders.Get("Content-Disposition")
		if !strings.Contains(xlsxDisposition, "report-inventory-transactions-") || !strings.Contains(xlsxDisposition, ".xlsx") {
			t.Fatalf("inventory-transactions XLSX Content-Disposition = %q", xlsxDisposition)
		}
		if xlsxHeaders.Get("X-Permission-Version") == "" {
			t.Fatal("inventory-transactions XLSX missing X-Permission-Version")
		}
		xlsxRecords := stage4FParseXLSX(t, xlsxBody)
		if len(xlsxRecords) != len(csvRecords) {
			t.Fatalf("XLSX rows = %d, CSV rows = %d", len(xlsxRecords), len(csvRecords))
		}
		for rowIndex := range csvRecords {
			if len(xlsxRecords[rowIndex]) != len(csvRecords[rowIndex]) {
				t.Fatalf("XLSX row %d columns = %d, CSV = %d", rowIndex, len(xlsxRecords[rowIndex]), len(csvRecords[rowIndex]))
			}
			for colIndex := range csvRecords[rowIndex] {
				if xlsxRecords[rowIndex][colIndex] != csvRecords[rowIndex][colIndex] {
					t.Fatalf("XLSX cell [%d][%d] = %q, CSV = %q", rowIndex, colIndex, xlsxRecords[rowIndex][colIndex], csvRecords[rowIndex][colIndex])
				}
			}
		}

		// Filter consistency between API and export.
		balanceItems, _ := stage4FFetchAll(t, admin, "inventory-balance", nil)
		if len(balanceItems) == 0 {
			t.Fatal("inventory-balance empty; cannot pick warehouse filter")
		}
		_, balanceDrillParams := stage4FDrilldown(t, balanceItems[0])
		warehouseID := balanceDrillParams["warehouse_id"]
		warehouseCode := text(balanceItems[0], "warehouse_code")
		if warehouseID == "" || warehouseCode == "" {
			t.Fatalf("balance row missing warehouse drilldown: %v", balanceItems[0])
		}
		filteredItems, filteredRes := stage4FFetchAll(t, admin, "inventory-transactions",
			stage4FParams("warehouse_id", warehouseID))
		filteredTotal := stage4BInt(t, filteredRes, "total")
		if filteredTotal == 0 || len(filteredItems) != filteredTotal {
			t.Fatalf("filtered inventory-transactions total=%d len=%d, want > 0", filteredTotal, len(filteredItems))
		}
		for _, item := range filteredItems {
			if text(item, "warehouse_code") != warehouseCode {
				t.Fatalf("filtered inventory-transactions warehouse = %q, want %q", text(item, "warehouse_code"), warehouseCode)
			}
		}
		filteredCSV, _ := stage4FDownload(t, admin,
			"/reports/inventory-transactions/export?format=csv&warehouse_id="+url.QueryEscape(warehouseID))
		filteredRecords := stage4FParseCSV(t, filteredCSV)
		filteredTotals := stage4FTotals(t, filteredRes)
		stage4FAssertTableExport(t, "filtered inventory-transactions CSV", txColumns, filteredItems, filteredTotals, filteredRecords)
		warehouseCol := stage4FHeaderIndex(t, filteredRecords[0], "仓库编码")
		for _, row := range filteredRecords[1 : len(filteredRecords)-1] {
			if row[warehouseCol] != warehouseCode {
				t.Fatalf("filtered CSV warehouse = %q, want %q", row[warehouseCol], warehouseCode)
			}
		}

		// Drilldowns
		wideSalesParams := stage4FParams("start_date", "2000-01-01", "end_date", today)
		salesSummaryItems, _ := stage4FFetchAll(t, admin, "sales-summary", wideSalesParams)
		if len(salesSummaryItems) == 0 {
			t.Fatal("sales-summary empty for drilldown checks")
		}
		summaryTarget, summaryParams := stage4FDrilldown(t, salesSummaryItems[0])
		if summaryTarget != "sales-detail" || summaryParams["start_date"] == "" || summaryParams["end_date"] == "" || summaryParams["customer_id"] == "" {
			t.Fatalf("sales-summary drilldown = %q %v", summaryTarget, summaryParams)
		}
		summaryDrillItems, summaryDrillRes := stage4FFetchAll(t, admin, summaryTarget, stage4FParamsFromMap(summaryParams))
		if len(summaryDrillItems) == 0 || stage4BInt(t, summaryDrillRes, "total") == 0 {
			t.Fatal("sales-summary drilldown target returned no rows")
		}

		gpItems, _ := stage4FFetchAll(t, admin, "sales-gross-profit", wideSalesParams)
		if len(gpItems) == 0 {
			t.Fatal("sales-gross-profit empty for drilldown checks")
		}
		gpTarget, gpParams := stage4FDrilldown(t, gpItems[0])
		if gpTarget != "sales-detail" || gpParams["start_date"] == "" || gpParams["end_date"] == "" ||
			gpParams["customer_id"] == "" || gpParams["material_id"] == "" {
			t.Fatalf("sales-gross-profit drilldown = %q %v", gpTarget, gpParams)
		}
		gpDrillItems, gpDrillRes := stage4FFetchAll(t, admin, gpTarget, stage4FParamsFromMap(gpParams))
		if len(gpDrillItems) == 0 || stage4BInt(t, gpDrillRes, "total") == 0 {
			t.Fatal("sales-gross-profit drilldown target returned no rows")
		}

		balanceTarget, balanceParams := stage4FDrilldown(t, balanceItems[0])
		if balanceTarget != "inventory-transactions" || balanceParams["warehouse_id"] == "" || balanceParams["material_id"] == "" {
			t.Fatalf("inventory-balance drilldown = %q %v", balanceTarget, balanceParams)
		}
		balanceDrillItems, balanceDrillRes := stage4FFetchAll(t, admin, balanceTarget, stage4FParamsFromMap(balanceParams))
		if len(balanceDrillItems) == 0 || stage4BInt(t, balanceDrillRes, "total") == 0 {
			t.Fatal("inventory-balance drilldown target returned no rows")
		}

		agingItems, _ := stage4FFetchAll(t, admin, "inventory-aging", stage4FParams("as_of", today))
		if len(agingItems) == 0 {
			t.Fatal("inventory-aging empty for drilldown checks")
		}
		agingTarget, agingParams := stage4FDrilldown(t, agingItems[0])
		if agingTarget != "inventory-transactions" || agingParams["warehouse_id"] == "" || agingParams["material_id"] == "" {
			t.Fatalf("inventory-aging drilldown = %q %v", agingTarget, agingParams)
		}
		agingDrillItems, agingDrillRes := stage4FFetchAll(t, admin, agingTarget, stage4FParamsFromMap(agingParams))
		if len(agingDrillItems) == 0 || stage4BInt(t, agingDrillRes, "total") == 0 {
			t.Fatal("inventory-aging drilldown target returned no rows")
		}

		reconData := stage4FMustData(t, admin, "subledger-gl-reconciliation", stage4FParams("as_of", today))
		reconDrillCount := 0
		for _, row := range stage4EArrayField(t, reconData, "items") {
			account := text(row, "account")
			target, params := stage4FDrilldown(t, row)
			switch account {
			case "ar":
				if target != "ar-aging" || params["as_of"] != today {
					t.Fatalf("ar drilldown = %q %v", target, params)
				}
			case "ap":
				if target != "ap-aging" || params["as_of"] != today {
					t.Fatalf("ap drilldown = %q %v", target, params)
				}
			case "inventory":
				if target != "inventory-balance" {
					t.Fatalf("inventory drilldown = %q %v", target, params)
				}
			default:
				t.Fatalf("unexpected reconciliation account %q", account)
			}
			targetData := stage4FMustData(t, admin, target, stage4FParamsFromMap(params))
			if text(targetData, "report_key") != target {
				t.Fatalf("drilldown target report_key = %q, want %q", text(targetData, "report_key"), target)
			}
			reconDrillCount++
		}
		if reconDrillCount != 3 {
			t.Fatalf("reconciliation drilldowns checked = %d, want 3", reconDrillCount)
		}

		// Empty states
		emptyData := stage4FMustData(t, admin, "sales-detail",
			stage4FParams("start_date", "1990-01-01", "end_date", "1990-01-02"))
		if items := stage4EArrayField(t, emptyData, "items"); len(items) != 0 {
			t.Fatalf("empty sales-detail items = %d, want 0", len(items))
		}
		if total := stage4BInt(t, emptyData, "total"); total != 0 {
			t.Fatalf("empty sales-detail total = %d, want 0", total)
		}
		emptyTotals := stage4FTotals(t, emptyData)
		for _, key := range []string{"quantity", "base_net", "base_tax", "base_gross", "cost_amount"} {
			if value := stage4FDecimal(t, emptyTotals, key); !value.IsZero() {
				t.Fatalf("empty sales-detail totals.%s = %s, want 0", key, value.String())
			}
		}
		emptyCSV, _ := stage4FDownload(t, admin,
			"/reports/sales-detail/export?format=csv&start_date=1990-01-01&end_date=1990-01-02")
		emptyRecords := stage4FParseCSV(t, emptyCSV)
		if len(emptyRecords) != 2 {
			t.Fatalf("empty sales-detail CSV rows = %d, want 2", len(emptyRecords))
		}
		if emptyRecords[1][0] != "合计" {
			t.Fatalf("empty sales-detail CSV totals first cell = %q, want 合计", emptyRecords[1][0])
		}
		emptyMeta, _ := stage4EMustDo(t, admin, http.MethodGet, "/reports/sales-detail", nil, http.StatusOK)
		stage4FAssertTableExport(t, "empty sales-detail CSV", stage4FMetaColumns(t, emptyMeta),
			[]map[string]any{}, emptyTotals, emptyRecords)

		emptyAR := stage4FMustData(t, admin, "ar-aging", stage4FParams("as_of", "1990-01-01"))
		if items := stage4EArrayField(t, emptyAR, "items"); len(items) != 0 {
			t.Fatalf("empty ar-aging items = %d, want 0", len(items))
		}
		if total := stage4BInt(t, emptyAR, "total"); total != 0 {
			t.Fatalf("empty ar-aging total = %d, want 0", total)
		}

		// Errors
		stage4EExpectError(t, admin, http.MethodGet, "/reports/unknown/export?format=csv", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/reports/inventory-balance/export?format=pdf", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodGet, "/reports/inventory-balance/data?page_size=201", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodGet, "/reports/inventory-transactions/data?start_date=bad", nil, http.StatusBadRequest, "BAD_REQUEST")

		// Audit for the unfiltered inventory-transactions CSV export.
		_, auditAfter := stage4FFindReportExportAudit(t, admin, "inventory-transactions", "csv", "", func(after map[string]any) bool {
			params, ok := after["params"].(map[string]any)
			if !ok {
				return false
			}
			return text(params, "warehouse_id") == ""
		})
		if text(auditAfter, "report_key") != "inventory-transactions" {
			t.Fatalf("inventory-transactions export audit report_key = %v", auditAfter["report_key"])
		}
		if got := stage4FAtoi(t, stage4FCell(auditAfter["row_count"]), "audit row_count"); got != total {
			t.Fatalf("inventory-transactions export audit row_count = %d, want %d", got, total)
		}
		params, ok := auditAfter["params"].(map[string]any)
		if !ok || len(params) == 0 {
			t.Fatalf("inventory-transactions export audit params = %v, want non-empty object", auditAfter["params"])
		}
		for _, key := range []string{"start_date", "end_date", "warehouse_id", "material_id", "keyword"} {
			if _, exists := params[key]; !exists {
				t.Fatalf("inventory-transactions export audit params missing %s: %v", key, params)
			}
		}
	})

	t.Run("large_dataset_pagination_performance_smoke", func(t *testing.T) {
		seed := stage4FQueryRow(t, db, `
SELECT tenant_id::text, org_id::text, warehouse_id::text, material_id::text
FROM erp.inventory_balances LIMIT 1`)
		if len(seed) != 4 {
			t.Fatalf("inventory balance seed row = %v", seed)
		}
		creatorID := stage4FQueryString(t, db, `SELECT id::text FROM erp.users LIMIT 1`)
		tenant, orgID, warehouseID, materialID := seed[0], seed[1], seed[2], seed[3]
		deletePerf := func() {
			stage4FExec(t, db, `
DELETE FROM erp.inventory_transactions
WHERE tenant_id = $1::uuid AND biz_code LIKE 'STAGE4F-PERF-%'`, tenant)
		}
		deletePerf()
		t.Cleanup(deletePerf)
		stage4FExec(t, db, `
INSERT INTO erp.inventory_transactions
  (id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type, biz_id, biz_code,
   quantity, unit_cost, amount, occurred_at, created_by)
SELECT gen_random_uuid(), $1::uuid, $2::uuid, $3::uuid, $4::uuid, 'in', 'purchase_receipt', gen_random_uuid(),
       'STAGE4F-PERF-' || g, 1.000000, 1.000000, 1.0000,
       $6::timestamptz - (g || ' seconds')::interval, $5::uuid
FROM generate_series(1, 2000) AS g`, tenant, orgID, warehouseID, materialID, creatorID, now)

		// Warm-up request.
		warmup := stage4FMustData(t, admin, "inventory-transactions",
			stage4FParams("keyword", "STAGE4F-PERF", "page", "1", "page_size", "50"))
		if got := stage4BInt(t, warmup, "total"); got != 2000 {
			t.Fatalf("perf warm-up total = %d, want 2000", got)
		}

		start := time.Now()
		status, envelope, _ := stage4ERaw(t, admin, http.MethodGet,
			"/reports/inventory-transactions/data?keyword=STAGE4F-PERF&page=1&page_size=50", nil)
		elapsed := time.Since(start)
		if status != http.StatusOK {
			t.Fatalf("perf request status = %d, code=%s message=%s", status, envelope.Code, envelope.Message)
		}
		perfData := stage4EMap(t, envelope)
		if got := stage4BInt(t, perfData, "total"); got != 2000 {
			t.Fatalf("perf request total = %d, want 2000", got)
		}
		page1Items := stage4EArrayField(t, perfData, "items")
		if len(page1Items) != 50 {
			t.Fatalf("perf request page1 items = %d, want 50", len(page1Items))
		}
		if elapsed >= 2*time.Second {
			t.Fatalf("perf request took %s, want < 2s", elapsed)
		}
		t.Logf("stage4f perf smoke: keyword inventory-transactions page_size=50 took %s", elapsed)

		page2 := stage4FMustData(t, admin, "inventory-transactions",
			stage4FParams("keyword", "STAGE4F-PERF", "page", "2", "page_size", "50"))
		if got := stage4BInt(t, page2, "total"); got != 2000 {
			t.Fatalf("perf page2 total = %d, want 2000", got)
		}
		page2Items := stage4EArrayField(t, page2, "items")
		if len(page2Items) != 50 {
			t.Fatalf("perf request page2 items = %d, want 50", len(page2Items))
		}
		assertPerfOrder := func(label string, items []map[string]any, start, end int) {
			if len(items) != end-start+1 {
				t.Fatalf("%s items = %d, want %d", label, len(items), end-start+1)
			}
			for i, item := range items {
				want := fmt.Sprintf("STAGE4F-PERF-%d", start+i)
				if got := text(item, "biz_code"); got != want {
					t.Fatalf("%s item %d biz_code = %q, want %q", label, i, got, want)
				}
			}
		}
		assertPerfOrder("perf page1", page1Items, 1, 50)
		assertPerfOrder("perf page2", page2Items, 51, 100)

		fetchStart := time.Now()
		allPerfItems, allPerfRes := stage4FFetchAll(t, admin, "inventory-transactions",
			stage4FParams("keyword", "STAGE4F-PERF"))
		fetchElapsed := time.Since(fetchStart)
		if len(allPerfItems) != 2000 {
			t.Fatalf("perf FetchAll items = %d, want 2000", len(allPerfItems))
		}
		if got := stage4BInt(t, allPerfRes, "total"); got != 2000 {
			t.Fatalf("perf FetchAll total = %d, want 2000", got)
		}
		perfTotals := stage4FTotals(t, allPerfRes)
		stage4FRequireDecimalEqual(t, "perf FetchAll totals.quantity",
			stage4FDecimal(t, perfTotals, "quantity"), decimal.RequireFromString("2000"))
		stage4FRequireDecimalEqual(t, "perf FetchAll totals.amount",
			stage4FDecimal(t, perfTotals, "amount"), decimal.RequireFromString("2000"))
		for i, item := range allPerfItems {
			want := fmt.Sprintf("STAGE4F-PERF-%d", i+1)
			if got := text(item, "biz_code"); got != want {
				t.Fatalf("perf FetchAll item %d biz_code = %q, want %q", i, got, want)
			}
		}
		t.Logf("stage4f perf smoke: FetchAll 2000 rows across page_size=200 pages took %s", fetchElapsed)

		indexCount := stage4FQueryInt(t, db, `
SELECT count(*)::int FROM pg_indexes
WHERE schemaname = 'erp' AND indexname = 'inventory_transactions_report_idx'`)
		if indexCount != 1 {
			t.Fatalf("inventory_transactions_report_idx count = %d, want 1", indexCount)
		}
		perfSince := now.AddDate(0, 0, -30).Format("2006-01-02")
		explain := stage4FQueryColumn(t, db, `
EXPLAIN (COSTS OFF)
SELECT t.id FROM erp.inventory_transactions t
WHERE t.tenant_id = $1::uuid AND t.org_id = $2::uuid AND t.occurred_at >= $3::date`, tenant, orgID, perfSince)
		t.Logf("stage4f perf smoke explain: %s", strings.Join(explain, " | "))

		deletePerf()
		if count := stage4FQueryInt(t, db, `
SELECT count(*)::int FROM erp.inventory_transactions
WHERE tenant_id = $1::uuid AND biz_code LIKE 'STAGE4F-PERF-%'`, tenant); count != 0 {
			t.Fatalf("perf rows remaining after cleanup = %d, want 0", count)
		}
	})
}
