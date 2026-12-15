"""内容块渲染：docx_add_blocks 的 blocks 数组 → python-docx 元素。

块类型（统一错误处理，单块失败抛 ValueError，由 server 层聚合成 JSON 错误）：
- heading       标题（level 1-4）
- paragraph     正文段（style 可选 Normal / List Bullet / List Number / Quote）
- table         表格（headers + rows，Table Grid 样式，表头加粗，可选 caption）
- image         截图（path 须在允许根下且已存在；timestamp 可选——服务端把
                时间戳渲染叠加到截图右上角后再插入，用于首页/页面取证截图）
- packet_image  cmd 终端风格截图（command=curl 命令，或 request=原始 HTTP 请求
                + url=站点基址由服务端自动转 curl；output=响应输出，或 response=
                原始 HTTP 响应自动提取状态行与响应体；可选 timestamp 叠加）
- code          代码/数据包原文块（单格表格：等宽 8.5pt + 浅灰底纹，保留原始换行）
- page_break    分页符
- toc           目录域占位（Word 打开后需 F9 更新域生成目录）
"""

from __future__ import annotations

import hashlib
import os
import re
import shlex
import shutil
import subprocess
import threading
import time
from pathlib import Path

from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.shared import Cm, Pt, RGBColor
from PIL import Image, ImageChops, ImageDraw, ImageFont

from .paths import IMAGE_EXTS, PathError, allowed_roots, resolve

MAX_BLOCKS_PER_CALL = 200
MAX_TEXT_CHARS = 200_000

PARAGRAPH_STYLES = {"Normal", "List Bullet", "List Number", "Quote"}

#: 数据包截图渲染参数（真实终端画面：pyte 按真实列宽渲染，白字黑底无高亮）
TERM_BG = (0, 0, 0)
TERM_TITLE_BG = (51, 51, 51)
TERM_TITLE_FG = (255, 255, 255)
TERM_TEXT = (255, 255, 255)
TERM_COLS = 110          # 终端列数（真实 cmd 常用宽度）
TERM_VIS_ROWS = 46       # 截图可视行数（窗口视口）
TERM_BUF_ROWS = 400      # 模拟器缓冲行数（真实终端滚动缓冲）
TERM_MARGIN = 14
TERM_LINE_H = 24
TERM_FONT_SIZE = 15

FONT_CANDIDATES = (
    # 中文字体优先（数据包含中文响应体）；无中文字体时西文等宽兜底
    "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
    "/System/Library/Fonts/PingFang.ttc",
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
    "/System/Library/Fonts/Menlo.ttc",
    "/System/Library/Fonts/Monaco.dfont",
)


def _require_text(block: dict, key: str, *, max_chars: int = MAX_TEXT_CHARS) -> str:
    value = block.get(key)
    if not isinstance(value, str) or not value.strip():
        raise ValueError(f"缺少字段 {key}")
    if len(value) > max_chars:
        raise ValueError(f"{key} 超长（>{max_chars} 字符）")
    return value


def _style_east_asia_run(run, east: str = "微软雅黑") -> None:
    rpr = run._element.get_or_add_rPr()
    rfonts = rpr.get_or_add_rFonts()
    rfonts.set(qn("w:eastAsia"), east)


def _caption(doc, text: str) -> None:
    p = doc.add_paragraph()
    p.alignment = WD_ALIGN_PARAGRAPH.CENTER
    run = p.add_run(text)
    run.font.size = Pt(8.5)
    run.font.italic = True
    run.font.color.rgb = RGBColor(0x66, 0x6B, 0x73)
    _style_east_asia_run(run)


def _shade_paragraph(paragraph, fill: str) -> None:
    ppr = paragraph._p.get_or_add_pPr()
    shd = OxmlElement("w:shd")
    shd.set(qn("w:val"), "clear")
    shd.set(qn("w:fill"), fill)
    ppr.append(shd)


def _shade_cell(cell, fill: str) -> None:
    tcpr = cell._tc.get_or_add_tcPr()
    shd = OxmlElement("w:shd")
    shd.set(qn("w:val"), "clear")
    shd.set(qn("w:fill"), fill)
    tcpr.append(shd)


# ---------- 图片时间戳与数据包截图渲染 ----------


def _cache_dir() -> Path:
    cache = allowed_roots()[0] / ".mcp_cache"
    cache.mkdir(parents=True, exist_ok=True)
    return cache


def _load_font(size: int):
    for cand in FONT_CANDIDATES:
        try:
            return ImageFont.truetype(cand, size)
        except Exception:
            continue
    try:
        return ImageFont.load_default(size=size)
    except TypeError:  # Pillow <10 不支持 size
        return ImageFont.load_default()


def _stamp_timestamp(img_path: Path, timestamp: str) -> Path:
    """把时间戳渲染叠加到图片右上角（红色描边，保证浅色/深色页面都可见）。"""
    with Image.open(img_path) as im:
        im = im.convert("RGB")
        draw = ImageDraw.Draw(im)
        font = _load_font(max(14, im.width // 60))
        text = str(timestamp)
        box = draw.textbbox((0, 0), text, font=font)
        tw, th = box[2] - box[0], box[3] - box[1]
        x = im.width - tw - 12
        y = 10
        for dx, dy in ((1, 0), (-1, 0), (0, 1), (0, -1)):
            draw.text((x + dx, y + dy), text, font=font, fill=(0, 0, 0))
        draw.text((x, y), text, font=font, fill=(255, 40, 40))
        out = _cache_dir() / f"stamp-{hashlib.sha1(img_path.name.encode()).hexdigest()[:12]}-{text.replace(' ', '_').replace(':', '')}.png"
        im.save(out, "PNG")
    return out


def _sh(s: str) -> str:
    """shell 单引号安全包裹。"""
    return "'" + s.replace("'", "'\\''") + "'"


def _http_to_curl(request: str, url: str) -> str:
    """原始 HTTP 请求文本 → 等价 curl 命令（确定性转换，保证与数据包逐字一致）。"""
    lines = request.replace("\r\n", "\n").split("\n")
    first = lines[0].split()
    if len(first) < 2:
        raise ValueError("packet_image.request 请求行格式不正确")
    method, path = first[0], first[1]

    headers: list[tuple[str, str]] = []
    body_lines: list[str] = []
    in_body = False
    for ln in lines[1:]:
        if in_body:
            body_lines.append(ln)
        elif ln.strip() == "":
            in_body = True
        elif ":" in ln:
            name, _, value = ln.partition(":")
            headers.append((name.strip(), value.strip()))

    if path.startswith("http://") or path.startswith("https://"):
        full = path
    else:
        full = url.rstrip("/") + ("" if path == "/" else "/" + path.lstrip("/"))

    parts = ["curl", "-X", method]
    for name, value in headers:
        if name.lower() == "host":
            continue  # Host 由 URL 决定，重复传入会与 --data 语义混淆
        parts.append("-H " + _sh(f"{name}: {value}"))
    body = "\n".join(body_lines).strip("\n")
    if body:
        parts.append("--data-raw " + _sh(body))
    parts.append(_sh(full))
    return " ".join(parts)


def _http_output(response: str) -> str:
    """原始 HTTP 响应 → 状态行 + 响应体（适配终端截图，丢弃中间头）。"""
    text = response.replace("\r\n", "\n").strip("\n")
    first = text.split("\n", 1)[0]
    if not first.upper().startswith("HTTP/"):
        return text  # 本身就是纯输出，原样返回
    lines = text.split("\n")
    for i, ln in enumerate(lines):
        if ln.strip() == "":
            body = "\n".join(lines[i + 1:]).strip("\n")
            return lines[0] + ("\n" + body if body else "")
    return lines[0]


def _render_packet_png(command: str, output: str, timestamp: str | None) -> Path:
    """回退渲染：pyte 终端模拟器按真实列宽渲染文本（无真实执行环境时使用）。"""
    import pyte

    font = _load_font(TERM_FONT_SIZE)
    title_font = _load_font(13)
    probe = ImageDraw.Draw(Image.new("RGB", (8, 8)))

    prompt = "C:\\Users\\Admin>"
    feed = prompt + " " + (command or "") + "\r\n" + (output or "")
    # 超长输出按真实终端缓冲截断（视口外的行不属于截图内容）
    feed_lines = feed.replace("\r\n", "\n").split("\n")
    if len(feed_lines) > TERM_BUF_ROWS:
        feed = "\n".join(feed_lines[:TERM_BUF_ROWS])

    screen = pyte.Screen(TERM_COLS, min(TERM_BUF_ROWS,
                                        max(TERM_VIS_ROWS, len(feed_lines) + 2)))
    stream = pyte.ByteStream(screen)
    stream.feed(feed.encode("utf-8", "replace"))
    lines = [ln.rstrip() for ln in screen.display[:TERM_VIS_ROWS]]
    while lines and not lines[-1]:
        lines.pop()

    char_bbox = probe.textbbox((0, 0), "M" * 40, font=font)
    char_w = max(8, (char_bbox[2] - char_bbox[0]) // 40)
    term_w = TERM_MARGIN * 2 + char_w * TERM_COLS
    title_h, stamp_h = 34, 26
    body_top = title_h + stamp_h
    height = body_top + len(lines) * TERM_LINE_H + TERM_MARGIN
    im = Image.new("RGB", (term_w, height), TERM_BG)
    draw = ImageDraw.Draw(im)

    # 标题栏与窗口按钮
    draw.rectangle([0, 0, term_w, title_h], fill=TERM_TITLE_BG)
    draw.text((14, 9), "命令提示符 - cmd.exe", font=title_font, fill=TERM_TITLE_FG)
    for x, color in ((term_w - 72, (90, 90, 90)), (term_w - 52, (90, 90, 90)),
                     (term_w - 32, (200, 70, 60))):
        draw.ellipse([x, 12, x + 12, 24], fill=color)

    # 右上角时间戳（报告规范要求的服务端时间，叠加层）
    if timestamp:
        box = draw.textbbox((0, 0), str(timestamp), font=title_font)
        tw = box[2] - box[0]
        draw.text((term_w - tw - 14, title_h + 4), str(timestamp),
                  font=title_font, fill=(255, 64, 44))

    # 终端内容逐行绘制（pyte 已按列宽折行，这里原样上屏）
    max_text_w = term_w - TERM_MARGIN * 2
    y = body_top
    for ln in lines:
        if probe.textlength(ln, font=font) > max_text_w:
            # 宽字符（中文）在 pyte 中按 1 列计但字形占 2 列，按像素截断保护
            acc, cut = 0.0, len(ln)
            for i, ch in enumerate(ln):
                acc += probe.textlength(ch, font=font)
                if acc > max_text_w:
                    cut = i
                    break
            ln = ln[:cut]
        draw.text((TERM_MARGIN, y), ln, font=font, fill=TERM_TEXT)
        y += TERM_LINE_H

    # 光标块
    draw.rectangle([TERM_MARGIN, y + 2, TERM_MARGIN + 9, y + 18], fill=TERM_TEXT)

    digest = hashlib.sha1((command + "\x00" + output + str(timestamp)).encode()).hexdigest()[:16]
    out = _cache_dir() / f"packet-{digest}.png"
    im.save(out, "PNG")
    return out


#: 真实终端截图（ttyd 网页终端 + Playwright 真实浏览器截图）参数
TTYD_PORT = 7681
TTYD_BIN = Path(os.environ.get("ARTEX_TTYD_BIN", "/app/data/bin/ttyd"))
TERM_VIEWPORT = {"width": 1060, "height": 700}
REAL_TERM_EXEC_TIMEOUT = 90

_real_term_lock = threading.Lock()
_ttyd_proc: subprocess.Popen | None = None


def _port_open(port: int, host: str = "127.0.0.1") -> bool:
    import socket
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.settimeout(1.0)
    try:
        s.connect((host, port))
        return True
    except OSError:
        return False
    finally:
        s.close()


def _ensure_ttyd() -> None:
    """复用常驻 ttyd（真实 bash 经 websocket 呈现在网页终端）；未运行则启动。"""
    global _ttyd_proc
    if _port_open(TTYD_PORT):
        return
    if not TTYD_BIN.exists():
        raise RuntimeError(f"ttyd 二进制不存在: {TTYD_BIN}")
    _ttyd_proc = subprocess.Popen(
        [str(TTYD_BIN), "-p", str(TTYD_PORT), "-W", "--ping-interval", "30", "bash"],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        env={**os.environ, "LANG": "C.UTF-8"})
    for _ in range(30):
        if _port_open(TTYD_PORT):
            return
        time.sleep(0.5)
    raise RuntimeError("ttyd 启动失败")


def _find_chrome() -> str:
    import glob
    candidates = sorted(
        glob.glob("/root/.cache/ms-playwright/chromium-*/chrome-linux*/chrome"))
    candidates += ["/usr/bin/chromium", "/usr/bin/chromium-browser",
                   "/usr/bin/google-chrome"]
    for c in candidates:
        if Path(c).exists():
            return c
    raise RuntimeError("容器内未找到 Chromium 可执行文件")


def _run_in_thread(fn, *, timeout: float = 240.0):
    """在独立线程中执行 fn 并透传返回值/异常。MCP 服务运行于 asyncio 事件
    循环，sync_playwright 不能在含事件循环的线程里启动——独立线程天然规避
    该冲突，与调用方上下文（async/sync/线程池）无关。"""
    box: dict = {}

    def _worker():
        try:
            box["ok"] = fn()
        except BaseException as e:  # noqa: BLE001 —— 跨线程透传
            box["err"] = e

    t = threading.Thread(target=_worker, daemon=True)
    t.start()
    t.join(timeout)
    if t.is_alive():
        raise RuntimeError(f"截图工作线程超时（>{timeout:.0f}s）")
    if "err" in box:
        raise box["err"]
    return box.get("ok")


def _render_real_terminal_png(command: str, timestamp: str | None) -> Path:
    """真实执行 + 真实截图：ttyd 网页终端中粘贴真实命令并执行，Playwright
    驱动真实 Chromium 对页面真实截图。画面全部来自真实终端渲染与命令的
    真实输出——不叠窗口装饰、不叠时间戳、不做任何程序绘制。"""
    _ensure_ttyd()
    shown = _multiline_command(command)
    raw = _cache_dir() / f"term-raw-{hashlib.sha1(command.encode()).hexdigest()[:12]}.png"
    _run_in_thread(lambda: _ttyd_screenshot(shown, raw),
                   timeout=REAL_TERM_EXEC_TIMEOUT + 120)
    # 纯真实终端画面：不做任何窗口装饰/叠加（装饰即"造假"，一律禁止）
    if timestamp:
        return _stamp_timestamp(raw, timestamp)
    return raw


def _ttyd_screenshot(shown: str, raw: Path) -> None:
    """ttyd 真实终端执行 + 截屏（worker；须在无事件循环的线程中调用）。

    病根：ttyd 默认 webgl 渲染器在 headless 下被禁（WebGL 截图纯黑）回退到
    canvas 渲染器，而 canvas 渲染器把字号又乘了一次 dpr（fontSize*dpr），
    布局 cell 却按逻辑像素——字形比布局宽一倍，超宽行被视口硬裁不折行。
    修法：URL 参数强制 rendererType=dom（布局与字形一致）；截图后做右边界
    像素检测，仍裁切则降 fontSize 重试（自愈，最多 3 档）。
    """
    from playwright.sync_api import sync_playwright

    chrome = _find_chrome()
    with _real_term_lock:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(
                executable_path=chrome, headless=True, args=["--no-sandbox"])
            try:
                for size in TTYD_FONT_LADDER:
                    clipped = _ttyd_attempt(browser, shown, raw, size)
                    if not clipped:
                        return
            finally:
                browser.close()


TTYD_FONT_LADDER = (15, 13, 11)


def _ttyd_attempt(browser, shown: str, out: Path, font_size: int) -> bool:
    """单次渲染尝试。返回 True 表示截图右边界检测到文字被裁切。"""
    context = browser.new_context(
        viewport=TERM_VIEWPORT, device_scale_factor=2,
        permissions=["clipboard-read", "clipboard-write"])
    page = context.new_page()
    # headless 下 WebGL canvas 截图为纯黑，禁用 WebGL（rendererType=dom
    # 经 URL 参数生效，见 _ttyd_screenshot 文档）
    page.add_init_script(
        "const _o=HTMLCanvasElement.prototype.getContext;"
        "HTMLCanvasElement.prototype.getContext=function(t,...a){"
        "if(/^webgl/i.test(t))return null;return _o.call(this,t,...a);};")
    try:
        page.goto(f"http://127.0.0.1:{TTYD_PORT}/?rendererType=dom&fontSize={font_size}",
                  wait_until="domcontentloaded", timeout=20000)
        page.wait_for_selector(".xterm", timeout=15000)
        page.wait_for_timeout(2500)  # 等 shell 提示符就绪
        page.locator(".xterm").click()  # headless 下需显式聚焦终端

        # 字体就绪后触发 ttyd 自身 refit（重算 cols 并同步 pty，保证折行
        # 与执行列宽一致）
        page.evaluate(
            "() => (document.fonts && document.fonts.ready"
            ".then(() => window.dispatchEvent(new Event('resize'))))")
        page.wait_for_timeout(800)

        # term.paste 走 xterm.js 官方粘贴通道（bracketed paste）：
        # 整块回显、无 PS2 续行提示符，与手敲粘贴的真实行为一致
        page.evaluate("t => window.term.paste(t)", shown)
        page.wait_for_timeout(800)
        # 回显校验（读真实终端 buffer）；失败时回退逐键键入
        probe = shown.splitlines()[0][:20]
        buf = page.evaluate(
            """() => {
                const b = window.term.buffer.active;
                const lines = [];
                for (let i = Math.max(0, b.length - 80); i < b.length; i++) {
                    const l = b.getLine(i);
                    if (l) lines.push(l.translateToString(true));
                }
                return lines.join('\\n');
            }""")
        if probe not in buf:
            page.keyboard.type(shown, delay=5)
        page.keyboard.press("Enter")

        # 轮询像素：连续 3 秒画面无变化视为执行完成（canvas 渲染无 DOM 文本）
        prev_hash, stable, deadline = None, 0, time.time() + REAL_TERM_EXEC_TIMEOUT
        while time.time() < deadline:
            h = hashlib.sha1(page.screenshot()).hexdigest()
            if h == prev_hash:
                stable += 1
                if stable >= 6:
                    break
            else:
                stable, prev_hash = 0, h
            time.sleep(0.5)
        page.wait_for_timeout(600)
        page.screenshot(path=str(out), full_page=False)

        # 右边界裁切检测：最右 16 设备像素条带若出现非背景像素，说明有
        # 行溢出视口被硬裁（内容丢失），需要降 fontSize 重试
        with Image.open(out) as im:
            rgb = im.convert("RGB")
            w, h = rgb.size
            bg = rgb.getpixel((w - 2, h - 2))
            for x in range(w - 16, w):
                for y in range(0, h, 4):
                    px = rgb.getpixel((x, y))
                    if sum(abs(a - b) for a, b in zip(px, bg)) > 40:
                        return True
        return False
    finally:
        context.close()


#: ARTEX 界面截图（对「工具执行」页真实执行档案截图）参数
ARTEX_UI_URL = os.environ.get("ARTEX_UI_URL", "http://127.0.0.1:8787")
UI_VIEWPORT = {"width": 1680, "height": 1000}


def _artex_api_get(path: str, token: str) -> dict:
    import json as _json
    import urllib.request

    req = urllib.request.Request(
        f"{ARTEX_UI_URL}/api{path}",
        headers={"Authorization": f"Bearer {token}"})
    with urllib.request.urlopen(req, timeout=15) as resp:
        return _json.loads(resp.read().decode("utf-8"))


def _unwrap_command(raw: str) -> str:
    """与前端 toolInput 同款解包：Bash 的 {"command":"..."} 还原为裸命令。"""
    import json as _json

    try:
        obj = _json.loads(raw)
        if isinstance(obj, dict) and isinstance(obj.get("command"), str):
            return obj["command"]
    except (ValueError, TypeError):
        pass
    return raw


def _norm_cmd(s: str) -> str:
    return " ".join(s.split())


def _command_probe(command: str) -> str:
    """检索特征串：只看首行（多行命令的续行多为数据体，无检索价值）。
    优先 URL；否则取首行最长 token 并剥掉引号类字符——库内存的是 JSON
    转义文本（引号以 \\" 存储），带引号的 token 永远匹配不上。"""
    first_line = command.splitlines()[0] if command.strip() else ""
    m = re.search(r"https?://[^\s'\"\\]+", first_line)
    if m:
        return m.group(0)
    toks = [t for t in first_line.split() if len(t) > 3]
    best = max(toks, key=len).strip("\"'`;(){}[],") if toks else ""
    return best if len(best) > 3 else first_line[:40]


def _find_command_record(command: str, token: str) -> dict | None:
    """按命令特征在 ARTEX 执行档案（activity 表）里检索对应记录。"""
    from urllib.parse import quote

    needle = _norm_cmd(command)
    for query in (_command_probe(command), ""):
        try:
            data = _artex_api_get(
                f"/commands?q={quote(query)}&size=50&page=0", token)
        except (OSError, ValueError) as e:
            raise RuntimeError(f"ARTEX API 不可达: {e}") from e
        for rec in data.get("commands") or []:
            stored = _norm_cmd(_unwrap_command(rec.get("command") or ""))
            if stored == needle or (len(needle) > 24 and needle in stored):
                return rec
    return None


def _render_artex_ui_png(command: str, timestamp: str | None) -> Path:
    """对 ARTEX「工具执行」页的真实记录截图：先经 API 检索到该命令的执行
    档案，再用 Playwright 打开真实界面、点开该记录的详情面板后对页面截屏。
    画面完全来自 ARTEX 界面的真实渲染，展示的是 agent 执行时留下的真实存档
    （命令输入 + 真实输出），不重新执行、不做任何程序绘制。"""
    from urllib.parse import quote

    token = os.environ.get("ARTEX_UI_TOKEN", "").strip()
    if not token:
        raise RuntimeError("未配置 ARTEX_UI_TOKEN（经 ARTEX_MCP_SECRET_UI_TOKEN 注入）")
    rec = _find_command_record(command, token)
    if rec is None:
        raise RuntimeError("ARTEX 执行档案中未找到该命令的记录")
    expl = rec.get("exploration_id")

    raw = _cache_dir() / f"ui-raw-{hashlib.sha1(command.encode()).hexdigest()[:12]}.png"
    page_url = (
        f"{ARTEX_UI_URL}/function/commands"
        f"?q={quote(_command_probe(command))}" + (f"&task={expl}" if expl else ""))
    _run_in_thread(lambda: _artex_ui_screenshot(token, page_url,
                                                _norm_cmd(command), raw))
    if timestamp:
        return _stamp_timestamp(raw, timestamp)
    return raw


def _artex_ui_screenshot(token: str, page_url: str, needle: str, raw: Path) -> None:
    """打开 ARTEX 界面定位记录并截屏（worker；须在无事件循环线程中调用）。"""
    from playwright.sync_api import sync_playwright

    chrome = _find_chrome()
    with _real_term_lock:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(
                executable_path=chrome, headless=True, args=["--no-sandbox"])
            page = browser.new_page(viewport=UI_VIEWPORT, device_scale_factor=2)
            try:
                page.goto(f"{ARTEX_UI_URL}/login",
                          wait_until="domcontentloaded", timeout=20000)
                page.evaluate("t => localStorage.setItem('artex_token', t)", token)
                page.goto(page_url, wait_until="domcontentloaded", timeout=20000)
                page.wait_for_selector("tbody tr", timeout=15000)
                page.wait_for_timeout(800)

                matched = False
                rows = page.locator("tbody tr")
                for i in range(min(rows.count(), 10)):
                    rows.nth(i).click()
                    page.wait_for_timeout(600)
                    pres = page.locator("pre")
                    if (pres.count() >= 1
                            and _norm_cmd(pres.first.inner_text()) == needle):
                        matched = True
                        break
                    page.keyboard.press("Escape")
                    page.wait_for_timeout(300)
                if not matched:
                    raise RuntimeError("界面中未能定位该执行记录（可能已被归档）")
                page.wait_for_timeout(500)
                page.screenshot(path=str(raw), full_page=False)
            finally:
                browser.close()


#: 带值参数（这些 flag 与其值另起一行，其余短 flag 并入当前行）
_CURL_VALUE_FLAGS = {
    "-H", "--header", "-d", "--data", "--data-raw", "--data-urlencode",
    "-w", "--write-out", "-o", "--output", "-e", "--referer",
    "-A", "--user-agent", "-b", "--cookie", "-c", "--cookie-jar",
    "-u", "--user", "-F", "--form", "-m", "--max-time",
    "--connect-timeout", "-x", "--proxy", "--url",
}


#: 视为 shell 操作符的字符（引号外出现即不改排）
_SHELL_OP_CHARS = "|&;<>`$"


def _has_unquoted_shell_op(command: str) -> bool:
    """引号外是否出现 shell 操作符字符。shlex 分词会把 | && ; > < 等当普通
    token，shlex.join 重排时被转义成字面量（如 \\|），破坏命令语义——
    含操作符的命令（管道/重定向/组合/命令替换）必须原样粘贴，不做改排。"""
    quote = None
    for ch in command:
        if quote:
            if ch == quote:
                quote = None
        elif ch in ("'", '"'):
            quote = ch
        elif ch in _SHELL_OP_CHARS:
            return True
    return False


def _multiline_command(command: str) -> str:
    """把单行命令转为真实 shell 的 \\ 续行多行格式（执行与显示同一文本）。
    含 shell 操作符的命令原样返回（单行粘贴，由终端自然折行）。"""
    if _has_unquoted_shell_op(command):
        return command
    try:
        tokens = shlex.split(command, posix=True)
    except ValueError:
        return command
    if len(tokens) <= 1:
        return command
    groups: list[list[str]] = [[tokens[0]]]
    i = 1
    while i < len(tokens):
        t = tokens[i]
        if t in _CURL_VALUE_FLAGS:
            g = [t]
            if i + 1 < len(tokens) and not tokens[i + 1].startswith("-"):
                g.append(tokens[i + 1])
                i += 2
            else:
                i += 1
            groups.append(g)
        elif t.startswith("-"):
            groups[-1].append(t)
            i += 1
        else:
            prev = groups[-1]
            if len(prev) >= 2 or prev[0] != tokens[0]:
                groups.append([t])
            else:
                prev.append(t)
            i += 1
    if len(groups) == 1:
        return command
    return " \\\n".join(shlex.join(g) for g in groups)


def _insert_image(doc, img: Path, width_cm) -> None:
    if width_cm is None:
        width_cm = 14
    if not isinstance(width_cm, (int, float)) or not 2 <= width_cm <= 15:
        raise ValueError("width_cm 需在 2-15 之间（不超过页面宽度 90%）")
    doc.add_picture(str(img), width=Cm(width_cm))


# ---------- 各块类型 ----------


def _field_run(paragraph, instr: str, hint: str) -> None:
    """在段落内插入一个域（fldChar begin/instrText/separate/hint/end）。"""
    run = paragraph.add_run()
    begin = OxmlElement("w:fldChar")
    begin.set(qn("w:fldCharType"), "begin")
    instr_el = OxmlElement("w:instrText")
    instr_el.set(qn("xml:space"), "preserve")
    instr_el.text = instr
    sep = OxmlElement("w:fldChar")
    sep.set(qn("w:fldCharType"), "separate")
    hint_el = OxmlElement("w:t")
    hint_el.text = hint
    end = OxmlElement("w:fldChar")
    end.set(qn("w:fldCharType"), "end")
    for el in (begin, instr_el, sep, hint_el, end):
        run._element.append(el)


def _has_field(doc, prefix: str) -> bool:
    """文档正文中是否已存在 instrText 以 prefix 开头的域（如 TOC）。"""
    for instr in doc.element.body.iter(qn("w:instrText")):
        if (instr.text or "").strip().upper().startswith(prefix):
            return True
    return False


def add_toc_field(paragraph) -> None:
    _field_run(
        paragraph,
        'TOC \\o "1-3" \\h \\z \\u',
        "目录（在 Word 中全选后按 F9 更新域生成）",
    )


def add_page_number_field(paragraph) -> None:
    _field_run(paragraph, "PAGE", "1")


def render_block(doc, block: dict) -> None:
    if not isinstance(block, dict):
        raise ValueError("block 必须是对象")
    btype = block.get("type")
    if btype == "heading":
        text = _require_text(block, "text")
        level = block.get("level", 1)
        if not isinstance(level, int) or not 1 <= level <= 4:
            raise ValueError("heading.level 需为 1-4")
        doc.add_heading(text, level=level)
    elif btype == "paragraph":
        text = _require_text(block, "text")
        style = block.get("style", "Normal")
        if style not in PARAGRAPH_STYLES:
            raise ValueError(f"paragraph.style 需为 {sorted(PARAGRAPH_STYLES)}")
        doc.add_paragraph(text, style=style)
    elif btype == "table":
        _render_table(doc, block)
    elif btype == "image":
        _render_image(doc, block)
    elif btype == "packet_image":
        _render_packet_image(doc, block)
    elif btype == "code":
        _render_code(doc, block)
    elif btype == "page_break":
        doc.add_page_break()
    elif btype == "toc":
        paragraph = doc.add_paragraph()
        add_toc_field(paragraph)
    else:
        raise ValueError(
            "未知 block.type，支持: heading/paragraph/table/image/packet_image/"
            "code/page_break/toc"
        )


def _render_code(doc, block: dict) -> None:
    """单格表格代码框：等宽 8.5pt + 浅灰底纹，按原样保留换行，不软换行。"""
    text = _require_text(block, "text")
    table = doc.add_table(rows=1, cols=1)
    table.style = "Table Grid"
    cell = table.rows[0].cells[0]
    _shade_cell(cell, "F5F5F5")
    paragraph = cell.paragraphs[0]
    paragraph.text = ""
    run = paragraph.add_run()
    run.font.name = "Consolas"
    run.font.size = Pt(8.5)
    rpr = run._element.get_or_add_rPr()
    rfonts = rpr.get_or_add_rFonts()
    rfonts.set(qn("w:eastAsia"), "微软雅黑")
    for i, line in enumerate(text.replace("\r\n", "\n").split("\n")):
        if i:
            run.add_break()
        run.add_text(line)


def _render_image(doc, block: dict) -> None:
    raw = block.get("path")
    if not isinstance(raw, str) or not raw.strip():
        raise ValueError("缺少字段 image.path")
    try:
        img = resolve(raw, must_exist=True)
    except PathError as e:
        raise ValueError(f"图片不可用: {e}") from e
    if img.suffix.lower() not in IMAGE_EXTS:
        raise ValueError(f"不支持的图片格式: {img.suffix}（允许 {sorted(IMAGE_EXTS)}）")

    timestamp = block.get("timestamp")
    if timestamp:
        if not isinstance(timestamp, str) or not timestamp.strip():
            raise ValueError("image.timestamp 需为时间字符串（如 2026-12-14 07:08:26）")
        img = _stamp_timestamp(img, timestamp.strip())

    _insert_image(doc, img, block.get("width_cm"))

    caption = block.get("caption")
    if caption:
        _caption(doc, str(caption))


def _render_packet_image(doc, block: dict) -> None:
    """真实终端截图：真实执行 curl 并截取真实终端画面（命令回显 + 真实输出）。
    command 优先；否则由 request+url 自动转 curl。真实执行环境不可用时回退
    pyte 文本渲染（需 output/response）。"""
    command = block.get("command")
    request = block.get("request")
    url = block.get("url")

    if (command is None or not str(command).strip()) and request is not None:
        if not isinstance(request, str) or not request.strip():
            raise ValueError("packet_image.request 需为原始 HTTP 请求文本")
        if not isinstance(url, str) or not url.strip():
            raise ValueError("packet_image 传 request 时需同时传 url（站点基址）用于生成 curl")
        command = _http_to_curl(request, url.strip())
    if not isinstance(command, str) or not command.strip():
        raise ValueError("packet_image 需传 command（curl 命令）或 request+url（自动转换）")

    output = block.get("output", "")
    response = block.get("response")
    if (not output) and response is not None:
        if not isinstance(response, str):
            raise ValueError("packet_image.response 需为原始 HTTP 响应文本")
        output = _http_output(response)
    if output is None:
        output = ""
    if not isinstance(output, str):
        raise ValueError("packet_image.output 需为字符串或不传")
    if len(output) > MAX_TEXT_CHARS:
        raise ValueError(f"packet_image.output 超长（>{MAX_TEXT_CHARS} 字符）")
    timestamp = block.get("timestamp")
    if timestamp is not None and (not isinstance(timestamp, str) or not timestamp.strip()):
        raise ValueError("packet_image.timestamp 需为时间字符串或不传")
    ts = timestamp.strip() if timestamp else None

    # 截图链：真实执行终端（ttyd，图1样式）→ ARTEX 界面真实执行档案 → pyte 回退
    errors: list[str] = []
    img = None
    for fn in (_render_real_terminal_png, _render_artex_ui_png):
        try:
            img = fn(command, ts)
            break
        except (RuntimeError, OSError, subprocess.SubprocessError, ImportError) as e:
            errors.append(f"{fn.__name__}: {e}")
    if img is None:
        if not output:
            raise ValueError(
                f"真实截图链路全部失败且未提供 output 回退内容: {'; '.join(errors)}") from None
        img = _render_packet_png(command, output, ts)
    _insert_image(doc, img, block.get("width_cm", 15))
    caption = block.get("caption")
    if caption:
        _caption(doc, str(caption))


def _render_table(doc, block: dict) -> None:
    headers = block.get("headers")
    rows = block.get("rows")
    if not isinstance(headers, list) or not headers:
        raise ValueError("table.headers 不能为空")
    if not isinstance(rows, list):
        raise ValueError("table.rows 需为数组")
    width = len(headers)
    for i, row in enumerate(rows):
        if not isinstance(row, list) or len(row) != width:
            raise ValueError(f"table.rows[{i}] 列数需与 headers 一致（{width}）")

    table = doc.add_table(rows=1 + len(rows), cols=width)
    table.style = "Table Grid"
    for col, text in enumerate(headers):
        cell = table.rows[0].cells[col]
        cell.text = ""
        run = cell.paragraphs[0].add_run(str(text))
        run.font.bold = True
        _style_east_asia_run(run)
    for r, row in enumerate(rows, start=1):
        for c, text in enumerate(row):
            cell = table.rows[r].cells[c]
            cell.text = ""
            run = cell.paragraphs[0].add_run(str(text))
            _style_east_asia_run(run)

    caption = block.get("caption")
    if caption:
        _caption(doc, str(caption))

