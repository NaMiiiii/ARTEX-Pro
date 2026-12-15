"use client";

import * as React from "react";

import { BookMarkedIcon, EyeIcon, LockIcon, PencilIcon, PlusIcon, ShieldCheckIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Markdown } from "@/components/markdown";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { SecuritySkill, SecuritySkillDetail, SecuritySkillInput } from "@/lib/types";

// 常用 agent 快捷项（与平台 agents 目录一致）
const AGENT_PRESETS = ["mainagent", "worker", "planner", "auto"] as const;

/**
 * 剥离 SKILL.md 头部的 YAML frontmatter（--- ... ---）。frontmatter 元数据
 * （name/description）已在对话框头部与卡片字段展示，正文渲染时去掉，
 * 否则会被 Markdown 当普通段落渲染成一大段杂乱文本。
 */
function stripFrontmatter(content: string): string {
  const m = /^---\r?\n[\s\S]*?\r?\n---\r?\n?/.exec(content.trimStart());
  return m ? content.trimStart().slice(m[0].length).trimStart() : content;
}

interface SkillFormState {
  name: string;
  displayName: string;
  description: string;
  version: string;
  spec: string;
  authorizedAgents: string[];
  content: string;
  enabled: boolean;
}

const EMPTY_FORM: SkillFormState = {
  name: "",
  displayName: "",
  description: "",
  version: "1.0.0",
  spec: "agentskills.io",
  authorizedAgents: [],
  content: "",
  enabled: true,
};

export default function SkillsPage() {
  const [skills, setSkills] = React.useState<SecuritySkill[]>([]);
  const [editing, setEditing] = React.useState<SecuritySkill | null>(null);
  const [formOpen, setFormOpen] = React.useState(false);
  const [form, setForm] = React.useState<SkillFormState>(EMPTY_FORM);
  const [agentInput, setAgentInput] = React.useState("");
  const [viewing, setViewing] = React.useState<SecuritySkillDetail | null>(null);
  const [deleting, setDeleting] = React.useState<SecuritySkill | null>(null);
  const [saving, setSaving] = React.useState(false);

  const load = React.useCallback(() => {
    api
      .securitySkills()
      .then(setSkills)
      .catch((e: Error) => toast.error(`加载技能列表失败：${e.message}`));
  }, []);

  React.useEffect(() => {
    load();
  }, [load]);

  const openCreate = () => {
    setEditing(null);
    setForm(EMPTY_FORM);
    setAgentInput("");
    setFormOpen(true);
  };

  const openEdit = (s: SecuritySkill) => {
    api
      .securitySkill(s.id)
      .then((d) => {
        setEditing(s);
        setForm({
          name: d.name,
          displayName: d.displayName,
          description: d.description,
          version: d.version,
          spec: d.spec,
          authorizedAgents: d.authorizedAgents ?? [],
          content: d.content,
          enabled: d.enabled,
        });
        setAgentInput("");
        setFormOpen(true);
      })
      .catch((e: Error) => toast.error(`加载技能详情失败：${e.message}`));
  };

  const openView = (s: SecuritySkill) => {
    api
      .securitySkill(s.id)
      .then(setViewing)
      .catch((e: Error) => toast.error(`加载技能内容失败：${e.message}`));
  };

  const addAgent = (key: string) => {
    const v = key.trim();
    if (!v) return;
    setAgentInput("");
    setForm((f) => (f.authorizedAgents.includes(v) ? f : { ...f, authorizedAgents: [...f.authorizedAgents, v] }));
  };

  const save = async () => {
    if (!form.name.trim()) {
      toast.error("技能标识不能为空");
      return;
    }
    setSaving(true);
    try {
      const payload: SecuritySkillInput = {
        name: form.name.trim(),
        displayName: form.displayName.trim() || form.name.trim(),
        description: form.description.trim(),
        version: form.version.trim() || "1.0.0",
        spec: form.spec.trim() || "agentskills.io",
        authorizedAgents: form.authorizedAgents,
        content: form.content,
        enabled: form.enabled,
      };
      if (editing) {
        await api.securitySkillUpdate(editing.id, payload);
        toast.success("技能已更新");
      } else {
        await api.securitySkillCreate(payload);
        toast.success("技能已创建");
      }
      setFormOpen(false);
      load();
    } catch (e) {
      toast.error(`保存失败：${(e as Error).message}`);
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = async (s: SecuritySkill, enabled: boolean) => {
    try {
      await api.securitySkillUpdate(s.id, { enabled });
      toast.success(enabled ? "已启用" : "已停用");
      load();
    } catch (e) {
      toast.error(`操作失败：${(e as Error).message}`);
    }
  };

  const remove = async () => {
    if (!deleting) return;
    try {
      await api.securitySkillDelete(deleting.id);
      toast.success("技能已删除");
      setDeleting(null);
      load();
    } catch (e) {
      toast.error(`删除失败：${(e as Error).message}`);
    }
  };

  return (
    <div data-content-padding="false" className="mx-auto w-full max-w-[1400px] space-y-2 p-3 lg:p-4">
      {/* 页头 */}
      <Card>
        <CardHeader className="flex flex-row items-center justify-between pb-2 pt-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <BookMarkedIcon className="h-4 w-4" />
              Skill 技能库
            </CardTitle>
            <CardDescription className="mt-1 text-xs">
              agentskills.io 规范 · 按 Agent 授权可见 · 仅记录（不关联 MCP、不注册执行器，供授权 Agent 按手册执行）
            </CardDescription>
          </div>
          <Button size="sm" onClick={openCreate}>
            <PlusIcon className="h-4 w-4" />
            新增技能
          </Button>
        </CardHeader>
      </Card>

      {/* 列表 */}
      <div className="grid gap-2 md:grid-cols-2">
        {skills.length === 0 ? (
          <Card className="md:col-span-2">
            <CardContent className="py-10 text-center text-sm text-muted-foreground">
              暂无技能记录，点击右上角「新增技能」创建
            </CardContent>
          </Card>
        ) : (
          skills.map((s) => (
            <Card key={s.id}>
              <CardHeader className="pb-1 pt-3">
                <div className="flex items-start justify-between gap-2">
                  <CardTitle className="flex flex-wrap items-center gap-2 text-sm">
                    <span className="font-mono">{s.name}</span>
                    {s.source === "built-in" ? (
                      <Badge variant="secondary" className="h-5 gap-1 px-1.5 text-[10px]">
                        <ShieldCheckIcon className="h-3 w-3" />
                        内置
                      </Badge>
                    ) : (
                      <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                        自定义
                      </Badge>
                    )}
                    <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                      v{s.version}
                    </Badge>
                    {!s.enabled && (
                      <Badge variant="destructive" className="h-5 px-1.5 text-[10px]">
                        停用
                      </Badge>
                    )}
                  </CardTitle>
                  <div className="flex shrink-0 items-center gap-1">
                    <Button variant="ghost" size="sm" className="h-7 px-2" onClick={() => openView(s)}>
                      <EyeIcon className="h-3.5 w-3.5" />
                    </Button>
                    <Button variant="ghost" size="sm" className="h-7 px-2" onClick={() => openEdit(s)}>
                      <PencilIcon className="h-3.5 w-3.5" />
                    </Button>
                    {s.source === "built-in" ? (
                      <Button variant="ghost" size="sm" className="h-7 px-2" disabled title="内置技能不可删除">
                        <LockIcon className="h-3.5 w-3.5" />
                      </Button>
                    ) : (
                      <Button
                        variant="ghost"
                        size="sm"
                        className="h-7 px-2 text-destructive hover:text-destructive"
                        onClick={() => setDeleting(s)}
                      >
                        <Trash2Icon className="h-3.5 w-3.5" />
                      </Button>
                    )}
                  </div>
                </div>
                <CardDescription className="text-xs">{s.displayName}</CardDescription>
              </CardHeader>
              <CardContent className="space-y-2 pb-3">
                <p className="line-clamp-2 text-xs text-muted-foreground">{s.description}</p>
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[10px] text-muted-foreground">授权 Agent：</span>
                  {(s.authorizedAgents ?? []).length === 0 ? (
                    <span className="text-[10px] text-muted-foreground/60">未授权（不可见）</span>
                  ) : (
                    (s.authorizedAgents ?? []).map((a) => (
                      <Badge key={a} variant="outline" className="h-5 px-1.5 font-mono text-[10px]">
                        {a}
                      </Badge>
                    ))
                  )}
                </div>
                <div className="flex items-center justify-between">
                  <span className="text-[10px] text-muted-foreground">
                    {s.spec} · {s.contentLength} 字节 · 更新于 {s.updatedAt}
                  </span>
                  <div className="flex items-center gap-1.5">
                    <Label className="text-[10px] text-muted-foreground">启用</Label>
                    <Switch
                      checked={s.enabled}
                      onCheckedChange={(v) => toggleEnabled(s, v)}
                      aria-label={`启用 ${s.name}`}
                    />
                  </div>
                </div>
              </CardContent>
            </Card>
          ))
        )}
      </div>

      {/* 新建/编辑对话框 */}
      <Dialog open={formOpen} onOpenChange={setFormOpen}>
        <DialogContent className="flex h-[82vh] w-[68vw] max-w-[960px] sm:max-w-[960px] flex-col overflow-hidden">
          <DialogHeader className="shrink-0">
            <DialogTitle>{editing ? "编辑技能" : "新增技能"}</DialogTitle>
            <DialogDescription className="text-xs">
              {editing?.source === "built-in"
                ? "内置技能：修改 SKILL.md 内容后自动转为自定义技能（不再随代码同步）；展示名 / 描述 / 授权 / 启用可直接修改"
                : "agentskills.io 规范：frontmatter 含 name 与 description 的 markdown 正文"}
            </DialogDescription>
          </DialogHeader>
          <div className="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto pr-1">
            <div className="grid grid-cols-2 gap-3">
              <div className="grid gap-1.5">
                <Label className="text-xs">
                  技能标识 <span className="text-destructive">*</span>
                </Label>
                <Input
                  className="h-8 text-xs"
                  value={form.name}
                  disabled={!!editing}
                  placeholder="小写字母数字连字符，如 my-skill"
                  onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                />
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs">展示名</Label>
                <Input
                  className="h-8 text-xs"
                  value={form.displayName}
                  placeholder="默认同技能标识"
                  onChange={(e) => setForm((f) => ({ ...f, displayName: e.target.value }))}
                />
              </div>
            </div>
            <div className="grid gap-1.5">
              <Label className="text-xs">描述</Label>
              <Textarea
                className="min-h-[60px] text-xs"
                value={form.description}
                placeholder="技能用途说明（Agent 据此判断何时使用）"
                onChange={(e) => setForm((f) => ({ ...f, description: e.target.value }))}
              />
            </div>
            <div className="grid grid-cols-3 gap-3">
              <div className="grid gap-1.5">
                <Label className="text-xs">版本</Label>
                <Input
                  className="h-8 text-xs"
                  value={form.version}
                  onChange={(e) => setForm((f) => ({ ...f, version: e.target.value }))}
                />
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs">规范</Label>
                <Input
                  className="h-8 text-xs"
                  value={form.spec}
                  onChange={(e) => setForm((f) => ({ ...f, spec: e.target.value }))}
                />
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs">启用</Label>
                <div className="flex h-8 items-center">
                  <Switch
                    checked={form.enabled}
                    onCheckedChange={(v) => setForm((f) => ({ ...f, enabled: v }))}
                    aria-label="启用技能"
                  />
                </div>
              </div>
            </div>
            <div className="grid gap-1.5">
              <Label className="text-xs">按 Agent 授权可见</Label>
              <div className="flex flex-wrap items-center gap-1.5">
                {(form.authorizedAgents ?? []).map((a) => (
                  <Badge key={a} variant="outline" className="h-6 gap-1 font-mono text-xs">
                    {a}
                    <button
                      type="button"
                      className="text-muted-foreground hover:text-destructive"
                      onClick={() =>
                        setForm((f) => ({
                          ...f,
                          authorizedAgents: f.authorizedAgents.filter((x) => x !== a),
                        }))
                      }
                    >
                      ×
                    </button>
                  </Badge>
                ))}
                <Input
                  className="h-7 w-40 text-xs"
                  value={agentInput}
                  placeholder="输入 agent key 回车"
                  onChange={(e) => setAgentInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      addAgent(agentInput);
                    }
                  }}
                />
              </div>
              <div className="flex flex-wrap gap-1.5">
                {AGENT_PRESETS.filter((a) => !form.authorizedAgents.includes(a)).map((a) => (
                  <Button
                    key={a}
                    variant="outline"
                    size="sm"
                    className="h-6 px-2 text-[10px]"
                    onClick={() => addAgent(a)}
                  >
                    + {a}
                  </Button>
                ))}
              </div>
            </div>
            <div className="grid gap-1.5">
              <Label className="text-xs">
                技能内容（SKILL.md）
                {editing?.source === "built-in" && (
                  <span className="text-muted-foreground">（修改后转为自定义技能，不再随代码同步）</span>
                )}
              </Label>
              <Textarea
                className="min-h-[45vh] font-mono text-xs leading-relaxed"
                value={form.content}
                placeholder={"---\nname: my-skill\ndescription: |\n  技能描述\n---\n\n# 技能标题\n\n## 使用说明\n..."}
                onChange={(e) => setForm((f) => ({ ...f, content: e.target.value }))}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" size="sm" onClick={() => setFormOpen(false)}>
              取消
            </Button>
            <Button size="sm" onClick={save} disabled={saving}>
              {saving ? "保存中…" : "保存"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 查看对话框 */}
      <Dialog open={!!viewing} onOpenChange={(v) => !v && setViewing(null)}>
        <DialogContent className="flex h-[82vh] w-[68vw] max-w-[960px] sm:max-w-[960px] flex-col overflow-hidden">
          <DialogHeader className="shrink-0">
            <DialogTitle className="flex flex-wrap items-center gap-2 text-lg">
              <span className="font-mono">{viewing?.name}</span>
              {viewing?.source === "built-in" && (
                <Badge variant="secondary" className="text-xs">
                  内置
                </Badge>
              )}
              <Badge variant="outline" className="text-xs">
                v{viewing?.version}
              </Badge>
              <span className="text-sm font-normal text-muted-foreground">
                授权：{(viewing?.authorizedAgents ?? []).join(", ") || "未授权"}
              </span>
            </DialogTitle>
            <DialogDescription className="text-sm">{viewing?.description}</DialogDescription>
          </DialogHeader>
          <div className="min-h-0 flex-1 overflow-y-auto rounded-md border p-8 [overflow-wrap:break-word]">
            <div className="mx-auto min-w-0 max-w-4xl text-base leading-relaxed">
              <Markdown text={stripFrontmatter(viewing?.content ?? "")} />
            </div>
          </div>
        </DialogContent>
      </Dialog>

      {/* 删除确认 */}
      <AlertDialog open={!!deleting} onOpenChange={(v) => !v && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除技能</AlertDialogTitle>
            <AlertDialogDescription>
              确定删除技能「{deleting?.displayName || deleting?.name}」？该操作不可恢复。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction onClick={remove}>删除</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
