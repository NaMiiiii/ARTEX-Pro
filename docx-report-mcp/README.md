# docx-report MCP

ARTEX-Pro 内置 Word 报告生成 MCP 服务器（stdio 传输）。设计依据：
[2026-12-14-Word报告MCP开发文档](../dev_docs/plan/2026-12-14-Word报告MCP开发文档.md)。
按用户要求，源码以独立目录 `docx-report-mcp/` 形式放置（文档原推荐 `server/docx_report_mcp/`，
集成时按本 README 的 Dockerfile 片段调整 COPY 路径即可）。

## 功能

| 工具 | 职责 |
|---|---|
| `docx_create` | 从模板（pentest-report 带封面 / blank）新建 .docx |
| `docx_add_blocks` | 批量追加内容块：heading / paragraph / table / image / code / page_break / toc |
| `docx_finalize` | 写页眉、页脚、页码域、目录域，返回文件大小与 sha256 |
| `docx_info` | 列出模板与允许根；读取文档大纲（标题树） |

安全模型：所有文件读写收敛在 `ARTEX_DOCX_MCP_ROOTS`（默认 `/app/data`，即容器内
工作区根）之下；服务端强制拒绝绝对路径越界、`..` 遍历与 symlink 逃逸；
图片仅允许工作区内已存在的 png/jpg/jpeg/gif/bmp；单次最多 200 块、单字段 20 万字符。

## 本地开发

```bash
cd docx-report-mcp
python3 -m venv .venv && .venv/bin/pip install -e ".[dev]"
.venv/bin/pytest                       # 运行单测
.venv/bin/python -m docx_report_mcp    # 直接启动（stdio，等待 MCP 客户端握手）
```

本机（非容器）调试时把允许根指向任意临时目录：

```bash
ARTEX_DOCX_MCP_ROOTS=/tmp/docx-demo .venv/bin/python -m docx_report_mcp
```

## ARTEX-Pro 集成

### mcp_servers 配置（stdio）

```json
{
  "name": "docx-report",
  "transport": "stdio",
  "command": "/opt/docx-mcp/bin/python",
  "args": ["-m", "docx_report_mcp"],
  "env": {"ARTEX_DOCX_MCP_ROOTS": "/app/data"},
  "enabled": true
}
```

播种逻辑（新 settings marker `builtin_docx_mcp_v1`）与 reporter/auto 的
`agent_visibility` 绑定按开发文档 3.4 节实现于 `db/config.go`（本期仓库改造点，
不随本 Python 包交付）。

### Dockerfile 构建阶段

```dockerfile
FROM python:3.12-slim-bookworm AS docx-mcp-runtime
RUN python3 -m venv /opt/docx-mcp \
    && /opt/docx-mcp/bin/pip install --no-cache-dir \
       python-docx==<锁定版本> mcp==<锁定版本>
COPY docx-report-mcp/docx_report_mcp/ \
     /opt/docx-mcp/lib/python3.12/site-packages/docx_report_mcp/
```

最终阶段追加：

```dockerfile
COPY --from=docx-mcp-runtime /opt/docx-mcp /opt/docx-mcp
```

### 截图闭环（配合内置 browser MCP）

```text
browser_take_screenshot(finding-3-login-bypass.png)   # 落 /app/data/screenshots/
  → docx_add_blocks([{"type":"image",
      "path":"/app/data/screenshots/finding-3-login-bypass.png",
      "width_cm":14, "caption":"图 3-2 未授权访问后台"}])
```

## 已知说明

- 目录域在 Word 打开后需全选按 F9 更新域才会生成目录条目（docx 规范限制，
  python-docx 无法预计算页码）；页码域同理在页脚自动显示。
- 中文样式已显式写入 w:eastAsia（正文宋体 / 标题黑体 / 代码 Courier New），
  Word 与 WPS 均正常回落。
- `docx_finalize` 的 `toc=true` 仅在文档中不存在目录域时才插入（文首兜底位置），
  建议用 `{"type":"toc"}` 块控制目录在正文的准确位置。
