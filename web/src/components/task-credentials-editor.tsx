"use client";

import * as React from "react";

import { PlusIcon, Trash2Icon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { TaskCredentialInput } from "@/lib/types";

const MASKED = "__masked__";

// TaskCredentialsEditor 是创建任务表单里的「测试账号」受控录入区：
// 目标域/主机 + 用户名 + 密码（可留空，由 agent 注册后回填）+ 备注。
// 不自带持久化——随创建任务请求一起提交，由后端整体预校验（任一非法整单 400）。
export function TaskCredentialsEditor({
  value,
  onChange,
}: {
  value: TaskCredentialInput[];
  onChange: (v: TaskCredentialInput[]) => void;
}) {
  function update(i: number, patch: Partial<TaskCredentialInput>) {
    onChange(value.map((c, idx) => (idx === i ? { ...c, ...patch } : c)));
  }
  function remove(i: number) {
    onChange(value.filter((_, idx) => idx !== i));
  }
  function add() {
    onChange([...value, { domain: "", username: "", password: "", note: "" }]);
  }
  return (
    <div className="grid gap-2">
      {value.map((c, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 行无稳定 id，按索引受控即可
        <div
          key={i}
          className="grid gap-2 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,0.8fr)_auto]"
        >
          <Input
            aria-label="目标域或主机"
            placeholder="目标域/主机（app.example.com）"
            value={c.domain}
            onChange={(e) => update(i, { domain: e.target.value })}
          />
          <Input
            aria-label="用户名"
            placeholder="用户名"
            value={c.username}
            onChange={(e) => update(i, { username: e.target.value })}
          />
          <Input
            aria-label="密码（可留空）"
            type="password"
            autoComplete="new-password"
            placeholder="密码（留空=待 agent 回填）"
            value={c.password}
            onChange={(e) => update(i, { password: e.target.value })}
          />
          <Input
            aria-label="备注"
            placeholder="备注（可选）"
            value={c.note ?? ""}
            onChange={(e) => update(i, { note: e.target.value })}
          />
          <Button type="button" size="icon-sm" variant="ghost" aria-label="移除该测试账号" onClick={() => remove(i)}>
            <Trash2Icon />
          </Button>
        </div>
      ))}
      <div>
        <Button type="button" size="sm" variant="outline" onClick={add}>
          <PlusIcon data-icon="inline-start" />
          添加测试账号
        </Button>
      </div>
      {value.some((c) => c.password.trim() === MASKED) ? (
        <p className="text-destructive text-xs">不能提交掩码占位符，请填写真实密码或留空。</p>
      ) : null}
    </div>
  );
}
