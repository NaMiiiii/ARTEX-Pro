"""路径安全：所有文件读写收敛在允许根（ARTEX_DOCX_MCP_ROOTS）之下。

允许根由环境变量注入（冒号分隔多个根），默认 /app/data——即容器内工作区根
（server.Manager 的 s.m.dir）。校验在 MCP 服务端强制执行，agent 提示词仅作辅助：
- 绝对路径必须落在某个允许根之下；
- 相对路径只在允许根下解析（与进程 cwd 无关，避免落在 /app 等意外位置）；
- realpath 解析已存在部分后再比对前缀，同时拒绝 .. 遍历与 symlink 逃逸。
"""

from __future__ import annotations

import os
from pathlib import Path

DEFAULT_ROOT = "/app/data"

#: docx image 块允许引用的图片扩展名
IMAGE_EXTS = {".png", ".jpg", ".jpeg", ".gif", ".bmp"}


class PathError(ValueError):
    """路径校验失败（越界 / 不存在 / 空路径）。"""


def allowed_roots() -> list[Path]:
    raw = os.environ.get("ARTEX_DOCX_MCP_ROOTS", "").strip()
    parts = [p.strip() for p in raw.split(":") if p.strip()] if raw else []
    roots = [Path(p).resolve() for p in parts]
    if not roots:
        roots = [Path(DEFAULT_ROOT)]
    return roots


def resolve(path_str: str, *, must_exist: bool = False) -> Path:
    """校验并解析路径，返回允许根下的绝对路径。

    must_exist=True 时要求目标已存在（读图片 / 打开文档的场景）；
    写文档场景允许目标不存在（docx_create 负责建父目录）。
    """
    if path_str is None or not path_str.strip():
        raise PathError("路径不能为空")
    p = Path(path_str.strip())
    roots = allowed_roots()
    if p.is_absolute():
        candidates = [p]
    else:
        candidates = [root / p for root in roots]
    for cand in candidates:
        # realpath 对不存在的尾部段为 no-op，仅解析已存在部分；
        # 由此同时拦截 .. 遍历与指向根外的符号链接。
        real = Path(os.path.realpath(cand))
        for root in roots:
            if _is_under(real, root):
                if must_exist and not real.exists():
                    raise PathError(f"文件不存在: {path_str}")
                return real
    raise PathError(
        f"路径越界: {path_str} 不在任何允许根 {[str(r) for r in roots]} 之下"
    )


def _is_under(child: Path, root: Path) -> bool:
    try:
        child.relative_to(root)
    except ValueError:
        return False
    return True
