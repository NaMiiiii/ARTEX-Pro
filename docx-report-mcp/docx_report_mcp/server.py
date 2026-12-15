"""docx-report MCP 工具定义（FastMCP，stdio）。

设计原则（开发文档 3.2）：少量粗粒度工具，减少 agent 轮次；文档状态落盘，
每个工具调用直接读写 .docx 文件，服务进程内不持有跨调用状态——同一文档可被
多次 add_blocks 安全追加，也不会因进程重启丢状态。

所有工具统一返回 JSON 字符串（ok / error / 附加信息），模型可直接解析。
"""

from __future__ import annotations

import hashlib
import json
from datetime import datetime, timezone
from pathlib import Path

from docx import Document
from docx.oxml.ns import qn

from . import __version__
from .blocks import (
    MAX_BLOCKS_PER_CALL,
    _has_field,
    add_page_number_field,
    add_toc_field,
    render_block,
)
from .paths import PathError, allowed_roots, resolve
from .templates import TEMPLATES, apply_template, document_outline

from mcp.server.fastmcp import FastMCP

mcp = FastMCP("docx-report")


def _result(target: Path, **extra) -> str:
    stat = target.stat()
    return json.dumps(
        {
            "ok": True,
            "path": str(target),
            "size_bytes": stat.st_size,
            "sha256": hashlib.sha256(target.read_bytes()).hexdigest(),
            **extra,
        },
        ensure_ascii=False,
    )


def _error(err: Exception) -> str:
    return json.dumps({"ok": False, "error": str(err)}, ensure_ascii=False)


@mcp.tool()
def docx_info(path: str = "") -> str:
    """列出可用模板与允许写入的根目录；给定 path 时返回该文档的大纲（标题树）与元信息。"""
    try:
        info: dict = {
            "ok": True,
            "server_version": __version__,
            "templates": TEMPLATES,
            "allowed_roots": [str(r) for r in allowed_roots()],
            "max_blocks_per_call": MAX_BLOCKS_PER_CALL,
        }
        if path.strip():
            target = resolve(path, must_exist=True)
            if target.suffix.lower() != ".docx":
                return _error(ValueError("仅支持 .docx 文件"))
            doc = Document(str(target))
            stat = target.stat()
            info["document"] = {
                "path": str(target),
                "size_bytes": stat.st_size,
                "modified": datetime.fromtimestamp(
                    stat.st_mtime, tz=timezone.utc
                ).isoformat(),
                "title": doc.core_properties.title or "",
                "author": doc.core_properties.author or "",
                "outline": document_outline(doc),
            }
        return json.dumps(info, ensure_ascii=False)
    except PathError as e:
        return _error(e)
    except Exception as e:  # 文档损坏等底层错误统一暴露给模型
        return _error(e)


@mcp.tool()
def docx_create(
    path: str,
    template: str = "pentest-report",
    title: str = "",
    author: str = "",
    cover: dict | None = None,
) -> str:
    """创建新的 Word(.docx) 文档。template 可用 pentest-report（封面+样式）或 blank。
    cover 为封面对象，可选键: title/client(委托单位)/tester(测试单位)/target(测试目标)/
    period(测试周期)/classification(密级)/version(版本)/date(日期)。"""
    try:
        target = resolve(path)
        if target.suffix.lower() != ".docx":
            return _error(ValueError("文件扩展名必须为 .docx"))
        if target.exists():
            return _error(ValueError(f"文件已存在: {path}（追加内容请用 docx_add_blocks）"))
        doc = apply_template(template, title=title, author=author, cover=cover or {})
        target.parent.mkdir(parents=True, exist_ok=True)
        doc.save(str(target))
        return _result(target, template=template)
    except PathError as e:
        return _error(e)
    except Exception as e:
        return _error(e)


@mcp.tool()
def docx_add_blocks(path: str, blocks: list[dict]) -> str:
    """向已有文档追加一批内容块。block.type 支持:
    heading(level 1-4) / paragraph(style 可选) / table(headers+rows+caption) /
    image(path+width_cm+caption+timestamp，图片须在工作区内，timestamp 会以红字
    叠加到截图右上角) / packet_image(cmd 终端风格数据包截图：command=curl 命令，
    或 request=原始 HTTP 请求 + url=站点基址自动转 curl；output=响应输出，或
    response=原始 HTTP 响应自动提取；timestamp 叠加右上角，caption 图注) /
    code(等宽底纹块) / page_break / toc(目录域)。单次最多 200 个块。"""
    try:
        if not isinstance(blocks, list):
            return _error(ValueError("blocks 需为数组"))
        if len(blocks) > MAX_BLOCKS_PER_CALL:
            return _error(
                ValueError(f"单次最多 {MAX_BLOCKS_PER_CALL} 个块，请分多次调用")
            )
        target = resolve(path, must_exist=True)
        doc = Document(str(target))
        for i, block in enumerate(blocks):
            render_block(doc, block)
        doc.save(str(target))
        return _result(target, blocks_applied=len(blocks))
    except PathError as e:
        return _error(e)
    except Exception as e:
        return _error(e)


@mcp.tool()
def docx_finalize(
    path: str,
    toc: bool = False,
    header: str = "",
    footer: str = "",
    page_numbers: bool = False,
) -> str:
    """收尾：写页眉/页脚文本、页码域、目录域（文档中尚无目录域时插到文首），
    保存并返回文件大小与 sha256。目录在 Word 打开后按 F9 更新域生成。"""
    try:
        target = resolve(path, must_exist=True)
        doc = Document(str(target))

        section = doc.sections[0]
        if header:
            for run in list(section.header.paragraphs[0].runs):
                run.text = ""
            section.header.paragraphs[0].add_run(header)
        if footer or page_numbers:
            para = section.footer.paragraphs[0]
            if footer:
                para.add_run(footer)
            if page_numbers:
                if footer:
                    para.add_run("　—　")
                add_page_number_field(para)

        toc_present = _has_field(doc, "TOC")
        if toc and not toc_present:
            if doc.paragraphs:
                holder = doc.paragraphs[0].insert_paragraph_before()
                add_toc_field(holder)
            else:
                add_toc_field(doc.add_paragraph())

        doc.save(str(target))
        return _result(target, toc=toc or toc_present, header=header, page_numbers=page_numbers)
    except PathError as e:
        return _error(e)
    except Exception as e:
        return _error(e)
