# 命令执行 "Cannot run program \"/usr/bin/which:\"" 成因与修复

## 现象

在哥斯拉会话终端或 `godzilla_exec` 中执行含 shell 语法的命令（如 `for p in ...; do ...; done`）或目标不存在的裸命令（如 `python3 --version`）时，返回：

```
Exception errMsg:Cannot run program "/usr/bin/which:": error=2, No such file or directory
```

## 成因

1. **哥斯拉 payload 的 `execCommand` 不经过 shell**：HTTP 请求按空白切分参数后直接 `Runtime.exec(String[])`。`for`、管道、重定向、单双引号都不会被 shell 解释，首个 token 被当作可执行文件名；`python3` 在目标（CentOS 6，仅有 Python 2.6）上不存在。
2. **绝对路径回退把 which 的错误前缀当成了路径**：上一个修复（`c373203`）在首 token 为裸命令且返回 `Cannot run program` 时，先调用 `/usr/bin/which <head>` 解析绝对路径。CentOS 6 的 `/usr/bin/which` 由 `$0` 输出错误前缀，未命中时输出：
   ```
   /usr/bin/which: no python3 in (/usr/local/bin:/bin:/usr/bin)
   ```
   `firstAbsolutePath` 按首个空格截断得到 `/usr/bin/which:`，因其以 `/` 开头且不含 `Cannot run program`，被误判为可执行路径。
3. 重试随后执行 `/usr/bin/which:<tail>`，该路径不存在，Java 抛出 `Cannot run program "/usr/bin/which:": error=2, No such file or directory`，覆盖了原始报错。

## 修复（`tools/godzilla-bridge/.../SessionApi.java`）

- `firstAbsolutePath` 只接受整行即干净绝对路径的输出：含空格、制表符、`:` 或 `Cannot run program` 的行一律忽略；解析结果若仍返回 `Cannot run program`，继续按 bin 目录尝试，不再把错误路径的报错误判为最终结果。
- 新增 `needsShell` / `execViaShell`：Linux 下命令含引号、管道、重定向、`;`、`$`、通配符、子 shell 或首词为 shell 关键字（`for`/`if`/`while`/`do` 等）时，将整条命令 base64 编码后以单 token 交给 `/bin/sh -c`：
  ```
  /bin/sh -c echo${IFS}<base64>|base64${IFS}-d|/bin/sh
  ```
  以 `${IFS}` 规避 payload 的空白切参；执行失败（`Cannot run program` 或输出回显未展开片段）时退回原路径并保留原始报错。

## 验证

- 编译：`bash tools/godzilla-bridge/build.sh` 通过（`--release 8`）。
- 模拟桩验证：
  - `python3 --version` 返回原始错误 `Cannot run program "python3"`，不再出现 `/usr/bin/which:`；
  - `for p in 1 2; do echo $p; done`、`curl -H 'Host: x' ...`、`ls /tmp | head` 经 shell 包装后脚本内容完全一致；
  - `id` 经 `which` 命中 `/usr/bin/id` 正常执行；
  - `SplitArgs` 对包装命令切分结果为 3 个参数（`/bin/sh`、`-c`、脚本）。
- 部署：镜像 `artex-pro-hardened:local` 更新为 `fabf94f432aa`（备份 `prev-20261224-shell` = `0936b1386464`）；容器内 `/opt/godzilla/godzilla-bridge.jar` 已替换并重建 worker，`/health` 正常、`8787` 返回 200。
