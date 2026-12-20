"""Fixed local outputs and a disposable, read-only browser session."""
from io import BytesIO

from pc_tasks import PCError, SITES


def spreadsheet(rows):
    import xlsxwriter
    stream = BytesIO()
    with xlsxwriter.Workbook(stream, {"in_memory": True, "strings_to_formulas": False,
                                      "strings_to_urls": False}) as book:
        sheet = book.add_worksheet("資料")
        sheet.freeze_panes(1, 0)
        sheet.hide_gridlines(2)
        cols = max(map(len, rows))
        sheet.set_column(0, cols - 1, 28)
        header = book.add_format({"bold": True, "bg_color": "#143453", "font_color": "white"})
        formats = [book.add_format({"text_wrap": True, "valign": "top", "bg_color": color})
                   for color in ("#EEF5FA", "#FFFFFF")]
        for r, row in enumerate(rows):
            sheet.set_row(r, 26 if r == 0 else 42)
            for c, text in enumerate(row):
                sheet.write_string(r, c, text, header if not r else formats[r % 2])
        if len(rows) > 1:
            sheet.autofilter(0, 0, len(rows) - 1, cols - 1)
    return stream.getvalue()


def slides(rows):
    from pptx import Presentation
    from pptx.util import Inches, Pt
    from pptx.dml.color import RGBColor
    pres = Presentation()
    pres.slide_width, pres.slide_height = Inches(13.333), Inches(7.5)
    for n, (title, body) in enumerate(rows, 1):
        slide = pres.slides.add_slide(pres.slide_layouts[6])
        for y, height, size, text, color in (
            (.45, .35, 13, f"ai-org     /     {n:02d}", "087965"),
            (1.1, 1.35, 27, title, "143453"), (2.7, 4.35, 17, body, "233D52")):
            frame = slide.shapes.add_textbox(Inches(.8), Inches(y), Inches(11.7), Inches(height)).text_frame
            frame.word_wrap = True
            frame.text = text
            for p in frame.paragraphs:
                p.font.name = "Yu Gothic"
                p.font.size = Pt(size)
                p.font.bold = size >= 26
                p.font.color.rgb = RGBColor.from_string(color)
    stream = BytesIO()
    pres.save(stream)
    return stream.getvalue()


def browse(url, check):
    from playwright.sync_api import sync_playwright
    if url not in SITES.values():
        raise ValueError("Not an allowed site")
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="msedge", headless=False, chromium_sandbox=True)
        try:
            context = browser.new_context(java_script_enabled=False, accept_downloads=False,
                                          service_workers="block", permissions=[])
            page = context.new_page()

            def allow_document(route):
                req = route.request
                if req.url != url or req.method != "GET" or req.resource_type != "document":
                    return route.abort()
                response = route.fetch(max_redirects=0, timeout=15000)
                if response.status != 200 or "text/html" not in response.headers.get("content-type", ""):
                    return route.abort()
                route.fulfill(response=response)

            context.route("**/*", allow_document)
            check()
            page.goto(url, timeout=25000)
            check()
            if page.url != url:
                raise PCError("許可されていない移動先です。")
            return (url + "\n\n" + page.locator("body").inner_text(timeout=5000)[:30000]).encode("utf-8")
        finally:
            browser.close()


def generate(op, payload, check):
    check()
    if op == "excel":
        return "xlsx", spreadsheet(payload)
    if op == "powerpoint":
        return "pptx", slides(payload)
    if op == "browser":
        return "txt", browse(payload, check)
    raise ValueError("Unknown operation")
