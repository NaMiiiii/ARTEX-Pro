"""stdio 入口：python -m docx_report_mcp 启动 MCP 服务器。

由 ARTEX-Pro 的 connectMCP（server/mcpdiscover.go）按 stdio transport 拉起，
对应 mcp_servers 配置：command=/opt/docx-mcp/bin/python，args=["-m","docx_report_mcp"]。
"""

from .server import mcp


def main() -> None:
    mcp.run()


if __name__ == "__main__":
    main()
