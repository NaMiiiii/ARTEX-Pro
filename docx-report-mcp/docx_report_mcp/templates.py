"""文档模板与全局字体。

中文排版关键点：python-docx 设置 style.font.name 只写 w:ascii / w:hAnsi，
中文字符回落到 Word 默认西文字体，必须显式给样式写 w:eastAsia（见 _style_east_asia）。
正文用宋体，标题用黑体；西文与数字用 Times New Roman（报告惯例）。
"""

from __future__ import annotations

import datetime as _dt

from docx import Document
from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.oxml.ns import qn
from docx.shared import Pt, RGBColor

TEMPLATES = {
    "blank": "空白文档（应用授权漏洞验证报告排版规格）",
    "pentest-report": "漏洞复测报告模板（封面仅标题 + 排版规格）",
}

RGB_COLOR_HEADING = RGBColor(0x1F, 0x3A, 0x5F)
RGB_COLOR_CAPTION = RGBColor(0x66, 0x6B, 0x73)


def _style_east_asia(style, east: str) -> None:
    rpr = style.element.get_or_add_rPr()
    rfonts = rpr.get_or_add_rFonts()
    rfonts.set(qn("w:eastAsia"), east)


def _run_east_asia(run, east: str = "微软雅黑", ascii_font: str = "微软雅黑") -> None:
    run.font.name = ascii_font
    rpr = run._element.get_or_add_rPr()
    rfonts = rpr.get_or_add_rFonts()
    rfonts.set(qn("w:eastAsia"), east)


def apply_global_fonts(doc: Document) -> None:
    """排版规格（授权漏洞验证报告模板）：
    正文微软雅黑 10pt 段后 4pt 行距 1.15；Heading 1 微软雅黑 16pt 加粗 #1F3A5F
    段前 24pt；Heading 2 13pt 加粗同色段前 10pt；Heading 3-4 同风格递减。
    """
    normal = doc.styles["Normal"]
    normal.font.name = "微软雅黑"
    normal.font.size = Pt(10)
    _style_east_asia(normal, "微软雅黑")
    normal.paragraph_format.space_after = Pt(4)
    normal.paragraph_format.line_spacing = 1.15

    title = doc.styles["Title"]
    title.font.name = "微软雅黑"
    title.font.size = Pt(22)
    title.font.bold = True
    title.font.color.rgb = RGBColor(0x1F, 0x3A, 0x5F)
    _style_east_asia(title, "微软雅黑")

    heading_specs = {
        1: (Pt(16), Pt(24)),
        2: (Pt(13), Pt(10)),
        3: (Pt(12), Pt(8)),
        4: (Pt(11), Pt(6)),
    }
    for level, (size, before) in heading_specs.items():
        style = doc.styles[f"Heading {level}"]
        style.font.name = "微软雅黑"
        style.font.size = size
        style.font.bold = True
        style.font.color.rgb = RGB_COLOR_HEADING
        _style_east_asia(style, "微软雅黑")
        style.paragraph_format.space_before = before
        style.paragraph_format.space_after = Pt(4)


def _pentest_cover(doc: Document, title: str, author: str, cover: dict) -> None:
    """封面：仅标题（网站 title + 漏洞名称），无任何元信息字段，页尾分页。"""
    for _ in range(6):
        doc.add_paragraph()

    display_title = title or cover.get("title") or "漏洞复测报告"
    p = doc.add_paragraph()
    p.alignment = WD_ALIGN_PARAGRAPH.CENTER
    run = p.add_run(display_title)
    run.font.size = Pt(28)
    run.font.bold = True
    _run_east_asia(run)

    doc.add_page_break()


def apply_template(template: str, title: str, author: str, cover: dict) -> Document:
    """按模板创建文档实例。模板名见 TEMPLATES。"""
    doc = Document()
    apply_global_fonts(doc)
    props = doc.core_properties
    if title:
        props.title = title
    if author:
        props.author = author
    props.created = _dt.datetime.now(_dt.timezone.utc)

    if template == "pentest-report":
        _pentest_cover(doc, title, author, cover)
    elif template != "blank":
        raise ValueError(f"未知模板: {template}")
    return doc


def document_outline(doc: Document) -> list[dict]:
    """读取文档标题大纲（Title / Heading N），供 docx_info 展示结构。"""
    outline: list[dict] = []
    for para in doc.paragraphs:
        name = (para.style.name or "") if para.style is not None else ""
        level: int | None = None
        if name == "Title":
            level = 0
        elif name.startswith("Heading "):
            try:
                level = int(name.split(" ", 1)[1])
            except ValueError:
                level = None
        if level is not None and para.text.strip():
            outline.append({"level": level, "text": para.text.strip()})
    return outline
