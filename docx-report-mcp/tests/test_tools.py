"""工具层单测：docx_create / docx_add_blocks / docx_finalize / docx_info 全链路。

通过 getattr(fn, "fn", fn) 兼容不同版本 FastMCP 装饰器（有的版本返回包装对象）。
"""

from __future__ import annotations

import base64
import json

import pytest
from docx import Document

import docx_report_mcp.server as server

# 1x1 透明 PNG
PNG_1PX = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJ"
    "AAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
)


def _tool(fn):
    return getattr(fn, "fn", fn)


@pytest.fixture()
def root(tmp_path, monkeypatch):
    monkeypatch.setenv("ARTEX_DOCX_MCP_ROOTS", str(tmp_path))
    assets = tmp_path / "screenshots"
    assets.mkdir()
    (assets / "shot.png").write_bytes(PNG_1PX)
    return tmp_path


def _ok(raw: str) -> dict:
    data = json.loads(raw)
    assert data.get("ok") is True, data
    return data


def _fail(raw: str) -> dict:
    data = json.loads(raw)
    assert data.get("ok") is False, data
    return data


DOC = "reports/渗透测试报告.docx"


def test_create_pentest_template(root):
    data = _ok(_tool(server.docx_create)(
        DOC, template="pentest-report", title="XX 系统 SQL 注入漏洞复测报告",
        author="ARTEX", cover={"client": "某客户", "classification": "内部资料"},
    ))
    assert data["size_bytes"] > 0
    doc = Document(str(root / DOC))
    assert doc.core_properties.title == "XX 系统 SQL 注入漏洞复测报告"
    texts = "\n".join(p.text for p in doc.paragraphs)
    assert "XX 系统 SQL 注入漏洞复测报告" in texts
    # 封面只保留标题，不渲染任何元信息字段
    assert "委托单位" not in texts
    assert "密级" not in texts
    assert "日期" not in texts


def test_create_blank_and_full_pipeline(root):
    _ok(_tool(server.docx_create)(DOC, template="blank", title="空白基线"))
    blocks = [
        {"type": "heading", "level": 1, "text": "一、信息汇总"},
        {"type": "paragraph", "text": "本次测试共发现 3 个漏洞。"},
        {"type": "table",
         "headers": ["编号", "漏洞", "级别"],
         "rows": [["1", "SQL 注入", "高危"], ["2", "弱口令", "中危"]],
         "caption": "表 2-1 漏洞汇总"},
        {"type": "image", "path": "screenshots/shot.png",
         "width_cm": 12, "caption": "图 2-1 后台未授权访问"},
        {"type": "code", "text": "curl 'http://target/api?id=1%27"},
        {"type": "page_break"},
        {"type": "toc"},
        {"type": "heading", "level": 2, "text": "二、漏洞详情"},
    ]
    data = _ok(_tool(server.docx_add_blocks)(DOC, blocks))
    assert data["blocks_applied"] == len(blocks)

    fin = _ok(_tool(server.docx_finalize)(
        DOC, toc=True, header="XX 系统渗透测试报告", footer="内部资料", page_numbers=True
    ))
    assert fin["size_bytes"] > 0 and len(fin["sha256"]) == 64

    doc = Document(str(root / DOC))
    texts = "\n".join(p.text for p in doc.paragraphs)
    assert "一、信息汇总" in texts
    table_texts = "\n".join(
        cell.text for tbl in doc.tables for row in tbl.rows for cell in row.cells
    )
    assert "SQL 注入" in table_texts
    assert "弱口令" in table_texts
    assert doc.sections[0].header.paragraphs[0].text == "XX 系统渗透测试报告"
    assert doc.sections[0].footer.paragraphs[0].text.startswith("内部资料")
    # 目录域在文档 body，页码域在页脚部件
    from docx.oxml.ns import qn
    instrs = [i.text or "" for i in doc.element.body.iter(qn("w:instrText"))]
    assert any(i.strip().upper().startswith("TOC") for i in instrs)
    footer_para = doc.sections[0].footer.paragraphs[0]
    footer_instrs = [i.text or "" for i in footer_para._p.iter(qn("w:instrText"))]
    assert any(i.strip().upper().startswith("PAGE") for i in footer_instrs)


def test_finalize_toc_no_duplicate(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _ok(_tool(server.docx_add_blocks)(DOC, [{"type": "toc"}]))
    raw = json.loads(_tool(server.docx_finalize)(DOC, toc=True))
    assert raw["ok"] is True


def test_info_outline(root):
    _ok(_tool(server.docx_create)(DOC, template="blank", title="大纲测试"))
    _ok(_tool(server.docx_add_blocks)(
        DOC, [{"type": "heading", "level": 1, "text": "概览"}]
    ))
    data = _ok(_tool(server.docx_info)(DOC))
    outline = data["document"]["outline"]
    assert {"level": 1, "text": "概览"} in outline
    assert data["templates"]["pentest-report"]


def test_info_list_templates(root):
    data = _ok(_tool(server.docx_info)())
    assert data["allowed_roots"] == [str(root)]


def test_create_rejects_existing(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_create)(DOC, template="blank"))


def test_create_rejects_non_docx(root):
    _fail(_tool(server.docx_create)("reports/report.txt"))


def test_create_rejects_unknown_template(root):
    _fail(_tool(server.docx_create)(DOC, template="nope"))


def test_add_blocks_path_escape(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_add_blocks)(
        DOC, [{"type": "image", "path": "/etc/shadow"}]
    ))
    _fail(_tool(server.docx_add_blocks)(
        DOC, [{"type": "image", "path": "screenshots/../../etc/passwd"}]
    ))


def test_add_blocks_missing_image(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_add_blocks)(
        DOC, [{"type": "image", "path": "screenshots/nope.png"}]
    ))


def test_add_blocks_bad_shape(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_add_blocks)(
        DOC, [{"type": "table", "headers": ["a"], "rows": [["1", "2"]]}]
    ))  # 列数不匹配
    _fail(_tool(server.docx_add_blocks)(DOC, [{"type": "nope"}]))
    _fail(_tool(server.docx_add_blocks)(DOC, [{"type": "heading", "level": 9, "text": "x"}]))


def test_blocks_limit(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    blocks = [{"type": "paragraph", "text": f"p{i}"} for i in range(201)]
    _fail(_tool(server.docx_add_blocks)(DOC, blocks))


def test_finalize_missing_doc(root):
    _fail(_tool(server.docx_finalize)("reports/ghost.docx"))


def test_image_with_timestamp(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    data = _ok(_tool(server.docx_add_blocks)(DOC, [
        {"type": "image", "path": "screenshots/shot.png",
         "timestamp": "2026-12-14 07:08:26", "width_cm": 12,
         "caption": "图 3-1 目标首页（服务端时间戳）"},
    ]))
    assert data["ok"]
    stamped = list((root / ".mcp_cache").glob("stamp-*.png"))
    assert len(stamped) == 1, "时间戳叠加图应生成在 .mcp_cache 下"


def test_image_bad_timestamp(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_add_blocks)(DOC, [
        {"type": "image", "path": "screenshots/shot.png", "timestamp": "  "},
    ]))


def test_packet_image_renders(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    cmd = ("curl -X POST -H 'Content-Type: application/x-www-form-urlencoded' "
           "-H 'Cookie: PHPSESSID=a38a305e6bd9627b27c3de01e323848f' "
           "-d 'username=admin&password=123456' "
           "'https://target.example.com/api/login'")
    out = ('HTTP/1.1 200 OK\nContent-Type: application/json\n\n'
           '{"code":0,"msg":"ok","data":{"token":"abc"}}')
    data = _ok(_tool(server.docx_add_blocks)(DOC, [
        {"type": "packet_image", "command": cmd, "output": out,
         "timestamp": "2026-12-14 07:08:26", "caption": "图 3-2 登录请求数据包"},
    ]))
    assert data["ok"]
    packets = list((root / ".mcp_cache").glob("packet-*.png"))
    assert len(packets) == 1
    assert packets[0].stat().st_size > 1000
    doc = Document(str(root / DOC))
    assert len(doc.inline_shapes) == 1  # packet_image 已作为图片插入


def test_packet_image_requires_text(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_add_blocks)(DOC, [
        {"type": "packet_image", "output": "HTTP/1.1 200 OK"},
    ]))


def test_packet_image_auto_curl(root):
    from docx_report_mcp.blocks import _http_to_curl, _http_output

    req = ("POST /api/login HTTP/1.1\nHost: target.example.com\n"
           "Content-Type: application/x-www-form-urlencoded\n\n"
           "username=admin&password=123456")
    curl = _http_to_curl(req, "https://target.example.com")
    assert curl.startswith("curl -X POST ")
    assert "Host:" not in curl  # Host 由 URL 决定，不重复
    assert "--data-raw 'username=admin&password=123456'" in curl
    assert curl.endswith("'https://target.example.com/api/login'")

    resp = 'HTTP/1.1 200 OK\nContent-Type: application/json\n\n{"code":0,"msg":"ok"}'
    out = _http_output(resp)
    assert out == 'HTTP/1.1 200 OK\n{"code":0,"msg":"ok"}'

    _ok(_tool(server.docx_create)(DOC, template="blank"))
    data = _ok(_tool(server.docx_add_blocks)(DOC, [
        {"type": "packet_image", "request": req, "url": "https://target.example.com",
         "response": resp, "timestamp": "2026-12-14 07:08:26"},
    ]))
    assert data["ok"]
    assert len(list((root / ".mcp_cache").glob("packet-*.png"))) == 1


def test_packet_image_request_requires_url(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_add_blocks)(DOC, [
        {"type": "packet_image", "request": "POST /x HTTP/1.1\n\na=b"},
    ]))


def test_unknown_block_rejected(root):
    _ok(_tool(server.docx_create)(DOC, template="blank"))
    _fail(_tool(server.docx_add_blocks)(DOC, [{"type": "screenshot"}]))
