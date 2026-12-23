package mcp

import (
	"encoding/xml"
	"fmt"
	"strings"
)

const drawingNS = "http://schemas.openxmlformats.org/drawingml/2006/main"
const slideNamespaces = ` xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="` + drawingNS + `" xmlns:r="` + relNS + `"`
const shapeTree = `<p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>`
const treeEnd = `</p:spTree></p:cSld>`
const colors = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`

func slideTheme() string {
	var b strings.Builder
	b.WriteString(`<a:theme xmlns:a="` + drawingNS + `" name="ai-org"><a:themeElements><a:clrScheme name="ai-org">`)
	for i, key := range strings.Fields("dk1 lt1 dk2 lt2 accent1 accent2 accent3 accent4 accent5 accent6 hlink folHlink") {
		rgb := []string{"000000", "FFFFFF", "143453", "EEF5FA", "087965", "233D52", "3672B1", "829D41", "C46D36", "775096", "0066CC", "665599"}[i]
		fmt.Fprintf(&b, `<a:%s><a:srgbClr val="%s"/></a:%s>`, key, rgb, key)
	}
	b.WriteString(`</a:clrScheme><a:fontScheme name="Yu Gothic">`)
	for _, font := range []string{"majorFont", "minorFont"} {
		fmt.Fprintf(&b, `<a:%s><a:latin typeface="Yu Gothic"/><a:ea typeface="Yu Gothic"/><a:cs typeface="Arial"/></a:%s>`, font, font)
	}
	const fill = `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	b.WriteString(`</a:fontScheme><a:fmtScheme name="Simple"><a:fillStyleLst>` + strings.Repeat(fill, 3) + `</a:fillStyleLst><a:lnStyleLst>` + strings.Repeat("<a:ln>"+fill+"</a:ln>", 3) + `</a:lnStyleLst><a:effectStyleLst>` + strings.Repeat("<a:effectStyle><a:effectLst/></a:effectStyle>", 3) + `</a:effectStyleLst><a:bgFillStyleLst>` + strings.Repeat(fill, 3) + `</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>`)
	return b.String()
}

func slideRelation(id int, kind, target string) string {
	return fmt.Sprintf(`<Relationship Id="rId%d" Type="%s/%s" Target="%s"/>`, id, relNS, kind, target)
}
func slideType(path, kind string) string {
	return fmt.Sprintf(`<Override PartName="/ppt/%s.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.%s+xml"/>`, path, kind)
}
func presentation(task string) ([]byte, error) {
	plan, e := parsePC("powerpoint", task)
	if e != nil {
		return nil, e
	}
	const master = "slideMasters/slideMaster1.xml"
	const layout = "slideLayouts/slideLayout1.xml"
	const end = "</Relationships>"
	parts := []officePart{
		{"_rels/.rels", relRoot + slideRelation(1, "officeDocument", "ppt/presentation.xml") + end},
		{"ppt/theme/theme1.xml", slideTheme()},
		{"ppt/" + master, "<p:sldMaster" + slideNamespaces + ">" + shapeTree + treeEnd + colors + `<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst></p:sldMaster>`},
		{"ppt/slideMasters/_rels/slideMaster1.xml.rels", relRoot + slideRelation(1, "slideLayout", "../"+layout) + slideRelation(2, "theme", "../theme/theme1.xml") + end},
		{"ppt/" + layout, "<p:sldLayout" + slideNamespaces + ` type="blank" preserve="1">` + shapeTree + treeEnd + "</p:sldLayout>"},
		{"ppt/slideLayouts/_rels/slideLayout1.xml.rels", relRoot + slideRelation(1, "slideMaster", "../"+master) + end},
	}
	types := officeTypes + slideType("presentation", "presentation.main") + slideType("slideMasters/slideMaster1", "slideMaster") + slideType("slideLayouts/slideLayout1", "slideLayout") + `<Override PartName="/ppt/theme/theme1.xml" ContentType="application/vnd.openxmlformats-officedocument.theme+xml"/>`
	rels := relRoot + slideRelation(1, "slideMaster", master)
	main := "<p:presentation" + slideNamespaces + `><p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst><p:sldIdLst>`
	for i, row := range plan.Rows {
		content, e := slidePage(i+1, row)
		if e != nil {
			return nil, e
		}
		name := fmt.Sprintf("slide%d", i+1)
		types += slideType("slides/"+name, "slide")
		rels += slideRelation(i+2, "slide", "slides/"+name+".xml")
		main += fmt.Sprintf(`<p:sldId id="%d" r:id="rId%d"/>`, 256+i, i+2)
		parts = append(parts, officePart{"ppt/slides/" + name + ".xml", content}, officePart{"ppt/slides/_rels/" + name + ".xml.rels", relRoot + slideRelation(1, "slideLayout", "../"+layout) + end})
	}
	main += `</p:sldIdLst><p:sldSz cx="12191695" cy="6858000"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>`
	return officeArchive(append(parts, officePart{"[Content_Types].xml", types + "</Types>"}, officePart{"ppt/presentation.xml", main}, officePart{"ppt/_rels/presentation.xml.rels", rels + end}))
}

func slidePage(index int, row []string) (string, error) {
	var b strings.Builder
	b.WriteString("<p:sld" + slideNamespaces + ">" + shapeTree)
	boxes := []struct {
		y, h, size  int
		text, color string
	}{
		{411480, 320040, 1300, fmt.Sprintf("ai-org     /     %02d", index), "087965"},
		{1005840, 1234440, 2700, row[0], "143453"},
		{2468880, 3977639, 1700, row[1], "233D52"},
	}
	for i, box := range boxes {
		if strings.ContainsAny(box.text, "\ufffe\uffff") {
			return "", ErrArguments
		}
		fmt.Fprintf(&b, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="TextBox %d"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="731520" y="%d"/><a:ext cx="10698480" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/></p:spPr><p:txBody><a:bodyPr wrap="square"><a:spAutoFit/></a:bodyPr><a:lstStyle/>`, i+2, i+1, box.y, box.h)
		for _, line := range strings.Split(box.text, "\n") {
			fmt.Fprintf(&b, `<a:p><a:pPr><a:defRPr sz="%d" b="%t"><a:solidFill><a:srgbClr val="%s"/></a:solidFill><a:latin typeface="Yu Gothic"/></a:defRPr></a:pPr><a:r><a:t>`, box.size, i == 1, box.color)
			if e := xml.EscapeText(&b, []byte(line)); e != nil {
				return "", e
			}
			b.WriteString("</a:t></a:r></a:p>")
		}
		b.WriteString("</p:txBody></p:sp>")
	}
	return b.String() + treeEnd + "</p:sld>", nil
}
