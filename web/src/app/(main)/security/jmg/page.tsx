"use client";

import * as React from "react";

import { CheckCircle2Icon, ClipboardIcon, DownloadIcon, Loader2Icon, ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { api } from "@/lib/api";
import type { JmgGenerateResult, JmgOptions } from "@/lib/types";

const TOOL_TYPES = ["Godzilla", "Behinder", "AntSword", "Suo5", "NeoreGeorg", "Custom"];
const FORMATS = ["CLASS", "BCEL", "JSP", "JAR", "JAR_AGENT", "JS", "BASE64", "BIGINTEGER"];
const GADGETS = ["JDK_AbstractTranslet", "XALAN_AbstractTranslet", "FastjsonGroovy", "SnakeYaml", "NONE"];
const EXPRS = ["EL", "SpEL", "OGNL", "FreeMarker", "Velocity", "ScriptEngineManager(JS)"];

export default function JmgPage() {
  const [options, setOptions] = React.useState<JmgOptions | null>(null);
  const [taskId, setTaskId] = React.useState("");
  const [worker, setWorker] = React.useState<"ok" | "unavailable">("unavailable");

  const [toolType, setToolType] = React.useState("Godzilla");
  const [serverType, setServerType] = React.useState("Tomcat");
  const [shellType, setShellType] = React.useState("Filter");
  const [outputFormat, setOutputFormat] = React.useState("BASE64");
  const [pass, setPass] = React.useState("");
  const [key, setKey] = React.useState("");
  const [headerName, setHeaderName] = React.useState("");
  const [headerValue, setHeaderValue] = React.useState("");
  const [urlPattern, setUrlPattern] = React.useState("/shell");
  const [shellClassName, setShellClassName] = React.useState("");
  const [injectorClassName, setInjectorClassName] = React.useState("");
  const [gadgetType, setGadgetType] = React.useState("JDK_AbstractTranslet");
  const [exprEncoder, setExprEncoder] = React.useState("");
  const [bypassModule, setBypassModule] = React.useState(false);
  const [customClassBase64, setCustomClassBase64] = React.useState("");

  const [showSecrets, setShowSecrets] = React.useState(false);
  const [generating, setGenerating] = React.useState(false);
  const [result, setResult] = React.useState<JmgGenerateResult | null>(null);

  React.useEffect(() => {
    api
      .tasks()
      .then((r) => setTaskId(r.active))
      .catch((e) => toast.error(`加载任务上下文失败：${(e as Error).message}`));
    api
      .jmgOptions()
      .then(setOptions)
      .catch((e) => toast.error(`加载选项失败：${(e as Error).message}`));
    api
      .jmgHealth()
      .then((r) => setWorker(r.worker))
      .catch(() => setWorker("unavailable"));
  }, []);

  // 联动矩阵：来自后端 options.matrix（单一来源），非法组合直接禁用
  const allowedShells = options?.matrix?.[serverType] ?? [];
  React.useEffect(() => {
    if (allowedShells.length && !allowedShells.includes(shellType)) {
      setShellType(allowedShells[0]);
    }
  }, [allowedShells, shellType]);
  React.useEffect(() => {
    if (serverType === "SpringFrameworkWebFlux" && toolType !== "Godzilla") setToolType("Godzilla");
  }, [serverType, toolType]);
  React.useEffect(() => {
    if (outputFormat === "JAR_AGENT" && serverType !== "Tomcat" && serverType !== "SpringMVC") {
      setOutputFormat("BASE64");
    }
  }, [outputFormat, serverType]);

  const fileNames = React.useMemo(() => {
    const f = result?.format ?? "";
    let ext = "txt";
    if (f === "CLASS") ext = "class";
    else if (f.startsWith("JAR")) ext = "jar";
    else if (f === "JSP") ext = "jsp";
    return `jmg-payload.${ext}`;
  }, [result]);

  let generateHint = "";
  if (!taskId) generateHint = "请先激活任务";
  else if (toolType === "Custom" && !customClassBase64) generateHint = "请上传 class 文件";
  const canGenerate = !!taskId && !generating && (toolType !== "Custom" || !!customClassBase64);

  const generate = () => {
    if (!canGenerate) return;
    setGenerating(true);
    setResult(null);
    api
      .jmgGenerate({
        taskId,
        toolType,
        serverType,
        shellType,
        outputFormat,
        pass,
        key,
        headerName,
        headerValue,
        urlPattern,
        shellClassName,
        injectorClassName,
        gadgetType: gadgetType || undefined,
        exprEncoder: exprEncoder || undefined,
        enableBypassJDKModule: bypassModule,
        customClassBase64: toolType === "Custom" ? customClassBase64 : undefined,
      })
      .then((r) => {
        setResult(r);
        toast.success("载荷生成成功");
      })
      .catch((e) => toast.error(`生成失败：${(e as Error).message}`))
      .finally(() => setGenerating(false));
  };

  const copyPayload = () => {
    if (!result?.text) return;
    navigator.clipboard
      .writeText(result.text)
      .then(() => toast.success("已复制"))
      .catch(() => toast.error("复制失败"));
  };

  const download = () => {
    if (!result?.artifactId) return;
    api
      .jmgDownload(result.artifactId, taskId, fileNames)
      .catch((e) => toast.error(`下载失败：${(e as Error).message}`));
  };

  const onCustomFile = (file?: File) => {
    if (!file) return;
    if (file.size > 2 * 1024 * 1024) {
      toast.error("class 文件不得超过 2MB");
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      const raw = String(reader.result ?? "");
      setCustomClassBase64(raw.includes(",") ? raw.substring(raw.indexOf(",") + 1) : raw);
    };
    reader.readAsDataURL(file);
  };

  return (
    <div data-content-padding="false" className="mx-auto w-full max-w-[1600px] space-y-2 p-3 lg:p-4 [&_label]:text-xs [&_input]:h-8 [&_input]:text-xs [&_button]:h-8 [&_button]:text-xs">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="font-semibold text-lg">Jmg 管理</h1>
          <p className="text-muted-foreground text-xs">Java 内存马载荷生成 · 产物归属于当前激活任务 · 仅生成不投递</p>
        </div>
        <div className="flex items-center gap-2">
          <span className="text-muted-foreground text-xs">worker</span>
          <span
            className={`inline-flex items-center gap-1 rounded-full px-2 py-1 text-xs ${worker === "ok" ? "bg-emerald-500/15 text-emerald-600" : "bg-muted text-muted-foreground"}`}
          >
            {worker === "ok" ? <CheckCircle2Icon className="size-3" /> : null}
            {worker === "ok" ? "在线" : "离线"}
          </span>
        </div>
      </div>

      <div className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 px-2 py-1.5 text-amber-700 text-xs dark:text-amber-400">
        <ShieldAlertIcon className="mt-0.5 size-4 shrink-0" />
        <span>
          产物仅用于当前已授权任务；服务端不连接目标、不提供一键注入。密码、密钥与请求头值不会被浏览器持久化，也不会写入服务端日志。
        </span>
      </div>

      {!taskId ? (
        <div className="rounded-lg border border-sky-500/30 bg-sky-500/10 p-3 text-sky-700 text-sm dark:text-sky-400">
          尚未激活任务：请先在「任务」页面激活一个任务。生成产物归属于该任务，未激活时无法生成。
        </div>
      ) : null}

      <div className="grid items-start gap-2 lg:grid-cols-2">
        <Card>
          <CardHeader className="pb-1 pt-2">
            <CardTitle className="text-sm">基础选择</CardTitle>
          </CardHeader>
          <CardContent className="grid grid-cols-1 gap-x-3 gap-y-2 px-4 pb-2 pt-0 sm:grid-cols-2">
            <div className="space-y-1">
              <Label>工具类型</Label>
              <Select value={toolType} onValueChange={setToolType}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {TOOL_TYPES.map((v) => (
                    <SelectItem key={v} value={v}>
                      {v}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1">
              <Label>中间件 / 框架</Label>
              <Select value={serverType} onValueChange={setServerType}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {(options?.serverTypes ?? []).map((v) => (
                    <SelectItem key={v} value={v}>
                      {v}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1">
              <Label>组件类型</Label>
              <Select value={shellType} onValueChange={setShellType}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {(allowedShells.length ? allowedShells : (options?.shellTypes ?? [])).map((v) => (
                    <SelectItem key={v} value={v}>
                      {v}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1">
              <Label>输出格式</Label>
              <Select value={outputFormat} onValueChange={setOutputFormat}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {FORMATS.map((v) => (
                    <SelectItem
                      key={v}
                      value={v}
                      disabled={v === "JAR_AGENT" && serverType !== "Tomcat" && serverType !== "SpringMVC"}
                    >
                      {v}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="pb-1 pt-2">
            <CardTitle className="text-sm">连接参数</CardTitle>
          </CardHeader>
          <CardContent className="grid grid-cols-2 gap-x-3 gap-y-2 px-4 pb-2 pt-0 sm:grid-cols-4">
            <div className="space-y-1">
              <Label htmlFor="pass">密码</Label>
              <Input
                id="pass"
                value={pass}
                onChange={(e) => setPass(e.target.value)}
                placeholder="留空随机生成"
              />
            </div>
            <div className="space-y-1">
              <Label htmlFor="key">密钥</Label>
              <Input
                id="key"
                value={key}
                onChange={(e) => setKey(e.target.value)}
                placeholder="留空随机生成"
              />
            </div>
            <div className="space-y-1">
              <Label htmlFor="hn">请求头名</Label>
              <Input
                id="hn"
                value={headerName}
                onChange={(e) => setHeaderName(e.target.value)}
                placeholder="留空随机生成"
              />
            </div>
            <div className="space-y-1">
              <Label htmlFor="hv">请求头值</Label>
              <Input
                id="hv"
                value={headerValue}
                onChange={(e) => setHeaderValue(e.target.value)}
                placeholder="留空随机生成"
              />
            </div>
            <div className="space-y-1.5 sm:col-span-2">
              <Label htmlFor="urlp">请求路径</Label>
              <Input id="urlp" value={urlPattern} onChange={(e) => setUrlPattern(e.target.value)} placeholder="/shell（Filter / WFHandlerMethod）" />
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="pb-1 pt-2">
            <CardTitle className="text-sm">高级选项</CardTitle>
          </CardHeader>
          <CardContent className="grid grid-cols-1 gap-x-3 gap-y-2 px-4 pb-2 pt-0 sm:grid-cols-2">
            <div className="space-y-1">
              <Label htmlFor="scn">内存马类名</Label>
              <Input
                id="scn"
                value={shellClassName}
                onChange={(e) => setShellClassName(e.target.value)}
                placeholder="留空使用固定类名"
              />
            </div>
            <div className="space-y-1">
              <Label htmlFor="icn">注入器类名</Label>
              <Input
                id="icn"
                value={injectorClassName}
                onChange={(e) => setInjectorClassName(e.target.value)}
                placeholder="留空使用固定类名"
              />
            </div>
            <div className="space-y-1">
              <Label>漏洞封装（gadget）</Label>
              <Select value={gadgetType} onValueChange={setGadgetType}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {GADGETS.map((v) => (
                    <SelectItem key={v} value={v}>
                      {v}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1">
              <Label>表达式封装</Label>
              <Select value={exprEncoder} onValueChange={setExprEncoder}>
                <SelectTrigger>
                  <SelectValue placeholder="不启用（启用后代替输出格式）" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="">不启用</SelectItem>
                  {EXPRS.map((v) => (
                    <SelectItem key={v} value={v}>
                      {v}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {toolType === "Custom" ? (
              <div className="space-y-1.5 sm:col-span-2">
                <Label htmlFor="custom-class">Custom class 文件（限制 2MB，校验 class 魔数，不执行上传文件）</Label>
                <Input type="file" accept=".class" onChange={(e) => onCustomFile(e.target.files?.[0])} />
                {customClassBase64 ? (
                  <p className="text-muted-foreground text-xs">
                    已载入 class 文件（{customClassBase64.length} 字符 Base64）
                  </p>
                ) : null}
              </div>
            ) : null}
            <div className="flex items-center gap-2 sm:col-span-2">
              <Switch id="bypass" checked={bypassModule} onCheckedChange={setBypassModule} />
              <Label htmlFor="bypass">注入绕过高版本 JDK Module 访问限制</Label>
            </div>
          </CardContent>
        </Card>

      </div>

      <div className="flex flex-wrap items-center justify-end gap-3">
        <span className="text-muted-foreground text-xs">{generateHint}</span>
        <Button onClick={generate} disabled={!canGenerate}>
          {generating ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : null}
          生成载荷
        </Button>
      </div>

      {result ? (
        <Card>
          <CardHeader className="pb-1 pt-2">
            <CardTitle className="text-sm">生成结果</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="grid grid-cols-1 gap-3 rounded-lg bg-muted/40 p-3 text-xs sm:grid-cols-2">
              <div>
                <span className="text-muted-foreground">加密器：</span>
                {result.connectionInfo?.encryptor ?? "-"}
              </div>
              <div>
                <span className="text-muted-foreground">路径：</span>
                {result.connectionInfo?.urlPattern ?? "-"}
              </div>
              <div>
                <span className="text-muted-foreground">密码：</span>
                {showSecrets ? (result.connectionInfo?.pass ?? "-") : "••••••"}
              </div>
              <div>
                <span className="text-muted-foreground">密钥：</span>
                {showSecrets ? (result.connectionInfo?.key ?? "-") : "••••••"}
              </div>
              <div className="sm:col-span-2">
                <span className="text-muted-foreground">请求头：</span>
                {result.connectionInfo?.headerName ?? "-"}:{" "}
                {showSecrets ? (result.connectionInfo?.headerValue ?? "-") : "••••••"}
              </div>
              <Button
                variant="ghost"
                size="sm"
                className="w-fit sm:col-span-2"
                onClick={() => setShowSecrets((s) => !s)}
              >
                {showSecrets ? "隐藏凭据" : "显示凭据"}
              </Button>
            </div>
            {result.debug ? (
              <div className="text-muted-foreground text-xs">
                内存马 {result.debug.shellClassName}（{result.debug.shellBytesLength} B） · 注入器{" "}
                {result.debug.injectorClassName}（{result.debug.injectorBytesLength} B）
              </div>
            ) : null}
            {result.text ? (
              <div>
                <div className="mb-2 flex items-center justify-between">
                  <Label>载荷内容（{result.format}）</Label>
                  <div className="flex gap-2">
                    <Button variant="outline" size="sm" onClick={copyPayload}>
                      <ClipboardIcon className="mr-1 size-3" />
                      复制
                    </Button>
                    {result.artifactId ? (
                      <Button variant="outline" size="sm" onClick={download}>
                        <DownloadIcon className="mr-1 size-3" />
                        下载
                      </Button>
                    ) : null}
                  </div>
                </div>
                <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/40 p-3 text-xs">
                  {result.text}
                </pre>
              </div>
            ) : null}
            {result.base64 && !result.text ? (
              <div className="flex items-center justify-between">
                <span className="text-muted-foreground text-sm">二进制产物（{result.format}）</span>
                {result.artifactId ? (
                  <Button onClick={download}>
                    <DownloadIcon className="mr-2 size-4" />
                    下载文件
                  </Button>
                ) : null}
              </div>
            ) : null}
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}
