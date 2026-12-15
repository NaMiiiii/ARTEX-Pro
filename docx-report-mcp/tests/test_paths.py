"""路径安全单测：越界 / .. 遍历 / symlink 逃逸 / 相对根解析。"""

from __future__ import annotations

import os

import pytest

from docx_report_mcp.paths import PathError, allowed_roots, resolve


@pytest.fixture()
def root(tmp_path, monkeypatch):
    monkeypatch.setenv("ARTEX_DOCX_MCP_ROOTS", str(tmp_path))
    (tmp_path / "reports").mkdir()
    return tmp_path


def test_relative_resolves_under_root(root):
    got = resolve("reports/a.docx")
    assert got == (root / "reports/a.docx").resolve()


def test_absolute_inside_root_ok(root):
    got = resolve(str(root / "reports/a.docx"))
    assert got.exists() is False  # 仅校验，不要求存在


def test_absolute_outside_root_rejected(root):
    with pytest.raises(PathError):
        resolve("/etc/passwd.docx")


def test_dotdot_escape_rejected(root):
    with pytest.raises(PathError):
        resolve("reports/../../escape.docx")


def test_symlink_escape_rejected(root):
    link = root / "reports" / "evil.docx"
    os.symlink("/tmp/outside.docx", link)
    with pytest.raises(PathError):
        resolve(str(link), must_exist=False)


def test_must_exist(root):
    with pytest.raises(PathError):
        resolve("reports/missing.docx", must_exist=True)


def test_empty_path_rejected():
    with pytest.raises(PathError):
        resolve("  ")


def test_default_root_when_env_unset(monkeypatch):
    monkeypatch.delenv("ARTEX_DOCX_MCP_ROOTS", raising=False)
    assert allowed_roots() == [__import__("pathlib").Path("/app/data")]
