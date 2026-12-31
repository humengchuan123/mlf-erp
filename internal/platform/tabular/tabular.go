// Package tabular renders simple tables as CSV and minimal OOXML XLSX files
// using only the Go standard library.
//
// Callers are responsible for respecting output format limits: Excel supports
// at most 1,048,576 rows, 16,384 columns and 32,767 characters per cell. The
// reporting service caps exported data rows at 50,000.
package tabular

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Table is a header row, data rows and an optional totals row.
type Table struct {
	Headers []string
	Rows    [][]string
	Totals  []string
}

var plainSignedDecimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// sanitizeCSVCell guards against spreadsheet formula injection. Cells starting
// with '=', '+', '@', '\t' or '\r', and cells starting with '-' that are not
// plain signed decimal numbers, are prefixed with a single quote. This guard
// applies to CSV only: XLSX inline strings are left untouched, and sanitized
// CSV text intentionally differs from the API/raw text by the leading quote.
func sanitizeCSVCell(cell string) string {
	if cell == "" {
		return cell
	}
	switch cell[0] {
	case '=', '+', '@', '\t', '\r':
		return "'" + cell
	case '-':
		if plainSignedDecimal.MatchString(cell) {
			return cell
		}
		return "'" + cell
	default:
		return cell
	}
}

func sanitizeCSVRow(cells []string) []string {
	if len(cells) == 0 {
		return cells
	}
	sanitized := make([]string, len(cells))
	for i, cell := range cells {
		sanitized[i] = sanitizeCSVCell(cell)
	}
	return sanitized
}

// WriteCSV encodes the table as UTF-8 CSV with a BOM and RFC 4180 escaping.
// A completely empty table yields only the UTF-8 BOM.
//
// CSV cells are sanitized against spreadsheet formula injection (see
// sanitizeCSVCell), so dangerous cells gain a leading single quote and
// intentionally differ from the API/raw text. XLSX output is not sanitized.
// Raw control characters are preserved in CSV.
func WriteCSV(table Table) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	if len(table.Headers) == 0 && len(table.Rows) == 0 && len(table.Totals) == 0 {
		return buf.Bytes(), nil
	}
	writer := csv.NewWriter(&buf)
	if err := writer.Write(sanitizeCSVRow(table.Headers)); err != nil {
		return nil, err
	}
	for _, row := range table.Rows {
		if err := writer.Write(sanitizeCSVRow(row)); err != nil {
			return nil, err
		}
	}
	if len(table.Totals) > 0 {
		if err := writer.Write(sanitizeCSVRow(table.Totals)); err != nil {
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
// cells are inline strings. Worksheet XML is streamed directly into the zip
// entry. A completely empty table produces a valid workbook with an empty
// sheet.
//
// Cells are written as raw text without CSV formula sanitization. The XML 1.0
// escaping performed by xml.EscapeText replaces XML 1.0-illegal control
// characters and invalid UTF-8 bytes with U+FFFD, whereas CSV preserves raw
// text.
func WriteXLSX(table Table) ([]byte, error) {
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)

	static := []struct {
		name    string
		content string
	}{
		{"[Content_Types].xml", contentTypesXML},
		{"_rels/.rels", rootRelsXML},
		{"xl/workbook.xml", workbookXML},
		{"xl/_rels/workbook.xml.rels", workbookRelsXML},
	}
	for _, file := range static {
		if err := writeZipEntry(archive, file.name, file.content); err != nil {
			_ = archive.Close()
			return nil, err
		}
	}
	sheet, err := archive.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		_ = archive.Close()
		return nil, err
	}
	if err := writeSheetXML(sheet, table); err != nil {
		_ = archive.Close()
		return nil, err
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeZipEntry(archive *zip.Writer, name, content string) error {
	writer, err := archive.Create(name)
	if err != nil {
		return err
	}
	_, err = io.WriteString(writer, content)
	return err
}

type sheetStream struct {
	writer *bufio.Writer
	err    error
}

func (s *sheetStream) writeString(value string) {
	if s.err != nil {
		return
	}
	_, s.err = s.writer.WriteString(value)
}

func (s *sheetStream) writeEscaped(value string) {
	if s.err != nil {
		return
	}
	s.err = xml.EscapeText(s.writer, []byte(value))
}

func writeSheetXML(out io.Writer, table Table) error {
	stream := &sheetStream{writer: bufio.NewWriter(out)}
	stream.writeString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	stream.writeString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	rowIndex := 1
	writeRow := func(cells []string) {
		stream.writeString(`<row r="`)
		stream.writeString(strconv.Itoa(rowIndex))
		stream.writeString(`">`)
		for colIndex, cell := range cells {
			stream.writeString(`<c r="`)
			stream.writeString(columnName(colIndex))
			stream.writeString(strconv.Itoa(rowIndex))
			stream.writeString(`" t="inlineStr"><is><t xml:space="preserve">`)
			stream.writeEscaped(cell)
			stream.writeString(`</t></is></c>`)
		}
		stream.writeString(`</row>`)
		rowIndex++
	}
	if len(table.Headers) > 0 {
		writeRow(table.Headers)
	}
	for _, row := range table.Rows {
		writeRow(row)
	}
	if len(table.Totals) > 0 {
		writeRow(table.Totals)
	}
	stream.writeString(`</sheetData></worksheet>`)
	if stream.err != nil {
		return stream.err
	}
	return stream.writer.Flush()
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
