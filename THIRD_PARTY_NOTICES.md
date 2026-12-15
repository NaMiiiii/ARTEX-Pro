# 第三方软件声明

本文件列出 ARTEX 默认镜像新增的上游组件，以及对应许可证和源码/NOTICE 的镜像内位置。

## OWASP ZAP 与 MCP Integration

- 上游项目：[zaproxy/zaproxy](https://github.com/zaproxy/zaproxy)、[zaproxy/zap-extensions](https://github.com/zaproxy/zap-extensions)
- 固定版本：ZAP `2.17.0`、MCP Integration add-on `0.4.0`
- 上游许可：Apache License 2.0
- 镜像内上游发行文件：`/opt/zap/`
- Apache 2.0 许可证全文：`/opt/zap/ApacheLicense-2.0.txt`
- ZAP 2.17.0 上游法律声明：`/opt/zap/LEGALNOTICE.md`

## ffuf

- 上游项目：[ffuf/ffuf](https://github.com/ffuf/ffuf)
- 固定版本：`2.3.0`
- 上游许可：MIT
- 运行文件：`/usr/local/bin/ffuf`
- 许可证全文：`/usr/share/doc/ffuf/copyright`
- 内置小型 Web 路径字典：`/opt/artex/wordlists/web-common.txt`

## Puppeteer Core

- 上游项目：[puppeteer/puppeteer](https://github.com/puppeteer/puppeteer)
- 固定版本：`23.11.1`
- 上游许可：Apache License 2.0
- 包目录：`/usr/lib/node_modules/puppeteer-core/`
- 许可证全文：`/usr/share/doc/puppeteer-core/LICENSE`
- Chromium 复用镜像中 Playwright 已安装的浏览器，不另行下载。

## sqlmap

- 上游项目：[sqlmapproject/sqlmap](https://github.com/sqlmapproject/sqlmap)
- 固定源码提交：`eca9ff2e134f66a69fa64b1715b9cfcf9a1164bc`（运行版本 `1.10.11.9#dev`）
- 上游许可：GNU GPL version 2 or later，含上游 LICENSE 中的说明与例外
- 命令：`/usr/local/bin/sqlmap`
- 未修改的完整源码及许可证：`/opt/sqlmap/`
- ARTEX 仅提供独立命令行程序，不解析或转换其输出。

## wafw00f

- 上游项目：[EnableSecurity/wafw00f](https://github.com/EnableSecurity/wafw00f)
- 固定版本：`2.4.2`
- 上游许可：BSD 3-Clause
- 隔离虚拟环境：`/opt/wafw00f/`
- 命令：`/opt/wafw00f/bin/wafw00f`
- 许可证全文：`/usr/share/doc/wafw00f/copyright`
- ARTEX 通过任务代理调用 wafw00f；运行容器不会联网下载或安装工具。

## Jmg（Java 内存马生成器）

- 上游项目：[pen4uin/java-memshell-generator](https://github.com/pen4uin/java-memshell-generator)
- 固定版本：`1.0.9_250101`
- 二进制来源：BOSS 提供的发行 JAR `jmg-gui-1.0.9_250101.jar`
- SHA-256：`870dff23961d81081132728a295359f0ea8feb17543cba933bdee90295464128`
- 使用方式：作为 Java worker（`tools/jmg-bridge/`）的 compile/runtime classpath，提供一次性载荷生成能力；ARTEX 不修改、不重新分发该 JAR，JAR 不入库。
- 镜像内位置：`/opt/jmg/jmg-gui-1.0.9_250101.jar`
- 注：上游许可证信息以发行 JAR 及其公开仓库为准；部署者应自行确认使用与再分发符合上游许可与当地要求。ARTEX 仅集成生成能力，不连接目标、不提供投递。

## 哥斯拉特战版（Webshell 连接器）

- 上游项目：[BeichenDream/Godzilla](https://github.com/BeichenDream/Godzilla)
- 固定版本：哥斯拉特战版 V4.15 by BeichenDream
- 二进制来源：BOSS 提供的发行 JAR `Godzilla特战版-Webshell免杀生成.jar`
- SHA-256：`e526f348716804a11ca8720f88068ba48eac57a43165bdbabd23d6cc984a8b22`
- 使用方式：作为 Java worker（`tools/godzilla-bridge/`）的 compile/runtime classpath，提供 Shell 生成与有状态会话交互能力；ARTEX 不修改、不重新分发该 JAR，JAR 不入库。
- 镜像内位置：`/opt/godzilla/Godzilla特战版-Webshell免杀生成.jar`
- 注：上游许可证信息以发行 JAR 及其公开仓库为准；部署者应自行确认使用与再分发符合上游许可与当地要求。ARTEX 仅在已授权任务范围内集成该能力，目标地址由任务资产解析，插件执行默认禁用。
