"use client";

import * as React from "react";

import { KeyRoundIcon, PlusIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { TaskCredential } from "@/lib/types";

const MASKED = "__masked__";
const POLL_MS = 5000;

function formatTime(raw: string) {
  if (!raw) return "—";
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  return d.toLocaleString();
}

// 凭据页签：列出当前任务的测试账号（密码明文显示，便于用户直接使用），支持用户声明新账号与删除。
// 用户声明时密码可留空：agent 发现该账号未注册后会在目标系统注册并回填密码。
export function CredentialsTab({ taskId }: { taskId: string }) {
  const [list, setList] = React.useState<TaskCredential[]>([]);
  const [loaded, setLoaded] = React.useState(false);
  const [error, setError] = React.useState("");
  const [domain, setDomain] = React.useState("");
  const [username, setUsername] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [note, setNote] = React.useState("");
  const [saving, setSaving] = React.useState(false);
  const [deletingId, setDeletingId] = React.useState<number | null>(null);

  const load = React.useCallback(
    async (showError = false) => {
      try {
        const rows = await api.taskCredentials(taskId);
        setList(rows);
        setError("");
        setLoaded(true);
      } catch (e) {
        if (showError) setError((e as Error).message);
      }
    },
    [taskId],
  );

  React.useEffect(() => {
    setLoaded(false);
    setList([]);
    void load(true);
  }, [load]);

  // 轻量轮询：agent 回填密码 / 新登记凭据后页面自动刷新（后台标签页暂停）。
  React.useEffect(() => {
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const tick = async () => {
      if (typeof document === "undefined" || document.visibilityState === "visible") {
        await load(false);
      }
      if (!disposed) timer = setTimeout(() => void tick(), POLL_MS);
    };
    timer = setTimeout(() => void tick(), POLL_MS);
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [load]);

  async function submit() {
    if (!domain.trim() || !username.trim()) {
      toast.error("请填写目标域/主机与用户名");
      return;
    }
    if (password.trim() === MASKED) {
      toast.error("请输入真实密码，不能提交掩码占位符");
      return;
    }
    setSaving(true);
    try {
      await api.addTaskCredential(taskId, { domain, username, password, note });
      toast.success("凭据已保存");
      setDomain("");
      setUsername("");
      setPassword("");
      setNote("");
      await load(true);
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function remove(id: number) {
    setDeletingId(id);
    try {
      await api.deleteTaskCredential(taskId, id);
      toast.success("凭据已删除");
      await load(true);
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    } finally {
      setDeletingId(null);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {error ? (
        <Alert variant="destructive">
          <AlertDescription>
            加载凭据失败：{error}
            <Button variant="outline" size="sm" className="ml-2" onClick={() => void load(true)}>
              重试
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <KeyRoundIcon className="size-4" />
            任务测试账号{loaded ? ` · ${list.length}` : ""}
          </CardTitle>
          <CardDescription>
            这些凭据只属于当前任务，供 agent 在认证测试时复用：agent
            会优先使用已登记的账号，并在目标系统注册新账号后自动回填密码。密码在库内加密存储，页面按明文展示（仅当前登录用户可见）。来源标注区分「用户录入」与「agent 发现登记」。
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-3 rounded-lg border p-3 sm:grid-cols-2 lg:grid-cols-5">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="cred-domain">目标域 / 主机</Label>
              <Input
                id="cred-domain"
                placeholder="app.example.com"
                value={domain}
                disabled={saving}
                onChange={(e) => setDomain(e.target.value)}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="cred-username">用户名</Label>
              <Input
                id="cred-username"
                placeholder="alice / alice@example.com"
                value={username}
                disabled={saving}
                onChange={(e) => setUsername(e.target.value)}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="cred-password">密码（可留空）</Label>
              <Input
                id="cred-password"
                type="password"
                autoComplete="new-password"
                placeholder="留空 = 由 agent 注册后回填"
                value={password}
                disabled={saving}
                onChange={(e) => setPassword(e.target.value)}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="cred-note">备注（可选）</Label>
              <Input
                id="cred-note"
                placeholder="角色 / 来源"
                value={note}
                disabled={saving}
                onChange={(e) => setNote(e.target.value)}
              />
            </div>
            <div className="flex items-end">
              <Button className="w-full" disabled={saving} onClick={() => void submit()}>
                <PlusIcon data-icon="inline-start" />
                {saving ? "保存中" : "添加凭据"}
              </Button>
            </div>
          </div>
          <p className="text-muted-foreground text-xs">
            同一「目标域 + 用户名」重复提交会原地更新密码与备注；密码留空表示该账号尚待 agent 注册。
          </p>

          {!loaded && !error ? <Skeleton className="h-24 w-full" /> : null}
          {loaded ? (
            list.length === 0 ? (
              <div className="rounded-lg border border-dashed p-6 text-center text-muted-foreground text-sm">
                当前任务暂无测试账号。可在上方添加，或由 agent 在目标系统注册后自动登记。
              </div>
            ) : (
              <div className="overflow-x-auto rounded-lg border">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>目标域 / 主机</TableHead>
                      <TableHead>用户名</TableHead>
                      <TableHead>密码</TableHead>
                      <TableHead>来源</TableHead>
                      <TableHead>备注</TableHead>
                      <TableHead>更新时间</TableHead>
                      <TableHead className="text-right">操作</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {list.map((c) => (
                      <TableRow key={c.id}>
                        <TableCell className="font-mono text-xs">{c.domain}</TableCell>
                        <TableCell className="font-mono text-xs">{c.username}</TableCell>
                        <TableCell>
                          {c.password ? (
                            <span className="font-mono text-xs break-all select-all" title="明文显示">
                              {c.password}
                            </span>
                          ) : (
                            <span className="text-muted-foreground text-xs">待 agent 注册回填</span>
                          )}
                        </TableCell>
                        <TableCell>
                          <Badge
                            variant={c.source === "agent" ? "default" : "secondary"}
                            title={
                              c.source === "agent"
                                ? "来源：agent 在目标系统发现/注册账号后通过 save_task_credential 自动登记"
                                : "来源：用户在创建任务或凭据页签手工录入"
                            }
                          >
                            {c.source === "agent" ? "agent 发现登记" : "用户录入"}
                          </Badge>
                        </TableCell>
                        <TableCell className="max-w-[16rem] truncate text-xs" title={c.note}>
                          {c.note || "—"}
                        </TableCell>
                        <TableCell className="text-muted-foreground text-xs">{formatTime(c.updated_at)}</TableCell>
                        <TableCell className="text-right">
                          <AlertDialog>
                            <AlertDialogTrigger asChild>
                              <Button
                                size="icon-sm"
                                variant="ghost"
                                aria-label={`删除凭据 ${c.domain} ${c.username}`}
                                disabled={deletingId === c.id}
                              >
                                <Trash2Icon />
                              </Button>
                            </AlertDialogTrigger>
                            <AlertDialogContent>
                              <AlertDialogHeader>
                                <AlertDialogTitle>
                                  删除凭据「{c.domain} · {c.username}」？
                                </AlertDialogTitle>
                                <AlertDialogDescription>
                                  删除后 agent 将无法再复用该账号，且不可恢复。
                                </AlertDialogDescription>
                              </AlertDialogHeader>
                              <AlertDialogFooter>
                                <AlertDialogCancel>取消</AlertDialogCancel>
                                <AlertDialogAction variant="destructive" onClick={() => void remove(c.id)}>
                                  确认删除
                                </AlertDialogAction>
                              </AlertDialogFooter>
                            </AlertDialogContent>
                          </AlertDialog>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
