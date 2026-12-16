# 立足点会话通道 Web 化与 Docker 集成开发方案（v2 · 哥斯拉替换版）

> 日期：2026-12-16（v1 同日，v2 同日修订）
> 适用仓库：`/Users/hgg/Desktop/ARTEX-Pro-main`（Docker 部署的实际运行实例为 `artex-pro-main-artex-1`）
> 配套文档：
> - 开发前准备：`dev_docs/dev/2026-12-16-内网会话通道移植-AI正式开发前准备.md`
> - 实施准则 v2：`dev_docs/dev/2026-12-16-立足点会话通道实施AI开发准则.md`
> - UI 还原示意：`ymh-会话通道UI还原示意.html`
> 修订说明（v1 → v2）：按用户要求，《内网》的“生成 webshell”与“连接 webshell”两项改为复用 ARTEX-Pro 现成的哥斯拉能力（`/api/security/godzilla/*` 与 `godzilla_records`），其余（会话台账、工作台、隧道、凭据、拓扑、移交内网、待授权网段）保持不变。v1 中的 `session/` 自研协议包、自研加密马、`foothold_sessions` 表与 6 个 ymh agent 工具默认不再实施；是否保留见第 10 节决策项。

## 1. 目标与范围

在 ARTEX-Pro 的《内网》页面（`安全管理 → 内网作战`）落地 artex-ymh 的立足点会话通道 Web 化能力，并随 Docker 镜像交付；其中“生成 webshell”“连接 webshell”直接复用现有哥斯拉模块（`server/godzilla.go`、`server/godzilla_records.go`、`db/godzilla_records.go`、`agent/tools_godzilla.go` 与 `web/src/app/(main)/security/webshell/`），不重写协议、不新增自研马体。

范围内：
1. 前端《内网》页面 `web/src/app/(main)/security/intranet/`：生成 webshell 抽屉、连接 webshell 抽屉、会话台账（活跃会话 + 连接记录）、工作台（命令执行 + 文件管理）、隧道、凭据、拓扑、移交内网、待授权网段（后五项沿用 UI 还原示意，本次替换不影响其设计）。
2. 复用哥斯拉 HTTP API 完成生成与连接（第 5 节），默认不新增后端路由、不新增数据表、不改 schema。
3. 前端 API 封装与类型（`web/src/lib/api.ts`、`web/src/lib/types.ts`），优先复用既有 `Godzilla*` 方法/类型，仅补充内网聚合类型。
4. 侧边栏菜单入口、任务过滤、错误态与空态。
5. Docker 镜像重建、compose 切换与回滚方案（第 7 节，沿用 v1）。

不在范围内：
- 修改 `server/godzilla.go`、`server/godzilla_records.go`、`agent/tools_godzilla.go`、`db/godzilla_records.go`、`db/schema.sql` 的既有行为（确需触碰先停下问）。
- 新增 `session/` 协议包、自研加密马（AES-256-GCM / CBC+HMAC）、`foothold_sessions` 表、ymh 6 个 agent 工具（默认）。
- 沙箱化本功能、修改 `guard`/RoE 语义、修改 planner/worker 调度、分布式部署。

## 2. 已核对的现有工程事实

| 项 | 现状 | 位置 |
|---|---|---|
| 安全管理菜单 | `安全管理` 下现有 `Jmg管理`、`webshell管理`、`Skill技能库` 三项 | `web/src/navigation/sidebar/sidebar-items.ts` 安全管理子项 |
| 前端安全页面 | 独立目录 + `_components` 分面板；webshell 页为 `page.tsx` + 8 个 Panel（约 1734 行） | `web/src/app/(main)/security/webshell/` |
| 前端 API 封装 | `web/src/lib/api.ts` 的 `api` 对象按模块分组（`// ---- 安全管理 → webshell管理（哥斯拉特战版） ----`）；类型在 `web/src/lib/types.ts` | `web/src/lib/api.ts`、`types.ts` 的 `Godzilla*` 类型 |
| 哥斯拉路由 | 20 条 `mux.HandleFunc("... /api/security/godzilla/...")`，全部在 `s.Handler()` 内注册并受 `requireAuth` 保护 | `server/server.go` 中 `// 安全管理 → webshell管理` 段 |
| 鉴权 | `s.requireAuth(mux)` 全局包裹，仅 `/api/auth/*` 与 `/api/health` 放行；安全接口靠任务存在性校验（`gzTaskExists`） | `server/server.go`、`server/godzilla.go` |
| 哥斯拉 worker | `gzWorker` 懒启动 Java 子进程 `gz.bridge.GzMain`，仅绑 `127.0.0.1:<随机空闲端口>`；JAR 来自 `GZ_WORKER_JAR`/`GODZILLA_JAR` 或 `/opt/godzilla/` 与 `build/godzilla-bridge.jar`；常量 `gzWorkerTimeout=60s`、`gzHealthTimeout=10s`、`gzRequestMaxBytes=4<<20`、`gzUploadMaxBytes=2<<20`、`gzArtifactMax=2<<20`、`gzOwnerUI="ui"`、`gzOwnerAgent="agent"` | `server/godzilla.go` 顶部与 `gzWorker` |
| 生成产物 | `gzDoGenerate` 把产物落盘到 `gzTaskArtifactDir(dataDir, taskID)`（`id.ext` + `id.meta`），响应 `artifactId`/`downloadUrl=/api/security/godzilla/artifacts/{id}?taskId=`；审计 `gzAudit(taskID,"generate","",payload+"/"+cryption,200)` | `server/godzilla.go` `gzGenerate`/`gzGenerateDownload`/`gzDoGenerate` |
| 连接会话 | `gzSessionOpen` 要求 `taskId`、`assetId>0`、`pass`、`secretKey`、`payload`、`cryption`；目标 URL 由 `gzAssetTargetURL` 经 `Assets().GetByIDsInScope` + `gzResolveAssetURL` 解析；会话 ID 为 `gz-<sha256 前 16 hex>`；成功后写入内存 `gzSessions`（`Owner=ui`）并异步 `recordGodzillaSession` upsert `godzilla_records`；审计 `gzAudit(taskID,"session_open",...)` | `server/godzilla.go` `gzSessionOpen`/`gzDoSessionOpen`/`gzAssetTargetURL`/`gzResolveAssetURL` |
| 会话访问控制 | `gzAuthorizeSession` 要求会话存在（否则 404）且 `Owner==ui`（否则 403“无权访问该会话”），可选 `taskId` 查询参数需匹配；会话列表只返回 `Owner==ui && TaskID==taskID` | `server/godzilla.go` `gzAuthorizeSession`/`gzSessionList` |
| 连接记录 | 表 `godzilla_records`：`pass`/`secret_key` 为明文列（供重连），唯一索引 `(task_id,url,pass,payload,cryption)`，索引 `(task_id, updated_at DESC)`；`UpsertGodzillaRecord` 冲突时只更新时间戳与连接参数，保留 `remark`；`gzRecordConnect` 从 DB 取完整记录重连，响应附 `recordId`，不重新校验资产 scope | `db/schema.sql`、`db/godzilla_records.go`、`server/godzilla_records.go` |
| 审计 | `gzAudit` 仅 `log.Printf`，不含凭据（combo 仅 `payload/cryption`） | `server/godzilla.go` `gzAudit` |
| agent 桥接与工具 | `agent.SetGodzillaBridge(&godzillaBridgeImpl{s: s})`；`agent/tools_godzilla.go` 8 工具：`godzilla_session_open/close/files/exec/sql/plugins/records/record_connect`（无生成类工具） | `server/server.go`、`agent/tools_godzilla.go` |
| 前端构建与内嵌 | `web` 静态导出，`build.sh` 执行 `npm run build:static` 并 `rsync web/out/ → server/webui/dist/`，Go 以 `-tags embedui` 内嵌 | `build.sh`、`server/webui_embed.go` |
| 镜像构建 | `Dockerfile` 不在镜像内编译，`COPY dist/${TARGETARCH}/artex /app/artex`，依赖预编译二进制 | `Dockerfile` |
| compose | `artex` 使用 `ghcr.io/wpsec/artex-pro:${ARTEX_TAG:-latest}`，挂载 `./data:/app/data`、`./skills:/app/skills`，端口 `8787`、`127.0.0.1:8788` | `docker-compose.yml` |
| 当前运行实例 | `artex-pro-main-artex-1` 运行旧镜像；`main` 为正式分支，`artex-dev` 为开发分支 | `docker ps`、`git branch` |

结论：生成与连接无需新写协议，前端直接复用 `/api/security/godzilla/*`；工作台因会话协议是哥斯拉而必须走哥斯拉会话端点；后端默认零改动（零新增路由、零 schema 变更）。

## 3. 总体架构

```
┌────────────── Docker 内 artex 主容器 ───────────────────────────┐
│ 《内网》页面 /security/intranet（React）                         │
│   生成抽屉 ──► godzilla/health|options|generate|artifacts       │
│   连接抽屉 ──► godzilla/sessions | records/{id}/connect          │
│   台账     ──► godzilla/sessions + godzilla/records              │
│   工作台   ──► godzilla/sessions/{id}/exec|files|basics|sql|...  │
│                    │                                             │
│                    ▼                                             │
│        server/godzilla.go（既有：任务/资产范围校验、Owner=ui、    │
│        产物落盘、审计日志）+ server/godzilla_records.go（既有）   │
│             │                         │                          │
│             ▼                         ▼                          │
│     gzWorker（Java，127.0.0.1）   db/godzilla_records.go         │
│     gz.bridge.GzMain              （已有表 godzilla_records）     │
└──────────────────────────────────────────────────────────────────┘
                        │ HTTP(S)
                        ▼
                 目标 webshell（哥斯拉协议）
```

关键原则：
1. **复用不重写**：生成、连接、台账、工作台全部调用既有哥斯拉路由；《内网》只做编排与呈现，不复制哥斯拉协议逻辑。
2. **同源校验**：连接的目标 URL 只由后端 `gzAssetTargetURL(taskID, assetID)` 解析（资产须在任务 scope 内），前端不传 URL、不拼 URL。
3. **不改哥斯拉**：`server/godzilla.go`、`server/godzilla_records.go`、`agent/tools_godzilla.go`、`db/godzilla_records.go`、`db/schema.sql` 保持原样；若后续决策要求改动，先停下确认。
4. **零 schema 变更（默认）**：会话台账数据源为 `godzilla_records`（持久）+ 内存 `gzSessions`（活跃，`owner=ui`）；重启后活跃会话丢失，可经记录重连恢复。
5. **agent 侧不变**：agent 继续使用既有 8 个 `godzilla_*` 工具（`godzilla_session_open` 负责连接、`godzilla_records`/`godzilla_record_connect` 负责记录与重连）；本次不新增 ymh 6 工具。

## 4. 后端设计

### 4.1 数据模型（默认不新增表、不改表）

- 复用 `godzilla_records`：
  - 写入：仅由既有 `recordGodzillaSession` → `UpsertGodzillaRecord` 在连接成功后异步完成；唯一键 `(task_id, url, pass, payload, cryption)` 冲突时只刷新连接参数与 `updated_at`，不覆盖 `remark`。
  - 读取：`ListGodzillaRecords(ctx, taskID, limit)`（`limit<=0` 取 200，上限 500，`updated_at DESC, id DESC`）；返回给前端的记录视图不含 `pass/secret_key`。
  - 备注/删除/重连：复用 `UpdateGodzillaRecordRemark`、`DeleteGodzillaRecord`、`GetGodzillaRecordForConnect` 与 `gzRecordUpdate`/`gzRecordDelete`/`gzRecordConnect`。
- 活跃会话：`gzSessions` 内存 map，条目 `gzSessionMeta{ID, Owner, TaskID, AssetID, TargetURL, Payload, Cryption, CreatedAt}`；`Owner=ui`、`TaskID` 严格隔离。
- 生成产物：`gzTaskArtifactDir(s.m.dir, taskID)` 下 `id.ext` + `id.meta`，上限 2MB，不写库。
- 若决策 D1 选择“新建 `foothold_sessions` 映射表”或 D6 需新增聚合只读接口，则先经用户确认再补本节；否则本节为最终形态。

### 4.2 服务层（默认无新增）

- 默认不新增 `server/session_service.go`、不新增 `server/session_http.go`、不注册 `/api/security/session/*`。
- 若确需聚合接口（如 `GET /api/security/intranet/overview?taskId=`），只允许：读取 `gzSessions` + `ListGodzillaRecords` 做只读统计、必须 `gzTaskExists` 校验、必须有单测；且先经用户确认。

### 4.3 agent 工具（不变）

- `agent/tools_godzilla.go` 8 工具与 `agent/toolcatalog.go` 种子保持原样；不新增 `register_session`/`generate_webshell`/`session_exec`/`session_read`/`session_write`/`session_recon`（决策 D2 为 B 时另议）。

## 5. HTTP API 设计

全部复用既有哥斯拉路由（JWT 保护，`requireAuth`），不新增鉴权豁免；`taskId` 必填并校验任务存在；响应不含 `pass`/`secretKey`（生成接口按哥斯拉既有语义返回产物信息）。

### 5.1 生成 webshell（替换点一）

| 方法 | 路径 | 处理器 | 用途 | 请求要点 | 响应要点 |
|---|---|---|---|---|---|
| GET | `/api/security/godzilla/health` | `gzHealth` | worker 探活 | 无 | `{"worker": ...}` |
| GET | `/api/security/godzilla/options` | `gzOptions` | 生成表单枚举 | 无 | worker `/options` 原始 JSON（503 时提示不可用） |
| POST | `/api/security/godzilla/generate` | `gzGenerate` | 生成马体 | `{taskId, payload, cryption, pass, secretKey, suffix?, c2ProfileName?, c2ProfileYaml?}` | `{format, payload, cryption, bytes, filename, suffix, contentBase64, artifactId, downloadUrl}` |
| GET | `/api/security/godzilla/artifacts/{id}?taskId=` | `gzGenerateDownload` | 下载产物 | 路径 `id` + `taskId` | 附件流 |

### 5.2 连接 webshell（替换点二）与记录

| 方法 | 路径 | 处理器 | 用途 | 请求要点 | 响应要点 |
|---|---|---|---|---|---|
| POST | `/api/security/godzilla/sessions` | `gzSessionOpen` | 建立会话 | `{taskId, assetId, pass, secretKey, payload, cryption, headers?, reqLeft?, reqRight?, encoding?, connTimeout?, readTimeout?, proxyType?, proxyHost?, proxyPort?, suffix?, c2ProfileName?, c2ProfileYaml?}` | worker 返回的 `result` 对象 |
| GET | `/api/security/godzilla/sessions?taskId=` | `gzSessionList` | 活跃会话列表 | `taskId` | `{"sessions":[{sessionId, taskId, assetId, targetUrl, payload, cryption, createdAt}]}` |
| DELETE | `/api/security/godzilla/sessions/{id}` | `gzSessionDelete` | 断开活跃会话 | `id`（可选 `taskId`） | worker 返回 |
| GET | `/api/security/godzilla/records?taskId=` | `gzRecordList` | 连接记录列表 | `taskId` | `{"records":[...]}`（无凭据） |
| PATCH | `/api/security/godzilla/records/{id}?taskId=` | `gzRecordUpdate` | 修改备注 | 查询 `taskId` + body `{remark}`（≤500 字符） | `{"updated":true}` |
| DELETE | `/api/security/godzilla/records/{id}?taskId=` | `gzRecordDelete` | 删除记录 | `taskId` | 删除结果 |
| POST | `/api/security/godzilla/records/{id}/connect?taskId=` | `gzRecordConnect` | 记录重连 | `taskId` | worker `result` + `recordId` |

### 5.3 工作台（跟随会话协议）

| 方法 | 路径 | 处理器 | 用途 |
|---|---|---|---|
| POST | `/api/security/godzilla/sessions/{id}/exec` | `gzSessionExec` | 命令执行（`{"command":"..."}`） |
| GET | `/api/security/godzilla/sessions/{id}/files` | `gzSessionFiles` | 列目录 |
| GET | `/api/security/godzilla/sessions/{id}/files/download` | `gzSessionFileDownload` | 分块下载文件 |
| POST | `/api/security/godzilla/sessions/{id}/files` | `gzSessionFileMutate` | 写入/上传/建目录/新建：JSON `{op, path, contentBase64?, offset?, target?}`（op 白名单 `write/mkdir/createFile/writeChunk/move/size`）或 multipart（`path`+`file`）；请求体 4MB 上限，单文件 2MB |
| DELETE | `/api/security/godzilla/sessions/{id}/files` | `gzSessionFileDelete` | 删除文件 |
| GET | `/api/security/godzilla/sessions/{id}/basics` | `gzSessionBasics` | 基础信息（D6） |
| POST | `/api/security/godzilla/sessions/{id}/sql` | `gzSessionSQL` | SQL（D6） |
| GET/POST | `/api/security/godzilla/sessions/{id}/plugins` | `gzSessionPlugins` | 插件（D6） |

错误映射沿用哥斯拉既有语义：400（`缺少 taskId`/`缺少 assetId`/`assetId` 越界“资产不在任务授权范围内”/必填缺失/`缺少 command`/`缺少 sessionId`）、403（`无权访问该任务`/`无权访问该会话`）、404（`会话不存在或已回收`/`连接记录不存在`/`产物不存在`）、503（`服务暂不可用`/`生成服务暂不可用`/`数据库不可用`）。

## 6. 前端设计

### 6.1 菜单与路由

- `web/src/navigation/sidebar/sidebar-items.ts` 的 `安全管理 → subItems` 新增会话通道入口（推荐 `{ id: "intranet", title: "内网作战", url: "/security/intranet", icon: ... }`，最终以决策 D4 为准）。
- 新页面目录 `web/src/app/(main)/security/intranet/page.tsx` + `_components/`，视觉与交互沿用 `security/webshell/page.tsx` 与 `ymh-会话通道UI还原示意.html`：头部（视图切换、任务下拉、刷新、生成 Webshell 按钮）+ 标签页（会话台账 / 隧道 / 凭据 / 拓扑），任务详情含待授权网段。

### 6.2 页面结构

| 组件 | 职责 | 数据来源 |
|---|---|---|
| `GenerateDrawer.tsx`（页签“生成马体”） | payload/cryption 下拉（options）、`pass`/`secretKey`（含本地“随机生成”填充）、`suffix`/C2Profile；提交生成；结果卡展示 `filename/bytes/payload/cryption` 与下载按钮 | `godzillaHealth/Options/Generate/DownloadArtifact` |
| `ConnectDrawer.tsx`（页签“连接已有马”） | 资产下拉（任务范围内资产，必选）；payload/cryption/pass/secretKey；高级项（encoding/headers/超时/proxy/C2Profile）默认折叠；“从连接记录选择”切换为重连模式 | `godzillaSessionOpen` / `godzillaRecordConnect` |
| `SessionPanel.tsx` | 台账：合并 `godzillaSessions(taskId)`（活跃，可操作）与 `godzillaRecords(taskId)`（历史，可重连/备注/删除）；列：目标/资产、payload/cryption 徽标、状态（活跃/历史）、时间、操作（工作台、重连、备注、删除、断开） | `godzillaSessions` / `godzillaRecords` |
| `ExecPanel.tsx` | 终端：命令输入、发送、输出展示（含截断/超时标记）、复制 | `godzillaExec` |
| `FileManagerPanel.tsx` | 目录浏览、读取/下载、写入/上传（≤2MB）、删除、新建/建目录 | `godzillaFiles/FileDownload/FileWrite/FileDelete/FileMkdir/FileCreate/FileChunkUpload` |
| `TunnelsTab.tsx` / `CredsTab.tsx` / `TopologyTab.tsx` / `PendingScopeCard.tsx` | 其他内网模块，按 UI 还原示意保留不变 | 各自既定接口 |

注：`SessionPanel` 只展示 `owner=ui` 的活跃会话（哥斯拉 `gzSessionList` 语义），agent 会话不进入 UI 台账；历史记录来自 `godzilla_records`，列表无 `owner` 字段，按任务归属展示即可。

### 6.3 API 与类型

- `web/src/lib/api.ts`：优先直接复用既有 `godzilla*` 方法；如需语义化别名，新增分组 `// ---- 安全管理 → 内网作战 ----` 仅做薄封装（转发到既有方法），不重复实现请求。
- `web/src/lib/types.ts`：复用 `GodzillaOptions`、`GodzillaGenerateRequest`、`GodzillaSession`、`GodzillaSessionOpenRequest`、`GodzillaSessionResult`、`GodzillaRecord`、`GodzillaRecordConnectResult`；仅新增内网视图聚合类型（如 `IntranetSessionRow`）。
- 前端严格 TypeScript，通过仓库 Biome 检查；不引入新依赖。

### 6.4 替换点交互冻结（与 UI 还原示意差异）

| 原示意（ymh） | v2（哥斯拉替换） |
|---|---|
| 本地随机 32 字节 key 并拼 PHP/JSP 模板生成马体 | 删除本地模板生成；改调 `godzillaGenerate`，密钥由用户输入或本地随机填充表单后提交；产物由后端落盘并给下载地址 |
| 手填 URL + 密码 + 语言探测登记会话 | 改为选任务 + 选资产（`assetId`）+ payload/cryption/pass/secretKey；URL 由后端解析；错误原文展示 |
| 会话台账显示 kind/lang/safeUrl/探活/移交 | 台账显示活跃会话与历史记录，徽标用 payload/cryption；探活/移交等原属 ymh 协议的动作改为哥斯拉语义（重连/断开/备注） |
| 工作台走 ymh 会话协议 | 工作台走哥斯拉会话端点（exec/files） |

“其他不变”的边界：隧道、凭据、拓扑、移交内网、待授权网段、任务过滤、头部与抽屉交互风格、三套确认弹窗与 toast 队列保持原示意设计。

## 7. Docker 镜像集成与部署方案（沿用 v1）

### 7.1 为什么不能只重启

当前运行镜像是 `ghcr.io/wpsec/artex-pro:latest`，前端静态资源通过 `-tags embedui` 编译进 Go 二进制。新增页面/接口必须：
1. 重新构建前端 `web/out` 并同步到 `server/webui/dist`；
2. 重新编译 Go 二进制（含新代码与 embedui）；
3. 用新二进制重建 Docker 镜像；
4. 用新镜像重建 `artex` 容器；postgres 与数据卷不变。

### 7.2 构建路径

```bash
cd /Users/hgg/Desktop/ARTEX-Pro-main
# 1) 前端 + Go（目标 linux/arm64，与本机 Docker 一致；服务器 amd64 则改 amd64）
./build.sh --target linux/arm64
# ⚠ 实测（2026-12-16 P1）：build.sh 产物目录为 dist/artex-linux-arm64/artex，
#   与 Dockerfile:112 的 COPY dist/${TARGETARCH}/artex 不匹配，构建镜像前需适配：
mkdir -p dist/arm64 && cp dist/artex-linux-arm64/artex dist/arm64/artex
# 2) 构建镜像（TARGETARCH 与二进制目录匹配）
TARGETARCH=arm64 docker build --build-arg TARGETARCH=arm64 -t artex-pro-intranet:local .
```

已实测的构建阻塞点与绕过方式（2026-12-16 P1 验证）：
- ~~`Dockerfile` 首行 `# syntax=docker/dockerfile:1` 需访问 auth.docker.io~~ **实测复现 502**；绕过：生成去首行副本 `tail -n +2 Dockerfile > dist/Dockerfile.non-syntax` 后以 `-f dist/Dockerfile.non-syntax` 构建（Dockerfile 无 `--mount`/heredoc 等 BuildKit 专有特性，已核对）。副本**不可放 /tmp**——build context 传输阶段会因 xattr 权限失败，须放仓库内（dist/ 已 gitignore）。
- 基础镜像拉取 502 为**间歇性**：build 内失败，单独 `docker pull eclipse-temurin:17-jdk` 重试即成功；构建前先 `docker pull` 预热 `eclipse-temurin:17-jdk`、`ghcr.io/zaproxy/zaproxy:2.17.0`、`python:3.12-slim-bookworm`（本地已缓存 node:22-alpine、golang:1.26-alpine、python:3.12-slim-bookworm、postgres:16-alpine）。
- `Dockerfile` 依赖 GitHub 下载（ffuf/sqlmap 等）；网络受限时提前缓存或用代理。
- 哥斯拉 worker JAR 构建链已核对：镜像内 `/opt/godzilla/`（godzilla-bridge.jar + Godzilla特战版 JAR），`Dockerfile:58-61` 构建、`:103-104` 拷贝；实测容器内 `/health` 返回 `{"worker":"ok"}`。

### 7.3 部署与回滚

- 升级前：`pg_dump` 备份当前库；记录旧镜像 ID（`docker image inspect`）与 compose 变量。
- 切换：`docker compose up -d --no-deps artex`（保留 postgres 运行）；启动后看日志确认监听正常；访问 `http://localhost:8787/security/intranet` 冒烟。
- 数据兼容：不新增表、不改 schema，旧镜像可直接运行；回滚 = 切回旧镜像。
- 验证清单：登录 JWT；新旧安全页面（jmg/webshell）正常；侧边栏菜单出现；生成成功并可下载产物；连接成功并入台账（records 出现一行、响应无凭据）；工作台 exec 与文件列表可用；重启容器后活跃会话消失但记录可重连；未登录访问 `/api/security/godzilla/*` 返回 401。

## 8. 开发阶段与交付物

| 阶段 | 内容 | 验收门槛 |
|---|---|---|
| P0 | 现状核对、决策确认（D1–D8）、契约冻结、安全合规基线 | 《现状核对表》《决策确认单》《契约冻结表》输出且用户确认；`go build ./...` 基线通过 |
| P1 | 测试资产与基线验证（假目标、隔离库、worker 健康检查、构建与回滚路径） | 夹具可用；基线测试/构建原始输出留痕；阻塞点书面说明 |
| P2 | 前端《内网》页面：生成抽屉、连接抽屉、台账、工作台、路由菜单、类型 | `npm run build:static`、tsc、Biome 通过；页面手工冒烟通过 |
| P3 | 后端最小改动（仅当 D1 选择建表或第 4.2 节聚合接口获批）与测试 | `go test -race`、`go vet`、`gofmt` 通过；覆盖率达标 |
| P4 | 镜像重建、compose 切换、容器内验证、回归、回滚演练 | 第 7.3 节验证清单通过；文档落 `dev_docs/dev/2026-12-16-内网会话通道-P4-实现记录.md` |

每阶段结束必须输出：变更文件、实际执行的验证命令与结果、未完成项/偏差、下一步。

## 9. 测试与验收

### 9.1 现成测试靶标（2026-12-16 已验证，P2/P4 冒烟直接复用）

- 反序列化靶场：宿主 `~/springboot-vuln/target/deser-demo-1.0.0.jar --server.port=8081`（POST `/vuln` 接收 base64 序列化 payload；`GET /debug` 可查 adaptedInterceptors）。
- 靶场内已驻留**补丁版**哥斯拉内存马（`dev_docs/jmg-memshell-fix/jmg_cc6_fix.ser.b64` 注入，1 个 `SecurityHandler`；直接 curl gate 路径 404 属正常放行，须走哥斯拉协议验证）。
- 会话参数：pass `artex1`、secretKey `pxk3ke4`、payload `JavaDynamicPayload`、cryption `JAVA_AES_BASE64`、header `X-Access-Token: artex-gz`；实测 `exec` 返回 `id` 正常。
- 资产登记（三要素缺一不可，实测结论）：① 资产插入（`POST /api/assets`，URL **必须** `http://host.docker.internal:8081/vuln`，容器内可达）；② 挂载任务（`POST /api/tasks/123/assets` 传 `asset_ids`）；③ 任务 scope 覆盖目标（同接口传 `scope:[{kind:"ip",value:"127.0.0.1"}]`）。缺任一项 `gzAssetTargetURL` 即 403/400。

### 9.2 必测用例

1. 生成：health/options 200；generate 成功返回 `artifactId`/`downloadUrl`；下载需 `taskId` 且 400/403/404 正确；必填缺失 400 原文；worker 不可用 503。
2. 连接：缺 `assetId` 400；越界资产 400“资产不在任务授权范围内”；任务不存在 403；必填缺失 400；worker 失败原文透传；成功后 `godzilla_records` 出现一行并按唯一键去重（保留 remark）；响应不含凭据。
3. 台账：`sessions` 仅含 `owner=ui` 且当前任务；`records` 按任务过滤、不回显凭据。
4. 工作台：exec 空命令 400；跨任务 sessionId 403；文件列表/读取/写入/删除；`gzAuthorizeSession` 对非 ui owner 拒绝。
5. 重连：`records/{id}/connect` 返回含 `recordId`；记录不存在 404。
6. 前端：TypeScript、Biome、`npm run build:static` 通过；空任务、无会话、请求失败有明确提示；1280 宽与常见窄屏不溢出。
7. 回归：既有 webshell/jmg/Skill 页面与 API 不受影响，现有测试基线对比无新增失败。
8. 安全：凭据扫描（日志、响应、前端存储无 `pass`/`secretKey`）；跨任务与范围外资产拒绝；不访问公网。

## 10. 待决策项（开工前确认）

见 `dev_docs/dev/2026-12-16-内网会话通道移植-AI正式开发前准备.md` 第 3 节，编号一致：D1 台账数据源、D2 ymh agent 工具去留、D3 连接目标来源、D4 路由菜单、D5 session_recon、D6 工作台面板范围、D7 凭据存储、D8 重连二次范围校验。默认值均为“A 选项”。

## 11. 风险与缓解

| 编号 | 风险 | 缓解 |
|---|---|---|
| R1 | 凭据泄露到 UI/日志/前端存储 | 响应不含凭据（`sessions`/`records` 已核对）；`gzAudit` 只记 `payload/cryption`；前端凭据只存组件 state；测试断言扫描 |
| R2 | 任务删除后 `godzilla_records` 可能存在悬挂记录（表无外键） | 开工核对任务删除逻辑；记为风险，不在本次擅改；必要时提新需求 |
| R3 | `gzRecordConnect` 不重新校验资产 scope，任务范围缩小后重连仍用旧 URL | 默认维持既有行为并在文档标注；如需收敛，按 D8 经用户批准后改 |
| R4 | 活跃会话仅存内存，容器重启即丢失 | 台账区分活跃/历史；历史记录经 `records/{id}/connect` 重连；UI 提示会话已断开 |
| R5 | 连接依赖 `assetId`，用户习惯“填 URL 直连”易误用 | 连接抽屉强制选资产（D3=A）；资产无 URL/域名时引导先补全资产 |
| R6 | 构建链较长、网络受限导致 P4 失败 | P1 先验证构建路径与基础镜像；分步执行并记录阻塞点；必要时容器内构建 |
| R7 | 前端改动影响现有 webshell 页面 | 新增独立目录 `/security/intranet` 与独立组件，不改 webshell 组件与路由；优先复用 `api` 方法而非复制逻辑 |
| R8 | worker（Java）依赖缺失导致生成/连接 503 | 生成抽屉先调 `health`；运维说明 JAR 路径与 `GZ_WORKER_JAR`；镜像构建核对 worker JAR |
| R9 | **gz worker 在容器内发起对目标的请求**：资产 URL 若登记为 `127.0.0.1`/宿主地址，容器内不可达（实测：宿主 8081 靶场须登记为 `host.docker.internal:8081` 才能连上） | 连接失败排查第一步确认"资产 URL 从 artex 容器内可达"；内网目标本为内网 IP 通常可达；测试夹具 URL 一律用 `host.docker.internal` |
| R10 | worker 真实错误被吞、以 `HeadlessException` 等伪装（stdout 被丢弃）；壳模板已知 bug（else 分支缺 `f.equals(data)` → 响应空 → 客户端 NPE）与注入器 `loadClass` 复用旧类（同 JVM 重复注入不生效，须重启目标 JVM） | 错误态透传 worker 原文（`gzWorkerError` 已透传）；测试用已验证的补丁版壳与现成内存马靶标（§9.1），不现场重新注入 |
