package tabular

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
)

const (
	officeDocumentRelType = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
	worksheetRelType      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet"
	workbookContentType   = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
	worksheetContentType  = "application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"
	relsContentType       = "application/vnd.openxmlformats-package.relationships+xml"
	xmlContentType        = "application/xml"
)

func sampleTable() Table {
	return Table{
		Headers: []string{"单据号", "金额", "备注"},
		Rows: [][]string{
			{"SO-1", "12.3400", "含,逗号\"与换行\n"},
			{"SO-2", "***", "<tag>&"},
		},
		Totals: []string{"合计", "12.3400", ""},
	}
}

func TestWriteCSV(t *testing.T) {
	data, err := WriteCSV(sampleTable())
	if err != nil {
		t.Fatalf("WriteCSV error = %v", err)
	}
	if !bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("CSV missing UTF-8 BOM")
	}
	reader := csv.NewReader(bytes.NewReader(data[3:]))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) != 4 {
		t.Fatalf("CSV records = %d, want 4", len(records))
	}
	if records[0][0] != "单据号" || records[1][2] != "含,逗号\"与换行\n" || records[3][0] != "合计" {
		t.Fatalf("CSV records = %#v", records)
	}
	if records[1][0] != "SO-1" || records[1][1] != "12.3400" || records[2][2] != "<tag>&" {
		t.Fatalf("CSV escaped values = %#v", records)
	}
	wantTotals := []string{"合计", "12.3400", ""}
	for i, want := range wantTotals {
		if records[3][i] != want {
			t.Fatalf("CSV totals[%d] = %q, want %q", i, records[3][i], want)
		}
	}
}

func TestWriteCSVWithoutTotals(t *testing.T) {
	table := Table{Headers: []string{"A"}, Rows: [][]string{{"1"}}}
	data, err := WriteCSV(table)
	if err != nil {
		t.Fatalf("WriteCSV error = %v", err)
	}
	if !bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("CSV missing UTF-8 BOM")
	}
	records, err := csv.NewReader(bytes.NewReader(data[3:])).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("CSV records = %d, want 2 (no totals row)", len(records))
	}
	if records[0][0] != "A" || records[1][0] != "1" {
		t.Fatalf("CSV records = %#v, want [A] and [1]", records)
	}
}

func TestWriteCSVEmptyTable(t *testing.T) {
	data, err := WriteCSV(Table{})
	if err != nil {
		t.Fatalf("WriteCSV empty error = %v", err)
	}
	if !bytes.Equal(data, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("empty CSV = %v, want BOM only", data)
	}
}

func TestWriteCSVFormulaInjection(t *testing.T) {
	table := Table{
		Headers: []string{"=header", "金额"},
		Rows: [][]string{
			{"=1+1", "-12.3400"},
			{"+SUM(A1)", "-0.5"},
			{"@SUM(A1)", "-1+1"},
			{"\tTAB", "-"},
			{"\rCR", "-12."},
			{"normal", "-12.34.56"},
			{"", "***"},
			{"12.34", "A1"},
		},
		Totals: []string{"合计", "=SUM(B1:B8)"},
	}
	data, err := WriteCSV(table)
	if err != nil {
		t.Fatalf("WriteCSV error = %v", err)
	}
	records, err := csv.NewReader(bytes.NewReader(data[3:])).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	want := [][]string{
		{"'=header", "金额"},
		{"'=1+1", "-12.3400"},
		{"'+SUM(A1)", "-0.5"},
		{"'@SUM(A1)", "'-1+1"},
		{"'\tTAB", "'-"},
		{"'\rCR", "'-12."},
		{"normal", "'-12.34.56"},
		{"", "***"},
		{"12.34", "A1"},
		{"合计", "'=SUM(B1:B8)"},
	}
	if len(records) != len(want) {
		t.Fatalf("CSV records = %d, want %d", len(records), len(want))
	}
	for r := range want {
		if len(records[r]) != len(want[r]) {
			t.Fatalf("record %d = %#v, want %#v", r, records[r], want[r])
		}
		for c := range want[r] {
			if records[r][c] != want[r][c] {
				t.Fatalf("record %d cell %d = %q, want %q", r, c, records[r][c], want[r][c])
			}
		}
	}
	if table.Headers[0] != "=header" || table.Rows[0][0] != "=1+1" || table.Totals[1] != "=SUM(B1:B8)" {
		t.Fatalf("WriteCSV mutated input table: %+v", table)
	}

	xlsxData, err := WriteXLSX(table)
	if err != nil {
		t.Fatalf("WriteXLSX error = %v", err)
	}
	sheet, _ := parseSheet(t, openXLSXZip(t, xlsxData))
	if got := sheet.Rows[1].Cells[0].Inline.Text; got != "=1+1" {
		t.Fatalf("XLSX cell sanitized = %q, want raw %q", got, "=1+1")
	}
	if got := sheet.Rows[3].Cells[1].Inline.Text; got != "-1+1" {
		t.Fatalf("XLSX cell = %q, want raw %q", got, "-1+1")
	}
}

func TestWriteCSVControlCharsPreserved(t *testing.T) {
	raw := "bad\x01byte\xffend"
	data, err := WriteCSV(Table{Headers: []string{"值"}, Rows: [][]string{{raw}}})
	if err != nil {
		t.Fatalf("WriteCSV error = %v", err)
	}
	records, err := csv.NewReader(bytes.NewReader(data[3:])).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if records[1][0] != raw {
		t.Fatalf("CSV control chars = %q, want raw %q", records[1][0], raw)
	}
}

type sheetXML struct {
	Rows []sheetRow `xml:"sheetData>row"`
}

type sheetRow struct {
	Ref   string      `xml:"r,attr"`
	Cells []sheetCell `xml:"c"`
}

type sheetCell struct {
	Ref    string `xml:"r,attr"`
	Type   string `xml:"t,attr"`
	Inline struct {
		Text string `xml:"t"`
	} `xml:"is"`
}

type contentTypesDoc struct {
	XMLName  xml.Name `xml:"Types"`
	Defaults []struct {
		Extension   string `xml:"Extension,attr"`
		ContentType string `xml:"ContentType,attr"`
	} `xml:"Default"`
	Overrides []struct {
		PartName    string `xml:"PartName,attr"`
		ContentType string `xml:"ContentType,attr"`
	} `xml:"Override"`
}

type relationshipsDoc struct {
	XMLName       xml.Name `xml:"Relationships"`
	Relationships []struct {
		ID     string `xml:"Id,attr"`
		Type   string `xml:"Type,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}

type workbookDoc struct {
	XMLName xml.Name `xml:"workbook"`
	Sheets  []struct {
		Name    string `xml:"name,attr"`
		SheetID string `xml:"sheetId,attr"`
		RID     string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
	} `xml:"sheets>sheet"`
}

func readZipFile(t *testing.T, archive *zip.Reader, name string) []byte {
	t.Helper()
	for _, file := range archive.File {
		if file.Name != name {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		raw, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return raw
	}
	t.Fatalf("xlsx missing %s", name)
	return nil
}

func openXLSXZip(t *testing.T, data []byte) *zip.Reader {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open xlsx zip: %v", err)
	}
	return archive
}

func parseSheet(t *testing.T, archive *zip.Reader) (sheetXML, []byte) {
	t.Helper()
	raw := readZipFile(t, archive, "xl/worksheets/sheet1.xml")
	var sheet sheetXML
	if err := xml.Unmarshal(raw, &sheet); err != nil {
		t.Fatalf("parse sheet1.xml: %v", err)
	}
	return sheet, raw
}

func TestWriteXLSX(t *testing.T) {
	data, err := WriteXLSX(sampleTable())
	if err != nil {
		t.Fatalf("WriteXLSX error = %v", err)
	}
	archive := openXLSXZip(t, data)
	names := map[string]bool{}
	for _, file := range archive.File {
		names[file.Name] = true
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"} {
		if !names[name] {
			t.Fatalf("xlsx missing %s", name)
		}
	}

	sheet, raw := parseSheet(t, archive)
	content := string(raw)
	if !strings.Contains(content, "单据号") || !strings.Contains(content, "12.3400") ||
		!strings.Contains(content, "合计") || !strings.Contains(content, "***") ||
		!strings.Contains(content, "&lt;tag&gt;&amp;") || !strings.Contains(content, `t="inlineStr"`) {
		t.Fatalf("sheet content missing expected inline strings: %s", content)
	}

	want := [][]string{
		{"单据号", "金额", "备注"},
		{"SO-1", "12.3400", "含,逗号\"与换行\n"},
		{"SO-2", "***", "<tag>&"},
		{"合计", "12.3400", ""},
	}
	if len(sheet.Rows) != len(want) {
		t.Fatalf("sheet rows = %d, want %d", len(sheet.Rows), len(want))
	}
	for r, wantRow := range want {
		row := sheet.Rows[r]
		if len(row.Cells) != len(wantRow) {
			t.Fatalf("row %d cells = %d, want %d", r+1, len(row.Cells), len(wantRow))
		}
		if row.Ref != strconv.Itoa(r+1) {
			t.Fatalf("row %d ref = %q", r+1, row.Ref)
		}
		for c, wantValue := range wantRow {
			cell := row.Cells[c]
			wantRef := columnName(c) + strconv.Itoa(r+1)
			if cell.Ref != wantRef {
				t.Fatalf("cell ref = %q, want %q", cell.Ref, wantRef)
			}
			if cell.Type != "inlineStr" {
				t.Fatalf("cell %s type = %q, want inlineStr", cell.Ref, cell.Type)
			}
			if cell.Inline.Text != wantValue {
				t.Fatalf("cell %s = %q, want %q", cell.Ref, cell.Inline.Text, wantValue)
			}
		}
	}
}

func TestWriteXLSXOOXMLLinkage(t *testing.T) {
	data, err := WriteXLSX(sampleTable())
	if err != nil {
		t.Fatalf("WriteXLSX error = %v", err)
	}
	archive := openXLSXZip(t, data)

	var types contentTypesDoc
	if err := xml.Unmarshal(readZipFile(t, archive, "[Content_Types].xml"), &types); err != nil {
		t.Fatalf("parse [Content_Types].xml: %v", err)
	}
	defaults := map[string]string{}
	for _, item := range types.Defaults {
		defaults[item.Extension] = item.ContentType
	}
	if defaults["rels"] != relsContentType || defaults["xml"] != xmlContentType {
		t.Fatalf("content type defaults = %#v", defaults)
	}
	overrides := map[string]string{}
	for _, item := range types.Overrides {
		overrides[item.PartName] = item.ContentType
	}
	if overrides["/xl/workbook.xml"] != workbookContentType || overrides["/xl/worksheets/sheet1.xml"] != worksheetContentType {
		t.Fatalf("content type overrides = %#v", overrides)
	}
	if len(overrides) != 2 {
		t.Fatalf("content type overrides = %#v, want 2 entries", overrides)
	}

	var rootRels relationshipsDoc
	if err := xml.Unmarshal(readZipFile(t, archive, "_rels/.rels"), &rootRels); err != nil {
		t.Fatalf("parse _rels/.rels: %v", err)
	}
	if len(rootRels.Relationships) != 1 {
		t.Fatalf("root relationships = %#v, want 1", rootRels.Relationships)
	}
	rootRel := rootRels.Relationships[0]
	if rootRel.ID != "rId1" || rootRel.Type != officeDocumentRelType || rootRel.Target != "xl/workbook.xml" {
		t.Fatalf("root relationship = %+v", rootRel)
	}

	var workbook workbookDoc
	if err := xml.Unmarshal(readZipFile(t, archive, "xl/workbook.xml"), &workbook); err != nil {
		t.Fatalf("parse xl/workbook.xml: %v", err)
	}
	if len(workbook.Sheets) != 1 {
		t.Fatalf("workbook sheets = %#v, want 1", workbook.Sheets)
	}
	sheet := workbook.Sheets[0]
	if sheet.Name != "数据" || sheet.SheetID != "1" || sheet.RID != "rId1" {
		t.Fatalf("workbook sheet = %+v", sheet)
	}

	var workbookRels relationshipsDoc
	if err := xml.Unmarshal(readZipFile(t, archive, "xl/_rels/workbook.xml.rels"), &workbookRels); err != nil {
		t.Fatalf("parse xl/_rels/workbook.xml.rels: %v", err)
	}
	if len(workbookRels.Relationships) != 1 {
		t.Fatalf("workbook relationships = %#v, want 1", workbookRels.Relationships)
	}
	sheetRel := workbookRels.Relationships[0]
	if sheetRel.ID != sheet.RID || sheetRel.ID != "rId1" || sheetRel.Type != worksheetRelType || sheetRel.Target != "worksheets/sheet1.xml" {
		t.Fatalf("worksheet relationship = %+v (sheet r:id %q)", sheetRel, sheet.RID)
	}
	if !strings.HasPrefix(sheetRel.Target, "worksheets/") {
		t.Fatalf("worksheet relationship target = %q", sheetRel.Target)
	}
	readZipFile(t, archive, "xl/"+sheetRel.Target)
}

func TestWriteXLSXColumnNames(t *testing.T) {
	cases := map[int]string{0: "A", 1: "B", 25: "Z", 26: "AA", 27: "AB", 51: "AZ", 52: "BA", 701: "ZZ", 702: "AAA"}
	for index, want := range cases {
		if got := columnName(index); got != want {
			t.Fatalf("columnName(%d) = %q, want %q", index, got, want)
		}
	}
}

func TestWriteXLSXEmptyTable(t *testing.T) {
	data, err := WriteXLSX(Table{})
	if err != nil {
		t.Fatalf("WriteXLSX empty error = %v", err)
	}
	archive := openXLSXZip(t, data)
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"} {
		readZipFile(t, archive, name)
	}
	sheet, _ := parseSheet(t, archive)
	if len(sheet.Rows) != 0 {
		t.Fatalf("empty sheet rows = %d, want 0: %+v", len(sheet.Rows), sheet.Rows)
	}
}

func TestWriteXLSXHeaderOnly(t *testing.T) {
	data, err := WriteXLSX(Table{Headers: []string{"列"}})
	if err != nil {
		t.Fatalf("WriteXLSX header-only error = %v", err)
	}
	sheet, _ := parseSheet(t, openXLSXZip(t, data))
	if len(sheet.Rows) != 1 || len(sheet.Rows[0].Cells) != 1 || sheet.Rows[0].Cells[0].Inline.Text != "列" {
		t.Fatalf("header-only sheet = %+v", sheet)
	}
	if sheet.Rows[0].Cells[0].Ref != "A1" {
		t.Fatalf("header-only cell ref = %q, want A1", sheet.Rows[0].Cells[0].Ref)
	}
}

func TestWriteXLSXWhitespaceAndCRLF(t *testing.T) {
	table := Table{
		Headers: []string{"  name  ", "备注"},
		Rows: [][]string{
			{"  leading and trailing  ", "line1\r\nline2"},
			{"\tmid\ttab", "plain"},
		},
	}
	data, err := WriteXLSX(table)
	if err != nil {
		t.Fatalf("WriteXLSX error = %v", err)
	}
	archive := openXLSXZip(t, data)
	sheet, raw := parseSheet(t, archive)
	if !strings.Contains(string(raw), `xml:space="preserve"`) {
		t.Fatal("sheet XML missing xml:space=\"preserve\"")
	}
	if got := sheet.Rows[0].Cells[0].Inline.Text; got != "  name  " {
		t.Fatalf("header cell = %q, want %q", got, "  name  ")
	}
	if got := sheet.Rows[1].Cells[0].Inline.Text; got != "  leading and trailing  " {
		t.Fatalf("spaced cell = %q, want %q", got, "  leading and trailing  ")
	}
	if got := sheet.Rows[1].Cells[1].Inline.Text; got != "line1\r\nline2" {
		t.Fatalf("CRLF cell = %q, want %q", got, "line1\r\nline2")
	}
	if got := sheet.Rows[2].Cells[0].Inline.Text; got != "\tmid\ttab" {
		t.Fatalf("tab cell = %q, want %q", got, "\tmid\ttab")
	}
}

func TestWriteXLSXControlCharacters(t *testing.T) {
	raw := "bad\x01byte\xffend"
	table := Table{Headers: []string{"控制字符"}, Rows: [][]string{{raw}}}
	data, err := WriteXLSX(table)
	if err != nil {
		t.Fatalf("WriteXLSX error = %v", err)
	}
	archive := openXLSXZip(t, data)
	sheet, sheetRaw := parseSheet(t, archive)
	if bytes.Contains(sheetRaw, []byte{0x01}) || bytes.Contains(sheetRaw, []byte{0xff}) {
		t.Fatalf("sheet XML contains raw illegal bytes: %q", sheetRaw)
	}
	got := sheet.Rows[1].Cells[0].Inline.Text
	if strings.ContainsRune(got, '\x01') || strings.Contains(got, "\xff") {
		t.Fatalf("cell still contains illegal characters: %q", got)
	}
	if !strings.Contains(got, "\uFFFD") {
		t.Fatalf("cell = %q, want U+FFFD replacement characters", got)
	}
}

func TestWriteXLSXLargeTable(t *testing.T) {
	const rowCount = 5000
	rows := make([][]string, rowCount)
	for i := 0; i < rowCount; i++ {
		rows[i] = []string{fmt.Sprintf("R-%04d", i), strconv.Itoa(i), "value"}
	}
	rows[rowCount-1] = []string{"LAST", "4999", "最后一行"}
	table := Table{
		Headers: []string{"编号", "序号", "备注"},
		Rows:    rows,
		Totals:  []string{"合计", "", ""},
	}
	data, err := WriteXLSX(table)
	if err != nil {
		t.Fatalf("WriteXLSX large error = %v", err)
	}
	sheet, _ := parseSheet(t, openXLSXZip(t, data))
	if len(sheet.Rows) != rowCount+2 {
		t.Fatalf("large sheet rows = %d, want %d", len(sheet.Rows), rowCount+2)
	}
	lastDataRow := sheet.Rows[rowCount]
	if lastDataRow.Ref != strconv.Itoa(rowCount+1) {
		t.Fatalf("last data row ref = %q, want %d", lastDataRow.Ref, rowCount+1)
	}
	if len(lastDataRow.Cells) != 3 {
		t.Fatalf("last data row cells = %d, want 3", len(lastDataRow.Cells))
	}
	lastRowRef := strconv.Itoa(rowCount + 1)
	wantRefs := []string{"A" + lastRowRef, "B" + lastRowRef, "C" + lastRowRef}
	wantValues := []string{"LAST", "4999", "最后一行"}
	for i, cell := range lastDataRow.Cells {
		if cell.Ref != wantRefs[i] {
			t.Fatalf("last cell %d ref = %q, want %q", i, cell.Ref, wantRefs[i])
		}
		if cell.Inline.Text != wantValues[i] {
			t.Fatalf("last cell %d = %q, want %q", i, cell.Inline.Text, wantValues[i])
		}
	}
	totalsRow := sheet.Rows[rowCount+1]
	if totalsRow.Ref != strconv.Itoa(rowCount+2) || totalsRow.Cells[0].Ref != "A"+strconv.Itoa(rowCount+2) || totalsRow.Cells[0].Inline.Text != "合计" {
		t.Fatalf("large sheet totals row = %+v", totalsRow)
	}
}
