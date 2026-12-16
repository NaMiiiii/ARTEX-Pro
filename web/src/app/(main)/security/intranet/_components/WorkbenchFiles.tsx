"use client";

// 会话工作台「文件管理」页签：按《ymh-会话通道UI还原示意》原版形态实现——
// 路径栏 + 列目录 / 名称·大小列表（点目录进入、点文件读入编辑器）/ 文件路径栏 + 读取·写入 / 编辑器。
// 在原版结构上保留既有能力：下载、删除、上传（大文件自动分块）、新建目录/文件。

import * as React from "react";

import {
  ArrowUpIcon,
  DownloadIcon,
  FileIcon,
  FilePlusIcon,
  FolderIcon,
  FolderPlusIcon,
  Loader2Icon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { GodzillaFileEntry } from "@/lib/types";

type Props = {
  sessionId: string;
  taskId: string;
};

/** 编辑器读取上限：超过 5MB 的文件拒绝进编辑器（提示改用下载） */
const _EDITOR_MAX_BYTES = 5 * 1024 * 1024;
/** 大文件分块上传块大小：512KB（base64 后约 683KB，低于 Go 端 4MB 请求上限） */
const UPLOAD_CHUNK_BYTES = 512 * 1024;
/** ≤2MB 的文件走单请求整写，避免无谓的分块往返 */
const SMALL_FILE_BYTES = 2 * 1024 * 1024;

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(2)} MB`;
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

function parentOf(path: string): string {
  const normalized = path.replace(/[\\/]+$/, "");
  if (/^[A-Za-z]:$/.test(normalized)) return `${normalized}/`;
  const idx = Math.max(normalized.lastIndexOf("/"), normalized.lastIndexOf("\\"));
  if (idx <= 0) return "/";
  const parent = normalized.slice(0, idx);
  if (/^[A-Za-z]:$/.test(parent)) return `${parent}/`;
  return parent;
}

function joinPath(dir: string, name: string): string {
  return `${dir.replace(/[\\/]+$/, "")}/${name}`;
}

/** worker 在根路径拼接子项会产生 "//"、"///" 叠加斜杠并逐级累积，展示与导航前统一折叠（保留盘符与 UNC 语义） */
function tidyPath(p: string): string {
  if (/^[A-Za-z]:[\\/]/.test(p)) return p.replace(/([\\/])\1+/g, "$1");
  // 仅折叠三连及以上斜杠；两连斜杠开头保留（UNC 共享路径语义）
  return p.replace(/\/{3,}/g, "/");
}

function bytesToBase64(bytes: Uint8Array): string {
  let bin = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

async function localFileToBase64(file: File, start: number, end: number): Promise<string> {
  const raw = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const result = String(reader.result ?? "");
      resolve(result.includes(",") ? result.substring(result.indexOf(",") + 1) : result);
    };
    reader.onerror = () => reject(new Error("读取本地文件失败"));
    reader.readAsDataURL(file.slice(start, end));
  });
  return raw;
}

type FileMeta = { binary: boolean } | null;

export function WorkbenchFiles({ sessionId, taskId }: Props) {
  const [dirPath, setDirPath] = React.useState("/");
  const [entries, setEntries] = React.useState<GodzillaFileEntry[] | null>(null);
  const [listing, setListing] = React.useState(false);
  const [filePath, setFilePath] = React.useState("");
  const [fileContent, setFileContent] = React.useState("");
  const [fileMeta, setFileMeta] = React.useState<FileMeta>(null);
  const [fileBusy, setFileBusy] = React.useState(false);
  const [writing, setWriting] = React.useState(false);
  const [uploading, setUploading] = React.useState<{ name: string; done: number; total: number } | null>(null);
  const uploadRef = React.useRef<HTMLInputElement>(null);

  const listDir = React.useCallback(
    (target: string) => {
      const t = target.trim();
      if (!t || listing) return;
      setListing(true);
      api
        .godzillaFiles(sessionId, t, taskId)
        .then((r) => {
          setEntries(r.files ?? []);
          setDirPath(t);
        })
        .catch((e: Error) => toast.error(`列目录失败：${e.message}`))
        .finally(() => setListing(false));
    },
    [sessionId, taskId, listing],
  );

  // listDir 依赖 listing 状态，直接放进 effect 依赖会随加载状态翻转反复触发；
  // 用 ref 持有最新回调，effect 只在会话切换时执行一次。
  const listDirRef = React.useRef(listDir);
  listDirRef.current = listDir;
  React.useEffect(() => {
    setEntries(null);
    setDirPath("/");
    setFilePath("");
    setFileContent("");
    setFileMeta(null);
    listDirRef.current("/");
  }, [sessionId]);

  const readFile = (target: string) => {
    const t = target.trim();
    if (!t || fileBusy || writing) return;
    setFileBusy(true);
    api
      .godzillaFileFetchBytes(sessionId, t, taskId)
      .then((bytes) => {
        setFilePath(t);
        try {
          setFileContent(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
          setFileMeta({ binary: false });
        } catch {
          // 非 UTF-8 文本（二进制）：编辑器置空并提示，直接写入会覆盖原文件
          setFileContent("");
          setFileMeta({ binary: true });
        }
      })
      .catch((e: Error) => toast.error(`读取失败：${e.message}`))
      .finally(() => setFileBusy(false));
  };

  const writeFile = () => {
    const t = filePath.trim();
    if (!t || writing || fileBusy) return;
    setWriting(true);
    const bytes = new TextEncoder().encode(fileContent);
    api
      .godzillaFileWrite(sessionId, t, bytesToBase64(bytes))
      .then((r) => {
        if (r.written) {
          toast.success(`已写入 ${bytes.length} 字节 → ${t}`);
          setFileMeta({ binary: false });
          listDir(dirPath);
        } else {
          toast.error("写入失败");
        }
      })
      .catch((e: Error) => toast.error(`写入失败：${e.message}`))
      .finally(() => setWriting(false));
  };

  const doUpload = async (file: File) => {
    if (!file || uploading) return;
    const target = joinPath(dirPath, file.name);
    try {
      if (file.size <= SMALL_FILE_BYTES) {
        const contentBase64 = await localFileToBase64(file, 0, file.size);
        const r = await api.godzillaFileWrite(sessionId, target, contentBase64);
        if (!r.written) throw new Error("目标端拒绝写入");
      } else {
        setUploading({ name: file.name, done: 0, total: file.size });
        for (let offset = 0; offset < file.size; ) {
          const end = Math.min(offset + UPLOAD_CHUNK_BYTES, file.size);
          const contentBase64 = await localFileToBase64(file, offset, end);
          const r = await api.godzillaFileChunkUpload(sessionId, target, offset, contentBase64);
          if (!r.ok) throw new Error(r.message ? `目标端返回错误：${r.message}` : "目标端拒绝分块写入");
          offset = end;
          setUploading({ name: file.name, done: offset, total: file.size });
        }
      }
      toast.success(`已上传 ${file.name}`);
      listDir(dirPath);
    } catch (e) {
      toast.error(`上传失败：${e instanceof Error ? e.message : String(e)}`);
    } finally {
      setUploading(null);
      if (uploadRef.current) uploadRef.current.value = "";
    }
  };

  const doCreate = (kind: "dir" | "file") => {
    const name = window.prompt(kind === "dir" ? "新建目录名称" : "新建文件名称");
    const trimmed = name?.trim();
    if (!trimmed) return;
    const target = joinPath(dirPath, trimmed);
    const req = kind === "dir" ? api.godzillaFileMkdir(sessionId, target) : api.godzillaFileCreate(sessionId, target);
    req
      .then((r) => {
        if (r.created) {
          toast.success(kind === "dir" ? "目录已创建" : "文件已创建");
          listDir(dirPath);
        } else {
          toast.error("创建失败");
        }
      })
      .catch((e: Error) => toast.error(`创建失败：${e.message}`));
  };

  const doDownload = (entry: GodzillaFileEntry) => {
    toast.info(`开始下载 ${entry.name}（${formatSize(entry.size)}）`);
    api
      .godzillaFileDownload(sessionId, entry.path, entry.name, taskId)
      .then(() => toast.success(`${entry.name} 下载完成`))
      .catch((e: Error) => toast.error(`下载失败：${e.message}`));
  };

  const doDelete = (entry: GodzillaFileEntry) => {
    if (!window.confirm(`确认删除 ${entry.path}？此操作不可撤销。`)) return;
    api
      .godzillaFileDelete(sessionId, entry.path, taskId)
      .then((r) => {
        if (r.deleted) {
          toast.success("已删除");
          listDir(dirPath);
        } else {
          toast.error("删除失败");
        }
      })
      .catch((e: Error) => toast.error(`删除失败：${e.message}`));
  };

  const hints: string[] = [];
  if (fileMeta?.binary) hints.push("二进制文件：无法按文本展示时编辑器为空；直接写入会覆盖原文件，谨慎操作。");

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border">
      {/* fm-top：路径栏 + 目录列表 */}
      <div className="flex min-h-0 flex-1 flex-col border-b">
        <form
          className="flex shrink-0 items-center gap-2 p-2"
          onSubmit={(ev) => {
            ev.preventDefault();
            listDir(dirPath);
          }}
        >
          <Button
            type="button"
            variant="outline"
            size="icon"
            className="size-8 shrink-0"
            onClick={() => listDir(parentOf(dirPath))}
            aria-label="返回上级"
            disabled={listing}
          >
            <ArrowUpIcon className="size-4" />
          </Button>
          <Input
            value={dirPath}
            onChange={(e) => setDirPath(e.target.value)}
            placeholder="路径，如 C:\inetpub\wwwroot 或 /var/www/html"
            autoComplete="off"
            spellCheck={false}
            className="h-8 min-w-0 flex-1 font-mono text-xs"
          />
          <Button type="submit" size="sm" variant="outline" disabled={listing || !dirPath.trim()} className="shrink-0">
            {listing ? <Loader2Icon className="mr-1 size-3.5 animate-spin" /> : null}
            列目录
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="shrink-0"
            disabled={uploading !== null || listing}
            onClick={() => uploadRef.current?.click()}
          >
            {uploading ? (
              <Loader2Icon className="mr-1 size-3.5 animate-spin" />
            ) : (
              <UploadIcon className="mr-1 size-3.5" />
            )}
            上传
          </Button>
          <input
            ref={uploadRef}
            type="file"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) void doUpload(f);
            }}
          />
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-8 shrink-0"
            onClick={() => doCreate("dir")}
            aria-label="新建目录"
            title="新建目录"
          >
            <FolderPlusIcon className="size-4" />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-8 shrink-0"
            onClick={() => doCreate("file")}
            aria-label="新建文件"
            title="新建文件"
          >
            <FilePlusIcon className="size-4" />
          </Button>
        </form>
        {uploading ? (
          <p className="px-2 pb-1 text-muted-foreground text-xs">
            上传中 {uploading.name} · {formatSize(uploading.done)} / {formatSize(uploading.total)}
          </p>
        ) : null}
        <div className="min-h-0 flex-1 overflow-auto">
          {entries === null ? (
            <div className="p-8 text-center text-muted-foreground text-xs">输入路径后点「列目录」。</div>
          ) : null}
          {entries !== null && entries.length === 0 ? (
            <div className="p-8 text-center text-muted-foreground text-xs">空目录</div>
          ) : null}
          {entries !== null && entries.length > 0 ? (
            <table className="w-full text-xs">
              <thead>
                <tr className="border-b text-left text-muted-foreground">
                  <th className="px-3 py-2 font-medium">名称</th>
                  <th className="px-3 py-2 text-right font-medium">大小</th>
                  <th className="px-3 py-2 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody>
                {entries.map((f) => (
                  <tr key={f.path} className="border-b last:border-b-0 hover:bg-muted/40">
                    <td className="px-1.5 py-1">
                      <button
                        type="button"
                        className="flex w-full min-w-0 items-center gap-2 rounded px-1.5 py-0.5 text-left hover:underline"
                        onClick={() =>
                          f.isDirectory ? listDir(tidyPath(f.path).replace(/[\\/]+$/, "")) : readFile(tidyPath(f.path))
                        }
                        title={f.name}
                      >
                        {f.isDirectory ? (
                          <FolderIcon className="size-3.5 shrink-0 text-amber-500" />
                        ) : (
                          <FileIcon className="size-3.5 shrink-0 text-muted-foreground" />
                        )}
                        <span className="truncate font-mono text-[11.5px]">{f.name}</span>
                      </button>
                    </td>
                    <td className="whitespace-nowrap px-3 py-1.5 text-right font-mono text-[11.5px] text-muted-foreground tabular-nums">
                      {f.isDirectory ? "—" : formatSize(f.size)}
                    </td>
                    <td className="whitespace-nowrap px-3 py-1.5 text-right">
                      {f.isFile ? (
                        <>
                          <Button
                            variant="ghost"
                            size="icon"
                            className="size-7"
                            onClick={() => doDownload(f)}
                            aria-label="下载"
                            title="下载"
                          >
                            <DownloadIcon className="size-3.5" />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon"
                            className="size-7"
                            onClick={() => doDelete(f)}
                            aria-label="删除"
                            title="删除"
                          >
                            <Trash2Icon className="size-3.5" />
                          </Button>
                        </>
                      ) : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          ) : null}
        </div>
      </div>

      {/* fm-bottom：文件路径栏 + 提示 + 编辑器 */}
      <div className="flex min-h-0 flex-1 flex-col gap-2 p-2">
        <div className="flex shrink-0 items-center gap-2">
          <Input
            value={filePath}
            onChange={(e) => setFilePath(e.target.value)}
            placeholder="文件路径（点上面文件自动填入，也可手输）"
            autoComplete="off"
            spellCheck={false}
            className="h-8 min-w-0 flex-1 font-mono text-xs"
          />
          <Button
            size="sm"
            variant="outline"
            className="shrink-0"
            disabled={fileBusy || writing || !filePath.trim()}
            onClick={() => readFile(filePath)}
          >
            {fileBusy ? <Loader2Icon className="mr-1 size-3.5 animate-spin" /> : null}
            读取
          </Button>
          <Button size="sm" className="shrink-0" disabled={writing || fileBusy || !filePath.trim()} onClick={writeFile}>
            {writing ? <Loader2Icon className="mr-1 size-3.5 animate-spin" /> : null}
            写入
          </Button>
        </div>
        {hints.length > 0 ? (
          <p className="shrink-0 text-amber-700 text-xs leading-relaxed dark:text-amber-400">{hints.join(" ")}</p>
        ) : null}
        <Textarea
          value={fileContent}
          onChange={(e) => setFileContent(e.target.value)}
          placeholder="文件内容（读取后可编辑，点「写入」保存到目标）"
          spellCheck={false}
          className="min-h-0 flex-1 resize-none font-mono text-xs"
        />
      </div>
    </div>
  );
}
