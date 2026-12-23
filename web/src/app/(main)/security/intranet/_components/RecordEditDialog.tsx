"use client";

import * as React from "react";

import { EyeIcon, EyeOffIcon, Loader2Icon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { GodzillaOptions, GodzillaRecordUpdateRequest } from "@/lib/types";

type TaskAssetOption = { id: number; url?: string; domain?: string; ip?: string; port?: number };

type Props = {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  recordId: string;
  taskId: string;
  /** 该记录当前对应的活跃会话；「保存并重连」成功后断开旧会话再切到新会话 */
  activeSessionId?: string;
  options: GodzillaOptions | null;
  onSaved: () => void;
};

type EditForm = {
  assetId: number;
  url: string;
  pass: string;
  secretKey: string;
  payload: string;
  cryption: string;
  encoding: string;
  headers: string;
  connTimeout: string;
  readTimeout: string;
  proxyType: string;
  proxyHost: string;
  proxyPort: string;
  suffix: string;
  c2ProfileName: string;
  c2ProfileYaml: string;
  remark: string;
};

const EMPTY_FORM: EditForm = {
  assetId: 0,
  url: "",
  pass: "",
  secretKey: "",
  payload: "",
  cryption: "",
  encoding: "UTF-8",
  headers: "",
  connTimeout: "",
  readTimeout: "",
  proxyType: "NO_PROXY",
  proxyHost: "",
  proxyPort: "",
  suffix: "",
  c2ProfileName: "",
  c2ProfileYaml: "",
  remark: "",
};

const ENCODINGS = ["UTF-8", "GBK", "GB2312"];
const PROXY_TYPES: Array<{ value: string; label: string }> = [
  { value: "NO_PROXY", label: "不使用代理" },
  { value: "HTTP", label: "HTTP 代理" },
  { value: "SOCKS", label: "SOCKS 代理" },
];

function assetLabelOf(a: TaskAssetOption): string {
  const host = a.url ?? a.domain ?? a.ip ?? `#${a.id}`;
  return a.port && !a.url ? `${host}:${a.port}` : host;
}

/** 资产可被服务端解析为连接地址：有 url，或有 domain/ip。 */
function resolvable(a: TaskAssetOption): boolean {
  return Boolean(a.url ?? a.domain ?? a.ip);
}

/** 编辑连接记录（对齐哥斯拉 shell 编辑）：修改凭据、载荷/加密器、请求头、超时、代理与备注。 */
export function RecordEditDialog({ open, onOpenChange, recordId, taskId, activeSessionId, options, onSaved }: Props) {
  const [form, setForm] = React.useState<EditForm>(EMPTY_FORM);
  const [initialAssetId, setInitialAssetId] = React.useState(0);
  const [initialC2Name, setInitialC2Name] = React.useState("");
  const [assets, setAssets] = React.useState<TaskAssetOption[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const [advanced, setAdvanced] = React.useState(false);
  const [showSecret, setShowSecret] = React.useState(false);
  const [saving, setSaving] = React.useState<"" | "save" | "reconnect">("");

  React.useEffect(() => {
    if (!open || !recordId || !taskId) return;
    let cancelled = false;
    setLoading(true);
    setError("");
    setAdvanced(false);
    setShowSecret(false);
    setForm(EMPTY_FORM);
    Promise.all([
      api.godzillaRecord(recordId, taskId),
      api.taskAssets(taskId, "", 200, 0).catch((e: Error) => {
        // 资产列表仅用于更换目标，加载失败不阻断其它字段编辑。
        toast.error(`加载任务资产失败：${e.message}`);
        return { assets: [] as TaskAssetOption[], total: 0 };
      }),
    ])
      .then(([r, a]) => {
        if (cancelled) return;
        const rec = r.record;
        setInitialAssetId(rec.assetId);
        setInitialC2Name(rec.c2ProfileName ?? "");
        setForm({
          assetId: rec.assetId ?? 0,
          url: rec.url ?? "",
          pass: rec.pass ?? "",
          secretKey: rec.secretKey ?? "",
          payload: rec.payload ?? "",
          cryption: rec.cryption ?? "",
          encoding: rec.encoding || "UTF-8",
          headers: rec.headers ?? "",
          connTimeout: rec.connTimeout > 0 ? String(rec.connTimeout) : "15000",
          readTimeout: rec.readTimeout > 0 ? String(rec.readTimeout) : "30000",
          proxyType: rec.proxyType || "NO_PROXY",
          proxyHost: rec.proxyHost ?? "",
          proxyPort: rec.proxyPort > 0 ? String(rec.proxyPort) : "",
          suffix: rec.suffix ?? "",
          c2ProfileName: rec.c2ProfileName ?? "",
          c2ProfileYaml: rec.c2ProfileYaml ?? "",
          remark: rec.remark ?? "",
        });
        // 已带高级配置的记录直接展开，避免用户误以为没有配置代理/超时。
        setAdvanced(
          Boolean(rec.headers) ||
            rec.proxyType === "HTTP" ||
            rec.proxyType === "SOCKS" ||
            rec.connTimeout > 0 ||
            rec.readTimeout > 0 ||
            Boolean(rec.suffix),
        );
        setAssets(a.assets.filter(resolvable));
      })
      .catch((e: Error) => {
        if (!cancelled) setError(e.message || "加载连接记录失败");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, recordId, taskId]);

  const ensureOption = (list: string[], current: string): string[] => {
    if (!current || list.includes(current)) return list;
    return [current, ...list];
  };

  const payloadOptions = ensureOption(options?.payloads ?? [], form.payload);
  const cryptionOptions = ensureOption(options?.cryptions?.[form.payload] ?? [], form.cryption);
  const c2ProfileOptions = ensureOption(options?.c2Profiles?.[form.payload] ?? [], form.c2ProfileName);
  const isC2 = form.cryption.includes("C2");

  // 切换载荷后原加密器不属于新载荷时，自动回落到新载荷支持的第一个加密器。
  React.useEffect(() => {
    if (!form.payload) return;
    const list = options?.cryptions?.[form.payload] ?? [];
    if (list.length > 0 && !list.includes(form.cryption)) {
      setForm((f) => ({ ...f, cryption: list[0] }));
    }
  }, [form.payload, form.cryption, options]);

  const assetOptions = React.useMemo(() => {
    const list = assets.map((a) => ({ id: a.id, label: assetLabelOf(a) }));
    if (form.assetId > 0 && !list.some((a) => a.id === form.assetId)) {
      list.unshift({ id: form.assetId, label: `当前目标 ${form.url}` });
    }
    return list;
  }, [assets, form.assetId, form.url]);

  const canSave = !loading && !saving && !!form.pass && !!form.secretKey && !!form.payload && !!form.cryption;

  const buildBody = (): GodzillaRecordUpdateRequest => {
    const body: GodzillaRecordUpdateRequest = {
      pass: form.pass,
      secretKey: form.secretKey,
      payload: form.payload,
      cryption: form.cryption,
      encoding: form.encoding,
      headers: form.headers,
      connTimeout: Number(form.connTimeout) || 0,
      readTimeout: Number(form.readTimeout) || 0,
      proxyType: form.proxyType,
      proxyHost: form.proxyHost,
      proxyPort: Number(form.proxyPort) || 0,
      suffix: form.suffix,
      remark: form.remark,
    };
    // 目标资产变更由服务端在任务授权范围内重新解析 URL；仅提交发生变化的资产。
    if (form.assetId > 0 && form.assetId !== initialAssetId) body.assetId = form.assetId;
    if (isC2) {
      body.c2ProfileName = form.c2ProfileName;
      // C2Profile 变更时清空旧 profile 内容，让 worker 按新名称重新解析。
      if (form.c2ProfileName !== initialC2Name) body.c2ProfileYaml = "";
    }
    return body;
  };

  const submit = async (reconnect: boolean) => {
    if (!recordId || !canSave) return;
    setSaving(reconnect ? "reconnect" : "save");
    try {
      await api.godzillaRecordUpdate(recordId, taskId, buildBody());
      toast.success("连接配置已保存");
      if (reconnect) {
        try {
          const r = await api.godzillaRecordConnect(recordId, taskId);
          if (activeSessionId && activeSessionId !== r.sessionId) {
            await api.godzillaSessionClose(activeSessionId, taskId).catch((e: Error) => {
              toast.error(`旧会话断开失败：${e.message}`);
            });
          }
          toast.success(r.connected ? `重连成功：${r.sessionId}` : `会话已重建但未连通目标：${r.sessionId}`);
        } catch (e) {
          toast.error(`重连失败：${(e as Error).message}`);
        }
      }
      onSaved();
      onOpenChange(false);
    } catch (e) {
      toast.error(`保存失败：${(e as Error).message}`);
    } finally {
      setSaving("");
    }
  };

  const num = (patch: Partial<EditForm>) => setForm((f) => ({ ...f, ...patch }));

  return (
    <Dialog open={open} onOpenChange={(v) => !saving && onOpenChange(v)}>
      <DialogContent className="flex max-h-[88vh] w-[92vw] max-w-2xl flex-col overflow-hidden sm:max-w-2xl">
        <DialogHeader className="shrink-0">
          <DialogTitle className="text-base">编辑 Shell</DialogTitle>
          <DialogDescription className="break-all font-mono text-xs">
            {form.url || "修改连接配置后保存；重新连接后按新配置建立会话。"}
          </DialogDescription>
        </DialogHeader>

        <div className="min-h-0 flex-1 overflow-y-auto pr-1">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-10 text-muted-foreground text-sm">
              <Loader2Icon className="size-4 animate-spin" />
              正在加载连接配置…
            </div>
          ) : null}
          {!loading && error ? (
            <div className="rounded-lg border border-destructive/40 bg-destructive/10 p-3 text-destructive text-sm">
              加载失败：{error}
            </div>
          ) : null}
          {!loading && !error ? (
            <div className="grid gap-4 md:grid-cols-2">
              <div className="space-y-2 md:col-span-2">
                <Label>连接地址（URL）</Label>
                <Input value={form.url} readOnly className="font-mono text-xs" />
                <p className="text-muted-foreground text-xs">
                  地址由任务授权资产解析；更换目标资产时由服务端在任务范围内重新解析，不接受手工填写。
                </p>
              </div>
              <div className="space-y-2 md:col-span-2">
                <Label>目标资产</Label>
                <Select
                  value={form.assetId > 0 ? String(form.assetId) : ""}
                  onValueChange={(v) => {
                    const next = Number(v) || 0;
                    if (next > 0) num({ assetId: next });
                  }}
                >
                  <SelectTrigger>
                    <SelectValue placeholder="未绑定资产（选择资产后可重连）" />
                  </SelectTrigger>
                  <SelectContent>
                    {assetOptions.map((a) => (
                      <SelectItem key={a.id} value={String(a.id)}>
                        {a.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-2">
                <Label>连接密码</Label>
                <div className="flex gap-2">
                  <Input
                    type={showSecret ? "text" : "password"}
                    value={form.pass}
                    onChange={(e) => num({ pass: e.target.value })}
                    autoComplete="off"
                  />
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    className="shrink-0"
                    onClick={() => setShowSecret((v) => !v)}
                    aria-label={showSecret ? "隐藏凭据" : "显示凭据"}
                  >
                    {showSecret ? <EyeOffIcon className="size-4" /> : <EyeIcon className="size-4" />}
                  </Button>
                </div>
              </div>
              <div className="space-y-2">
                <Label>连接密钥</Label>
                <Input
                  type={showSecret ? "text" : "password"}
                  value={form.secretKey}
                  onChange={(e) => num({ secretKey: e.target.value })}
                  autoComplete="off"
                />
              </div>
              <div className="space-y-2">
                <Label>载荷类型</Label>
                <Select value={form.payload} onValueChange={(v) => num({ payload: v })}>
                  <SelectTrigger>
                    <SelectValue placeholder="选择 payload" />
                  </SelectTrigger>
                  <SelectContent>
                    {payloadOptions.map((v) => (
                      <SelectItem key={v} value={v}>
                        {v}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-2">
                <Label>加密器</Label>
                <Select value={form.cryption} onValueChange={(v) => num({ cryption: v })}>
                  <SelectTrigger>
                    <SelectValue placeholder="选择 cryption" />
                  </SelectTrigger>
                  <SelectContent>
                    {cryptionOptions.map((v) => (
                      <SelectItem key={v} value={v}>
                        {v}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-2">
                <Label>编码</Label>
                <Select value={form.encoding} onValueChange={(v) => num({ encoding: v })}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {ensureOption(ENCODINGS, form.encoding).map((v) => (
                      <SelectItem key={v} value={v}>
                        {v}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-2">
                <Label>备注</Label>
                <Input
                  value={form.remark}
                  onChange={(e) => num({ remark: e.target.value })}
                  maxLength={500}
                  placeholder="最多 500 字符"
                />
              </div>

              <div className="md:col-span-2">
                <button
                  type="button"
                  className="text-muted-foreground text-xs underline underline-offset-2"
                  onClick={() => setAdvanced((v) => !v)}
                >
                  {advanced ? "收起高级配置" : "展开高级配置（请求头 / 超时 / 代理 / 后缀）"}
                </button>
              </div>

              {advanced ? (
                <>
                  <div className="space-y-2 md:col-span-2">
                    <Label>自定义请求头</Label>
                    <Textarea
                      value={form.headers}
                      onChange={(e) => num({ headers: e.target.value })}
                      placeholder="Name: value（每行一个）"
                      className="min-h-20 font-mono text-xs"
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>连接超时（毫秒）</Label>
                    <Input
                      type="number"
                      min={1000}
                      max={120000}
                      value={form.connTimeout}
                      onChange={(e) => num({ connTimeout: e.target.value })}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>读取超时（毫秒）</Label>
                    <Input
                      type="number"
                      min={1000}
                      max={120000}
                      value={form.readTimeout}
                      onChange={(e) => num({ readTimeout: e.target.value })}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>代理类型</Label>
                    <Select value={form.proxyType || "NO_PROXY"} onValueChange={(v) => num({ proxyType: v })}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {PROXY_TYPES.map((p) => (
                          <SelectItem key={p.value} value={p.value}>
                            {p.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  <div className="space-y-2">
                    <Label>代理主机</Label>
                    <Input
                      value={form.proxyHost}
                      onChange={(e) => num({ proxyHost: e.target.value })}
                      placeholder="127.0.0.1"
                      disabled={form.proxyType === "NO_PROXY"}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>代理端口</Label>
                    <Input
                      type="number"
                      min={1}
                      max={65535}
                      value={form.proxyPort}
                      onChange={(e) => num({ proxyPort: e.target.value })}
                      placeholder="1080"
                      disabled={form.proxyType === "NO_PROXY"}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>URL 后缀</Label>
                    <Input
                      value={form.suffix}
                      onChange={(e) => num({ suffix: e.target.value })}
                      placeholder="jsp / php / aspx"
                    />
                  </div>
                  {isC2 ? (
                    <div className="space-y-2 md:col-span-2">
                      <Label>C2Profile</Label>
                      <Select value={form.c2ProfileName} onValueChange={(v) => num({ c2ProfileName: v })}>
                        <SelectTrigger>
                          <SelectValue placeholder="选择 profile" />
                        </SelectTrigger>
                        <SelectContent>
                          {c2ProfileOptions.map((v) => (
                            <SelectItem key={v} value={v}>
                              {v}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </div>
                  ) : null}
                </>
              ) : null}
            </div>
          ) : null}
        </div>

        <DialogFooter className="shrink-0 gap-2 sm:justify-between">
          <span className="text-muted-foreground text-xs">
            {activeSessionId ? "当前会话活跃：保存后需重连才会应用新配置" : "保存后可在会话列表点击重连"}
          </span>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" disabled={!!saving} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button variant="outline" size="sm" disabled={!canSave} onClick={() => void submit(true)}>
              {saving === "reconnect" ? <Loader2Icon className="mr-1 size-4 animate-spin" /> : null}
              保存并重连
            </Button>
            <Button size="sm" disabled={!canSave} onClick={() => void submit(false)}>
              {saving === "save" ? <Loader2Icon className="mr-1 size-4 animate-spin" /> : null}
              保存
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
