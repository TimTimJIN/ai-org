package mcp

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
)

type officePart struct{ name, xml string }

const relNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
const relRoot = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
const sheetNS = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"

func officeArchive(parts []officePart) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, part := range parts {
		w, e := z.Create(part.name)
		if e != nil {
			return nil, e
		}
		if _, e = io.WriteString(w, xml.Header+part.xml); e != nil {
			return nil, e
		}
	}
	if e := z.Close(); e != nil {
		return nil, e
	}
	return buf.Bytes(), nil
}

const sheetStyles = `<styleSheet xmlns="` + sheetNS + `">
<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><color rgb="FFFFFFFF"/><name val="Calibri"/></font></fonts>
<fills count="5"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>
<fill><patternFill patternType="solid"><fgColor rgb="FF143453"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor rgb="FFEEF5FA"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor rgb="FFFFFFFF"/></patternFill></fill></fills>
<borders count="1"><border/></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
<cellXfs count="4"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="1" fillId="2" borderId="0" xfId="0" applyFont="1" applyFill="1"/>
<xf numFmtId="0" fontId="0" fillId="3" borderId="0" xfId="0" applyFill="1" applyAlignment="1"><alignment vertical="top" wrapText="1"/></xf>
<xf numFmtId="0" fontId="0" fillId="4" borderId="0" xfId="0" applyFill="1" applyAlignment="1"><alignment vertical="top" wrapText="1"/></xf></cellXfs>
<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`

const officeTypes = `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>`

func spreadsheet(task string) ([]byte, error) {
	plan, e := parsePC("excel", task)
	if e != nil {
		return nil, e
	}
	sheet, e := worksheet(plan.Rows)
	if e != nil {
		return nil, e
	}
	return officeArchive([]officePart{
		{"[Content_Types].xml", officeTypes + `<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`},
		{"_rels/.rels", relRoot + `<Relationship Id="rId1" Type="` + relNS + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="` + sheetNS + `" xmlns:r="` + relNS + `"><sheets><sheet name="資料" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", relRoot + `<Relationship Id="rId1" Type="` + relNS + `/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="` + relNS + `/styles" Target="styles.xml"/></Relationships>`},
		{"xl/styles.xml", sheetStyles}, {"xl/worksheets/sheet1.xml", sheet},
	})
}

// Excel interprets _xNNNN_ in strings. Escape the leading underscore so
// literal input survives reopening. Never emit formula or hyperlink nodes.
var excelEscape = regexp.MustCompile(`_x[0-9a-fA-F]{4}_`)

func worksheet(rows [][]string) (string, error) {
	cols := 0
	for _, row := range rows {
		cols = max(cols, len(row))
	}
	var b strings.Builder
	area := fmt.Sprintf("A1:%c%d", 'A'+cols-1, len(rows))
	fmt.Fprintf(&b, `<worksheet xmlns="%s"><dimension ref="%s"/><sheetViews><sheetView showGridLines="0" workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/><selection pane="bottomLeft"/></sheetView></sheetViews><sheetFormatPr defaultRowHeight="15"/><cols><col min="1" max="%d" width="28.7109375" customWidth="1"/></cols><sheetData>`, sheetNS, area, cols)
	for i, row := range rows {
		style, height := 2+i%2, "42"
		if i == 0 {
			style, height = 1, "26.25"
		}
		fmt.Fprintf(&b, `<row r="%d" ht="%s" customHeight="1">`, i+1, height)
		for col, v := range row {
			if strings.ContainsAny(v, "\ufffe\uffff") {
				return "", ErrArguments
			}
			fmt.Fprintf(&b, `<c r="%c%d" s="%d" t="inlineStr"><is><t xml:space="preserve">`, 'A'+col, i+1, style)
			text := excelEscape.ReplaceAllStringFunc(v, func(s string) string { return "_x005F_" + s[1:] })
			if err := xml.EscapeText(&b, []byte(text)); err != nil {
				return "", err
			}
			b.WriteString("</t></is></c>")
		}
		b.WriteString("</row>")
	}
	b.WriteString("</sheetData>")
	if len(rows) > 1 {
		fmt.Fprintf(&b, `<autoFilter ref="%s"/>`, area)
	}
	b.WriteString("</worksheet>")
	return b.String(), nil
}

func (w ResearchWorker) runOfficeFixture(ctx context.Context, pc pcRun) (WorkerStep, error) {
	if (pc.Request.Operation != "excel" && pc.Request.Operation != "powerpoint") || !jobID.MatchString(pc.ID) {
		return WorkerStep{}, ErrArguments
	}
	return singleStep(w.runBound(ctx, nil, officeReport(pc.Request.Operation), &pc))
}

func officeReport(op string) FixtureReport {
	return func(_ context.Context, task string, _ func() error) ([]byte, error) {
		if op == "powerpoint" {
			return presentation(task)
		}
		return spreadsheet(task)
	}
}
