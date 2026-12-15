# 哥斯拉 Web worker

ARTEX「安全管理 → webshell管理」的 Java 旁路 worker。复用哥斯拉特战版 4.15 JAR 作为库，封装有状态会话生成与基础交互能力；对外能力由 Go 后端（`server/godzilla.go`）代理并施加鉴权、任务与资产范围校验。

## 依赖 JAR

| 项 | 值 |
| --- | --- |
| 文件 | `lib/Godzilla特战版-Webshell免杀生成.jar`（不入库，构建/运行前放到本目录） |
| 来源 | `/Users/hgg/Desktop/Working tools/04-shell工具/Godzilla/artex/Godzilla特战版-Webshell免杀生成.jar` |
| 版本 | Godzilla 特战版 V4.15 by BeichenDream |
| SHA-256 | `e526f348716804a11ca8720f88068ba48eac57a43165bdbabd23d6cc984a8b22` |
| 用途 | compile/runtime classpath，提供 payload / cryption / plugin / C2Profile / 通道协议实现 |

## 构建

```bash
bash tools/godzilla-bridge/build.sh
# 产物：build/godzilla-bridge.jar（Main-Class: gz.bridge.GzMain）
```

编译用 `--release 8`（JDK 9+）或 `-source/-target 8`（JDK 8）；运行使用 Java 8/17/21 均可验证。容器运行阶段使用已有 `openjdk-17-jre-headless`。

## 运行

```bash
export GZ_WORKER_PORT=18091
java -cp "lib/Godzilla特战版-Webshell免杀生成.jar:build/godzilla-bridge.jar" gz.bridge.GzMain
# 输出：GZ_WORKER_READY port=18091 version=4.15
```

worker 仅绑定 `127.0.0.1`，禁止绑定 `0.0.0.0`；端口不映射到宿主机。

## 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/health` | 健康检查 |
| `GET` | `/options` | 5 payload / 27 cryption / 插件元数据 / C2Profile 清单 |
| `POST` | `/generate` | 生成普通 shell 或 C2 shell |
| `POST` | `/session` | 建立会话并完成连接测试 |
| `GET` | `/session` | 列出当前 worker 会话 |
| `POST` | `/session/{id}/files` | list/read/write/delete/mkdir/move |
| `POST` | `/session/{id}/exec` | 命令执行 |
| `POST` | `/session/{id}/sql` | SQL 执行 |
| `GET` | `/session/{id}/plugins` | 插件清单（默认禁用） |
| `DELETE` | `/session/{id}` | 关闭会话 |

请求体上限 4 MB；文件读写上限 2 MB；命令/SQL 输出上限 512 KiB；会话空闲 30 分钟回收。

请求建立会话必须带 `assetIdVerified: true`。该字段由 Go 后端在 `GetByIDsInScope` 校验通过后设置；worker 自身不判断资产范围，不接受浏览器直接提交的目标 URL。

## headless 适配说明

`ApplicationContext` 静态块会创建 `JFrame`/`JLabel`，headless 下会因 `systemDefaultFont` 为 null 中断注册表初始化。worker 在加载 `core.ApplicationContext` 前通过 `sun.misc.Unsafe.staticFieldOffset` 写入非 null 字体，再触发类初始化；静态块中的 GUI 探测失败后保留该字体，使注册表扫描正常完成。已验证 Java 8 与 Java 21 下均返回 5 payload / 27 cryption。

`StartProcessor.processors` 会在生成阶段弹出处理器/转义选择对话框。worker 启动时清空该表，跳过交互式混淆，生成结果与原 GUI 的默认模板链路一致但不做二次处理器转义。

`@PropertyAnnotation` 字段由 `RuntimeAdapter.injectProperties()` 按默认值注入，`suffix` 支持请求覆盖与分号列表取首项。C2 使用内置 `ARTEX_DEFAULT` profile，不读取外部 `c2profile/` 目录，也不调用会弹窗的 GUI 选择逻辑。

## 冒烟测试

先启动 worker：

```bash
export GZ_WORKER_PORT=18091
java -cp "lib/Godzilla特战版-Webshell免杀生成.jar:build/godzilla-bridge.jar" gz.bridge.GzMain
```

再运行：

```bash
bash tools/godzilla-bridge/smoke.sh 18091
```

覆盖 health、注册表、Java/PHP/ASP 生成、C2 生成、非法组合拒绝、未验证目标拒绝、不存在会话拒绝。当前结果：`PASS=9 FAIL=0`。

## 安全约束

- worker 仅绑定 `127.0.0.1`，端口不映射宿主机。
- 不写 `data.db`，不加载外部插件 JAR，不实例化插件面板。
- 插件调用默认禁用；HTTP 与 Agent 工具均返回「插件未启用」。
- 错误统一封装，不回传 Java 堆栈、目标响应原文、pass/secretKey/headers。
- 会话与操作串行化，空闲 30 分钟回收，进程退出时关闭全部会话。
