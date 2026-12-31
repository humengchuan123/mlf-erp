package tabular

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
	"testing"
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
	records, err := csv.NewReader(bytes.NewReader(data[3:])).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("CSV records = %d, want 2 (no totals row)", len(records))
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

func TestWriteXLSX(t *testing.T) {
	data, err := WriteXLSX(sampleTable())
	if err != nil {
		t.Fatalf("WriteXLSX error = %v", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open xlsx zip: %v", err)
	}
	names := map[string]bool{}
	for _, file := range archive.File {
		names[file.Name] = true
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"} {
		if !names[name] {
			t.Fatalf("xlsx missing %s", name)
		}
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels"} {
		var v struct {
			XMLName xml.Name
		}
		if err := xml.Unmarshal(readZipFile(t, archive, name), &v); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		if v.XMLName.Local == "" {
			t.Fatalf("%s has empty root element", name)
		}
	}

	raw := readZipFile(t, archive, "xl/worksheets/sheet1.xml")
	content := string(raw)
	if !strings.Contains(content, "单据号") || !strings.Contains(content, "12.3400") ||
		!strings.Contains(content, "合计") || !strings.Contains(content, "***") ||
		!strings.Contains(content, "&lt;tag&gt;&amp;") || !strings.Contains(content, `t="inlineStr"`) {
		t.Fatalf("sheet content missing expected inline strings: %s", content)
	}

	var sheet sheetXML
	if err := xml.Unmarshal(raw, &sheet); err != nil {
		t.Fatalf("parse sheet1.xml: %v", err)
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
			if cell.Type != "inlineStr" {
				t.Fatalf("cell %s type = %q, want inlineStr", cell.Ref, cell.Type)
			}
			if cell.Inline.Text != wantValue {
				t.Fatalf("cell %s = %q, want %q", cell.Ref, cell.Inline.Text, wantValue)
			}
		}
	}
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
	data, err := WriteXLSX(Table{Headers: []string{"列"}})
	if err != nil {
		t.Fatalf("WriteXLSX empty error = %v", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open empty xlsx zip: %v", err)
	}
	var sheet sheetXML
	if err := xml.Unmarshal(readZipFile(t, archive, "xl/worksheets/sheet1.xml"), &sheet); err != nil {
		t.Fatalf("parse empty sheet1.xml: %v", err)
	}
	if len(sheet.Rows) != 1 || len(sheet.Rows[0].Cells) != 1 || sheet.Rows[0].Cells[0].Inline.Text != "列" {
		t.Fatalf("empty sheet = %+v", sheet)
	}
}
