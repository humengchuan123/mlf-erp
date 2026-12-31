// Package tabular renders simple tables as CSV and minimal OOXML XLSX files
// using only the Go standard library.
package tabular

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"strings"
)

// Table is a header row, data rows and an optional totals row.
type Table struct {
	Headers []string
	Rows    [][]string
	Totals  []string
}

// WriteCSV encodes the table as UTF-8 CSV with a BOM and RFC 4180 escaping.
func WriteCSV(table Table) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	writer := csv.NewWriter(&buf)
	if err := writer.Write(table.Headers); err != nil {
		return nil, err
	}
	for _, row := range table.Rows {
		if err := writer.Write(row); err != nil {
			return nil, err
		}
	}
	if len(table.Totals) > 0 {
		if err := writer.Write(table.Totals); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteXLSX encodes the table as a minimal single-sheet OOXML workbook whose
// cells are inline strings.
func WriteXLSX(table Table) ([]byte, error) {
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)

	files := []struct {
		name    string
		content string
	}{
		{"[Content_Types].xml", contentTypesXML},
		{"_rels/.rels", rootRelsXML},
		{"xl/workbook.xml", workbookXML},
		{"xl/_rels/workbook.xml.rels", workbookRelsXML},
		{"xl/worksheets/sheet1.xml", buildSheetXML(table)},
	}
	for _, file := range files {
		writer, err := archive.Create(file.name)
		if err != nil {
			_ = archive.Close()
			return nil, err
		}
		if _, err := writer.Write([]byte(file.content)); err != nil {
			_ = archive.Close()
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildSheetXML(table Table) string {
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	rowIndex := 1
	writeRow := func(cells []string) {
		sheet.WriteString(fmt.Sprintf(`<row r="%d">`, rowIndex))
		for colIndex, cell := range cells {
			ref := fmt.Sprintf("%s%d", columnName(colIndex), rowIndex)
			sheet.WriteString(fmt.Sprintf(`<c r="%s" t="inlineStr"><is><t xml:space="preserve">`, ref))
			var escaped bytes.Buffer
			_ = xml.EscapeText(&escaped, []byte(cell))
			sheet.WriteString(escaped.String())
			sheet.WriteString(`</t></is></c>`)
		}
		sheet.WriteString(`</row>`)
		rowIndex++
	}
	writeRow(table.Headers)
	for _, row := range table.Rows {
		writeRow(row)
	}
	if len(table.Totals) > 0 {
		writeRow(table.Totals)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	return sheet.String()
}

func columnName(index int) string {
	index++
	var result strings.Builder
	for index > 0 {
		index--
		result.WriteByte(byte('A' + index%26))
		index /= 26
	}
	bytes := []byte(result.String())
	for i, j := 0, len(bytes)-1; i < j; i, j = i+1, j-1 {
		bytes[i], bytes[j] = bytes[j], bytes[i]
	}
	return string(bytes)
}

const contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`

const rootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`

const workbookXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="数据" sheetId="1" r:id="rId1"/></sheets></workbook>`

const workbookRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`
