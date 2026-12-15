"use client";

import * as React from "react";

import { DownloadIcon, Loader2Icon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api } from "@/lib/api";
import type { GodzillaGenerateResult, GodzillaOptions } from "@/lib/types";

type Props = {
  options: GodzillaOptions | null;
  taskId: string;
};

export function GeneratePanel({ options, taskId }: Props) {
  const payloads = options?.payloads ?? [];
  const [payload, setPayload] = React.useState("JavaDynamicPayload");
  const [cryption, setCryption] = React.useState("JAVA_AES_BASE64");
  const [pass, setPass] = React.useState("");
  const [secretKey, setSecretKey] = React.useState("");
  const [suffix, setSuffix] = React.useState("");
  const [c2ProfileName, setC2ProfileName] = React.useState("ARTEX_DEFAULT");
  const [generating, setGenerating] = React.useState(false);
  const [result, setResult] = React.useState<GodzillaGenerateResult | null>(null);

  const cryptions = options?.cryptions?.[payload] ?? [];
  const c2Profiles = options?.c2Profiles?.[payload] ?? [];
  const isC2 = cryption.includes("C2");

  React.useEffect(() => {
    if (payloads.length > 0 && !payloads.includes(payload)) setPayload(payloads[0]);
  }, [payload, payloads]);
  React.useEffect(() => {
    if (cryptions.length > 0 && !cryptions.includes(cryption)) setCryption(cryptions[0]);
  }, [cryption, cryptions]);
  React.useEffect(() => {
    if (c2Profiles.length > 0 && !c2Profiles.includes(c2ProfileName)) setC2ProfileName(c2Profiles[0]);
  }, [c2ProfileName, c2Profiles]);

  const canGenerate =
    !!taskId && !!payload && !!cryption && !!pass && !!secretKey && !generating && (!isC2 || !!c2ProfileName);

  const generate = () => {
    if (!canGenerate) return;
    setGenerating(true);
    setResult(null);
    api
      .godzillaGenerate({
        taskId,
        payload,
        cryption,
        pass,
        secretKey,
        suffix,
        c2ProfileName: isC2 ? c2ProfileName : undefined,
      })
      .then(setResult)
      .then(() => toast.success("Shell 生成成功"))
      .catch((e: Error) => toast.error(`生成失败：${e.message}`))
      .finally(() => setGenerating(false));
  };

  const download = () => {
    if (!result?.artifactId) return;
    api
      .godzillaDownloadArtifact(result.artifactId, taskId, result.filename || "shell.bin")
      .catch((e: Error) => toast.error(`下载失败：${e.message}`));
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>生成 Shell</CardTitle>
          <CardDescription>矩阵来自 worker 注册表；C2 加密器必须选择 profile。仅生成文件，不连接目标。</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <div className="space-y-2">
            <Label htmlFor="gz-payload">载荷类型</Label>
            <Select value={payload} onValueChange={setPayload}>
              <SelectTrigger id="gz-payload">
                <SelectValue placeholder="选择 payload" />
              </SelectTrigger>
              <SelectContent>
                {payloads.map((item) => (
                  <SelectItem key={item} value={item}>
                    {item}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-cryption">加密器</Label>
            <Select value={cryption} onValueChange={setCryption}>
              <SelectTrigger id="gz-cryption">
                <SelectValue placeholder="选择 cryption" />
              </SelectTrigger>
              <SelectContent>
                {cryptions.map((item) => (
                  <SelectItem key={item} value={item}>
                    {item}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-pass">连接密码</Label>
            <Input
              id="gz-pass"
              type="password"
              value={pass}
              onChange={(e) => setPass(e.target.value)}
              autoComplete="off"
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-key">连接密钥</Label>
            <Input
              id="gz-key"
              type="password"
              value={secretKey}
              onChange={(e) => setSecretKey(e.target.value)}
              autoComplete="off"
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-suffix">后缀（可选）</Label>
            <Input
              id="gz-suffix"
              placeholder="jsp / php / aspx"
              value={suffix}
              onChange={(e) => setSuffix(e.target.value)}
            />
          </div>
          {isC2 ? (
            <div className="space-y-2">
              <Label htmlFor="gz-c2">C2Profile</Label>
              <Select value={c2ProfileName} onValueChange={setC2ProfileName}>
                <SelectTrigger id="gz-c2">
                  <SelectValue placeholder="选择 profile" />
                </SelectTrigger>
                <SelectContent>
                  {c2Profiles.map((item) => (
                    <SelectItem key={item} value={item}>
                      {item}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          ) : null}
        </CardContent>
      </Card>

      <div className="flex items-center justify-end gap-3">
        <span className="text-muted-foreground text-xs">{!taskId ? "请先激活任务" : ""}</span>
        <Button onClick={generate} disabled={!canGenerate}>
          {generating ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : null}
          生成
        </Button>
      </div>

      {result ? (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center justify-between">
              <span>生成结果</span>
              {result.artifactId ? (
                <Button size="sm" variant="outline" onClick={download}>
                  <DownloadIcon className="mr-2 size-4" />
                  下载
                </Button>
              ) : null}
            </CardTitle>
            <CardDescription>
              {result.filename} · {result.bytes} 字节 · {result.format}
            </CardDescription>
          </CardHeader>
        </Card>
      ) : null}
    </div>
  );
}
