"use client";

import * as React from "react";

import {
  ArrowUpIcon,
  DownloadIcon,
  FilePlusIcon,
  FolderPlusIcon,
  Loader2Icon,
  RefreshCwIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { api } from "@/lib/api";
import type { GodzillaFileEntry } from "@/lib/types";

type Props = {
  sessionId: string;
  taskId: string;
};

/** 大文件分块上传块大小：512KB（base64 后约 683KB，低于 Go 端 4MB 请求上限） */
const UPLOAD_CHUNK_BYTES = 512 * 1024;
/** ≤2MB 的文件仍走单请求整写，避免无谓的分块往返 */
const SMALL_FILE_BYTES = 2 * 1024 * 1024;

/** 兼容 Windows 反斜杠与 Unix 正斜杠路径的父目录计算；盘符根（D:）归一为 D:/。 */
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
  return `${dir.replace(/\/+$/, "")}/${name}`;
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(2)} MB`;
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

function sliceToBase64(file: File, start: number, end: number): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const raw = String(reader.result ?? "");
      resolve(raw.includes(",") ? raw.substring(raw.indexOf(",") + 1) : raw);
    };
    reader.onerror = () => reject(new Error("读取本地文件失败"));
    reader.readAsDataURL(file.slice(start, end));
  });
}

type UploadState = {
  fileName: string;
  uploaded: number;
  total: number;
} | null;

export function FileManagerPanel({ sessionId, taskId }: Props) {
  const [path, setPath] = React.useState("/");
  const [files, setFiles] = React.useState<GodzillaFileEntry[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [newName, setNewName] = React.useState("");
  const [uploadFile, setUploadFile] = React.useState<File | null>(null);
  const [uploading, setUploading] = React.useState<UploadState>(null);

  const list = React.useCallback(
    (target: string) => {
      setLoading(true);
      api
        .godzillaFiles(sessionId, target, taskId)
        .then((r) => setFiles(r.files ?? []))
        .catch((e: Error) => toast.error(`列目录失败：${e.message}`))
        .finally(() => setLoading(false));
    },
    [sessionId, taskId],
  );

  React.useEffect(() => {
    setFiles([]);
    setPath("/");
    list("/");
  }, [list]);

  const navigate = (target: string) => {
    setPath(target);
    list(target);
  };

  const doCreate = (kind: "dir" | "file") => {
    const name = newName.trim();
    if (!name) return;
    const target = joinPath(path, name);
    const req = kind === "dir" ? api.godzillaFileMkdir(sessionId, target) : api.godzillaFileCreate(sessionId, target);
    req
      .then((r) => {
        if (r.created) {
          toast.success(kind === "dir" ? "目录已创建" : "文件已创建");
          setNewName("");
          list(path);
        } else {
          toast.error(kind === "dir" ? "创建目录失败" : "创建文件失败");
        }
      })
      .catch((e: Error) => toast.error(`创建失败：${e.message}`));
  };

  const doUpload = async () => {
    const file = uploadFile;
    if (!file || uploading) return;
    const target = joinPath(path, file.name);
    // 小文件：单请求整写
    if (file.size <= SMALL_FILE_BYTES) {
      const contentBase64 = await sliceToBase64(file, 0, file.size);
      api
        .godzillaFileWrite(sessionId, target, contentBase64)
        .then((r) => {
          if (r.written) {
            toast.success("文件已上传");
            setUploadFile(null);
            list(path);
          } else {
            toast.error("写入文件失败");
          }
        })
        .catch((e: Error) => toast.error(`写入失败：${e.message}`));
      return;
    }
    // 大文件：512KB 分块循环上传，payload 逐块确认 ok
    setUploading({ fileName: file.name, uploaded: 0, total: file.size });
    try {
      for (let offset = 0; offset < file.size; ) {
        const end = Math.min(offset + UPLOAD_CHUNK_BYTES, file.size);
        const contentBase64 = await sliceToBase64(file, offset, end);
        const r = await api.godzillaFileChunkUpload(sessionId, target, offset, contentBase64);
        if (!r.ok) {
          throw new Error(r.message ? `目标端返回错误：${r.message}` : "目标端拒绝分块写入");
        }
        offset = end;
        setUploading({ fileName: file.name, uploaded: offset, total: file.size });
      }
      toast.success(`大文件上传完成（${formatSize(file.size)}）`);
      setUploadFile(null);
      list(path);
    } catch (e) {
      toast.error(`大文件上传失败：${e instanceof Error ? e.message : String(e)}`);
    } finally {
      setUploading(null);
    }
  };

  const doDelete = (entry: GodzillaFileEntry) => {
    if (!window.confirm(`确认删除 ${entry.name}？此操作不可撤销。`)) return;
    api
      .godzillaFileDelete(sessionId, entry.path, taskId)
      .then((r) => {
        if (r.deleted) {
          toast.success("已删除");
          list(path);
        } else {
          toast.error("删除失败");
        }
      })
      .catch((e: Error) => toast.error(`删除失败：${e.message}`));
  };

  const doDownload = (entry: GodzillaFileEntry) => {
    toast.info(`开始下载 ${entry.name}（${formatSize(entry.size)}）`);
    api
      .godzillaFileDownload(sessionId, entry.path, entry.name, taskId)
      .then(() => toast.success(`${entry.name} 下载完成`))
      .catch((e: Error) => toast.error(`下载失败：${e.message}`));
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>文件管理</CardTitle>
          <CardDescription>
            浏览、新建、上传（≤2MB 整写 / 大文件 512KB 分块）、流式下载与删除。所有操作在服务端按会话授权范围执行。
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="flex items-center gap-2">
            <Button variant="outline" size="icon" onClick={() => navigate(parentOf(path))} aria-label="返回上级">
              <ArrowUpIcon className="size-4" />
            </Button>
            <Input
              value={path}
              onChange={(e) => setPath(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && navigate(path)}
            />
            <Button variant="outline" onClick={() => navigate(path)} disabled={loading}>
              {loading ? (
                <Loader2Icon className="mr-2 size-4 animate-spin" />
              ) : (
                <RefreshCwIcon className="mr-2 size-4" />
              )}
              刷新
            </Button>
          </div>

          <div className="rounded-md border">
            {files.length === 0 ? (
              <p className="p-4 text-muted-foreground text-sm">{loading ? "加载中..." : "目录为空或不可读。"}</p>
            ) : (
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b text-left text-muted-foreground text-xs">
                    <th className="p-2">名称</th>
                    <th className="p-2">大小</th>
                    <th className="p-2">权限</th>
                    <th className="p-2">修改时间</th>
                    <th className="p-2 text-right">操作</th>
                  </tr>
                </thead>
                <tbody>
                  {files.map((f) => (
                    <tr key={f.path} className="border-b last:border-0">
                      <td className="p-2">
                        <button
                          type="button"
                          className="text-left hover:underline"
                          onClick={() => f.isDirectory && navigate(f.path.replace(/[\\/]+$/, ""))}
                          disabled={!f.isDirectory}
                        >
                          {f.isDirectory ? "[目录] " : ""}
                          {f.name}
                        </button>
                      </td>
                      <td className="p-2">{f.isDirectory ? "-" : formatSize(f.size)}</td>
                      <td className="p-2">{f.permission || "-"}</td>
                      <td className="p-2">{f.lastModified || "-"}</td>
                      <td className="p-2 text-right">
                        {f.isFile ? (
                          <>
                            <Button variant="ghost" size="icon" onClick={() => doDownload(f)} aria-label="下载">
                              <DownloadIcon className="size-4" />
                            </Button>
                            <Button variant="ghost" size="icon" onClick={() => doDelete(f)} aria-label="删除">
                              <Trash2Icon className="size-4" />
                            </Button>
                          </>
                        ) : null}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>

          <div className="grid gap-4 md:grid-cols-2">
            <div className="space-y-2">
              <Label htmlFor="gz-new">当前目录下新建（文件夹 / 文件）</Label>
              <div className="flex gap-2">
                <Input
                  id="gz-new"
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="名称，如 logs 或 test.jsp"
                />
                <Button variant="outline" onClick={() => doCreate("dir")} disabled={!newName.trim()}>
                  <FolderPlusIcon className="mr-2 size-4" />
                  文件夹
                </Button>
                <Button variant="outline" onClick={() => doCreate("file")} disabled={!newName.trim()}>
                  <FilePlusIcon className="mr-2 size-4" />
                  文件
                </Button>
              </div>
            </div>
            <div className="space-y-2">
              <Label htmlFor="gz-upload">上传到当前目录（大文件自动分块）</Label>
              <div className="flex items-center gap-2">
                <Input id="gz-upload" type="file" onChange={(e) => setUploadFile(e.target.files?.[0] ?? null)} />
                <Button
                  variant="outline"
                  onClick={doUpload}
                  disabled={!uploadFile || uploading !== null}
                  aria-label="上传"
                >
                  {uploading ? (
                    <Loader2Icon className="mr-2 size-4 animate-spin" />
                  ) : (
                    <UploadIcon className="mr-2 size-4" />
                  )}
                  上传
                </Button>
              </div>
              {uploading ? (
                <div className="space-y-1">
                  <Progress value={Math.round((uploading.uploaded / uploading.total) * 100)} />
                  <p className="text-muted-foreground text-xs">
                    {uploading.fileName} · {formatSize(uploading.uploaded)} / {formatSize(uploading.total)}
                  </p>
                </div>
              ) : null}
            </div>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
