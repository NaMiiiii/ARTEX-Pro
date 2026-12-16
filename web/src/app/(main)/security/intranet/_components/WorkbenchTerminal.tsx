"use client";

// 会话工作台「命令终端」页签：按《ymh-会话通道UI还原示意》原版形态实现。
// 与 webshell 页的 Card 式 ExecPanel 不同：终端黑底回显区 + 底部 $ 输入行，
// 支持超时选择（超时仅中断前端等待，命令可能已在目标上执行，回显标记"可能被截断"）。

import * as React from "react";

import { ChevronDownIcon, Loader2Icon, PlayIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { api } from "@/lib/api";

type Props = {
  sessionId: string;
};

type TermEntry = {
  id: number;
  cmd: string;
  out?: string;
  err?: string;
  ms: number;
  timedOut?: boolean;
};

const TIMEOUT_OPTIONS = [10, 30, 60, 120];

export function WorkbenchTerminal({ sessionId }: Props) {
  const [entries, setEntries] = React.useState<TermEntry[]>([]);
  const [command, setCommand] = React.useState("");
  const [running, setRunning] = React.useState(false);
  const [timeoutSec, setTimeoutSec] = React.useState(30);
  const termRef = React.useRef<HTMLDivElement>(null);
  const inputRef = React.useRef<HTMLInputElement>(null);
  const nextId = React.useRef(0);

  // biome-ignore lint/correctness/useExhaustiveDependencies: entries/running 是滚动时机信号，非数据依赖
  React.useEffect(() => {
    const el = termRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [entries, running]);

  const run = () => {
    const cmd = command.trim();
    if (!cmd || running) return;
    setRunning(true);
    setCommand("");
    const startedAt = Date.now();
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), timeoutSec * 1000);
    api
      .godzillaExec(sessionId, cmd, controller.signal)
      .then((r) => {
        setEntries((prev) => [...prev, { id: nextId.current++, cmd, out: r.output ?? "", ms: Date.now() - startedAt }]);
      })
      .catch((e: Error) => {
        const aborted = controller.signal.aborted;
        setEntries((prev) => [
          ...prev,
          aborted
            ? { id: nextId.current++, cmd, ms: Date.now() - startedAt, timedOut: true }
            : { id: nextId.current++, cmd, ms: Date.now() - startedAt, err: e.message },
        ]);
      })
      .finally(() => {
        window.clearTimeout(timer);
        setRunning(false);
        inputRef.current?.focus();
      });
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border">
      <div
        ref={termRef}
        className="min-h-0 flex-1 overflow-auto bg-[#0a0a0a] p-3 font-mono text-[11.5px] text-neutral-200 leading-[1.65]"
      >
        {entries.length === 0 && !running ? (
          <div className="text-neutral-400">输入命令开始执行（经当前 webshell 通道）。</div>
        ) : null}
        {entries.map((e) => (
          <div key={e.id} className="mb-3 last:mb-0">
            <div className="text-emerald-400">$ {e.cmd}</div>
            {e.err ? <pre className="whitespace-pre-wrap break-all text-red-400">{e.err}</pre> : null}
            {e.out ? <pre className="whitespace-pre-wrap break-all text-neutral-200">{e.out}</pre> : null}
            {!e.err && !e.out ? <div className="text-neutral-400">（无输出）</div> : null}
            <div className={`mt-0.5 text-[10px] ${e.timedOut ? "text-amber-400" : "text-neutral-500"}`}>
              {e.timedOut ? `超时（>${e.ms}ms，可能被截断）` : `${e.ms}ms`}
            </div>
          </div>
        ))}
        {running ? <div className="text-neutral-500">执行中…</div> : null}
      </div>
      <form
        className="flex shrink-0 items-center gap-2 border-t bg-background px-2.5 py-2"
        onSubmit={(ev) => {
          ev.preventDefault();
          run();
        }}
      >
        <span className="pl-0.5 font-mono text-emerald-600 text-xs">$</span>
        <input
          ref={inputRef}
          value={command}
          onChange={(e) => setCommand(e.target.value)}
          placeholder="whoami / ipconfig / ls ..."
          autoComplete="off"
          spellCheck={false}
          disabled={running}
          className="h-8 min-w-0 flex-1 rounded-md border bg-transparent px-2 font-mono text-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-1 focus-visible:ring-ring"
        />
        <div className="relative shrink-0">
          <select
            value={timeoutSec}
            onChange={(e) => setTimeoutSec(Number(e.target.value))}
            className="h-8 appearance-none rounded-md border bg-background py-0 pr-7 pl-2 text-xs"
            aria-label="超时"
            title="超时"
          >
            {TIMEOUT_OPTIONS.map((sec) => (
              <option key={sec} value={sec}>
                {sec}s 超时
              </option>
            ))}
          </select>
          <ChevronDownIcon className="pointer-events-none absolute top-1/2 right-2 size-3 -translate-y-1/2 text-muted-foreground" />
        </div>
        <Button size="sm" type="submit" disabled={!command.trim() || running} className="shrink-0">
          {running ? <Loader2Icon className="mr-1 size-3.5 animate-spin" /> : <PlayIcon className="mr-1 size-3.5" />}
          执行
        </Button>
      </form>
    </div>
  );
}
