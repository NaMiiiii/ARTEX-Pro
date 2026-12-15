# Jmg 生成 worker

ARTEX「安全管理 → Jmg管理」的 Java 旁路 worker。复用 Jmg 1.0.9 的 JAR 作为库，暴露极薄的 HTTP 接口，只做**一次性载荷生成**，不连接目标。对外能力由 ARTEX Go 后端（`server/jmg.go`）代理并施加鉴权与任务范围校验。

## 依赖 JAR

| 项 | 值 |
| --- | --- |
| 文件 | `lib/jmg-gui-1.0.9_250101.jar`（不入库，构建/运行前放到本目录） |
| 来源 | `/Users/hgg/Desktop/Working tools/13-漏洞利用/Java反序列化/jmg-gui/` |
| 版本 | Jmg 1.0.9_250101（`Constants.JMG_VERSION`） |
| SHA-256 | `870dff23961d81081132728a295359f0ea8feb17543cba933bdee90295464128` |
| 用途 | 作为 compile/runtime classpath，提供 javassist、servlet API、表达式封装等全部依赖 |

选择 GUI JAR 而非 CLI JAR：表达式封装类 `me.gv7.woodpecker.plugin.exprs.*` 仅存在于 GUI JAR，CLI JAR 不含。JAR 内无 JSON 库，worker 自带 `Json.java`（零新增依赖）。

## 构建

```bash
bash tools/jmg-bridge/build.sh
# 产物：build/jmg-bridge.jar（Main-Class: jmg.bridge.Main）
```

编译用 `--release 8`（JDK 9+）或 `-source/-target 8`（JDK 8），与 JAR 字节码级别一致。运行以 Java 8/17 均可，容器使用 JRE 17。

## 运行

```bash
export JMG_WORKER_PORT=18081
java -cp "lib/jmg-gui-1.0.9_250101.jar:build/jmg-bridge.jar" jmg.bridge.Main
# 输出：JMG_WORKER_READY port=18081 version=1.0.9_250101
```

worker **仅绑定 127.0.0.1**，禁止绑定 `0.0.0.0`；端口不映射到宿主机。仅两个路由：

- `GET /health` → `{"status":"ok","version":"1.0.9"}`
- `POST /generate` → 见实施规范 `dev_docs/plan/2026-12-14-Jmg管理开发规范与实施节点.md` §1.6

请求体上限 4 MB，产物上限 2 MB，Custom class 上限 2 MB 且校验魔数 `CA FE BA BE`。

## 冒烟测试

先启动 worker，再运行：

```bash
bash tools/jmg-bridge/smoke.sh 18081
```

覆盖 7 类用例：基线生成、8 种输出格式、WFHandlerMethod 矩阵、Jakarta/Valve 矩阵、6 种表达式封装、Custom 上传校验、10 并发不串扰。

## 设计说明

### ClassPool 并发策略（降级方案）

Jmg 源码中 `IShellGenerator.pool`、`InjectorGenerator.UtilPlus.pool`、`JavassistUtil.pool` 均为 `ClassPool.getDefault()` 静态单例，多个请求的模板改写会互相污染。理想方案是每请求 `new ClassPool(true)`，但这些静态引用无法从外部替换，因此按实施规范 §1.3 第 5、9 条采用降级方案：

1. `GenerationService.generate()` 以 `synchronized` 保证单进程串行；HttpServer 使用默认单线程执行器。
2. 每次生成后在 `finally` 中通过反射读取 `ClassPool.classes` 缓存并逐项 `detach()` + 清空，避免模板类污染下一请求。
3. 已验证 10 并发请求无串扰（各请求 pass/key 与自身一致，载荷非空）。

若后续需要并发，使用**多 worker 进程**而非共享 ClassPool 加锁，避免引入 Javassist 竞态。

### 输出格式与 delivery

- 文本格式（`BASE64` `BCEL` `BIGINTEGER` `JSP` `JS`）：载荷放响应 `text` 字段，`contentType` 为 `text/plain; charset=utf-8`。
- 二进制格式（`CLASS` `JAR` `JAR_AGENT`）：载荷放 `base64` 字段，由 Go 层解码落盘。
- 表达式封装：输出 `text`，`format` 标记为 `EXPR:<encoder>`，不使用 outputFormat。

### 已知差异

- WFHandlerMethod 的 `urlPattern`：GUI 对未指定路径生成 6 位随机小写路径；worker 沿用 `AbstractConfig.build()` 的默认值 `/*`。调用方可显式传 `urlPattern` 覆盖，不影响生成正确性。
- `JAR_AGENT` 格式：Jmg 内部会创建临时 JAR 文件（系统临时目录），由操作系统/容器回收，不由 worker 请求临时目录管理。
- 单个 `JAR_AGENT` 产物约 1.18 MB（base64 后），接近 2 MB 产物上限；更大载荷可能触发限制。

### 安全约束

- 服务端不连接目标、不执行上传的 class、不回传堆栈与凭据原文。
- 所有错误经统一 `WorkerError` 结构返回中文消息；原始堆栈仅写 worker 的 stderr，不进入 HTTP 响应。独立运行 worker 时 stderr 可用于调试；Go 后端拉起 worker 时不接管其 stdout/stderr，避免任何参数片段进入服务端日志，就绪判定依赖 `/health` 轮询。
- `savePath` 不接受外部输入，文件型产物写入请求临时目录并在 `finally` 清理。
