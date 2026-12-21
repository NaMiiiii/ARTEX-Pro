"use client";

import * as React from "react";

import { DatabaseIcon, Loader2Icon, PlayIcon, SettingsIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { GodzillaDbInfo, GodzillaSQLResult } from "@/lib/types";

type Props = {
  sessionId: string;
};

const DB_TYPES = [
  { value: "mysql", label: "MySQL", defaultPort: 3306, defaultUser: "root" },
  { value: "postgresql", label: "PostgreSQL", defaultPort: 5432, defaultUser: "postgres" },
  { value: "sqlserver", label: "SQL Server", defaultPort: 1433, defaultUser: "sa" },
  { value: "oracle", label: "Oracle", defaultPort: 1521, defaultUser: "system" },
  { value: "sqlite", label: "SQLite", defaultPort: 0, defaultUser: "" },
] as const;

type PersistedDbConfig = {
  databaseType: string;
  host: string;
  port: string;
  username: string;
  password: string;
  databaseCharset: string;
};

export function SQLPanel({ sessionId }: Props) {
  const [database, setDatabase] = React.useState("");
  const [sql, setSql] = React.useState("");
  const [result, setResult] = React.useState<GodzillaSQLResult | null>(null);
  const [running, setRunning] = React.useState(false);
  const [showConfig, setShowConfig] = React.useState(false);

  const [dbType, setDbType] = React.useState("mysql");
  const [host, setHost] = React.useState("127.0.0.1");
  const [port, setPort] = React.useState("3306");
  const [username, setUsername] = React.useState("root");
  const [password, setPassword] = React.useState("");
  const [databaseCharset, setDatabaseCharset] = React.useState("UTF-8");

  const configKey = `gz-db-config-${sessionId}`;
  React.useEffect(() => {
    try {
      const raw = window.localStorage.getItem(configKey);
      if (!raw) return;
      const saved = JSON.parse(raw) as Partial<PersistedDbConfig>;
      if (saved.databaseType) setDbType(saved.databaseType);
      if (saved.host) setHost(saved.host);
      if (saved.port) setPort(saved.port);
      if (saved.username !== undefined) setUsername(saved.username);
      if (saved.password !== undefined) setPassword(saved.password);
      if (saved.databaseCharset) setDatabaseCharset(saved.databaseCharset);
    } catch {
      // 忽略本地缓存解析失败
    }
  }, [configKey]);

  const persistConfig = React.useCallback(() => {
    try {
      const cfg: PersistedDbConfig = { databaseType: dbType, host, port, username, password, databaseCharset };
      window.localStorage.setItem(configKey, JSON.stringify(cfg));
    } catch {
      // 忽略本地缓存写入失败
    }
  }, [configKey, dbType, host, port, username, password, databaseCharset]);

  const onDbTypeChange = (v: string) => {
    setDbType(v);
    const meta = DB_TYPES.find((t) => t.value === v);
    if (meta && meta.defaultPort > 0) {
      setPort(String(meta.defaultPort));
      if (meta.defaultUser) setUsername(meta.defaultUser);
    }
  };

  const run = () => {
    if (!sql.trim() || running) return;
    setRunning(true);
    setResult(null);
    const meta = DB_TYPES.find((t) => t.value === dbType);
    const dbInfo: GodzillaDbInfo = {
      databaseType: dbType,
      host: meta?.value === "sqlite" ? host : host,
      port: Number(port) || meta?.defaultPort || 3306,
      username,
      password,
      databaseCharset,
      currentDatabase: database,
    };
    persistConfig();
    api
      .godzillaSQL(sessionId, sql, database, dbInfo)
      .then(setResult)
      .catch((e: Error) => toast.error(`SQL 执行失败：${e.message}`))
      .finally(() => setRunning(false));
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <div className="space-y-1.5">
              <CardTitle>数据库查询</CardTitle>
              <CardDescription>通过会话注入点执行 SQL。连接配置仅存于浏览器本地，不会持久化到服务端。</CardDescription>
            </div>
            <Button variant="ghost" size="sm" onClick={() => setShowConfig((s) => !s)}>
              <SettingsIcon className="mr-1 size-3.5" />
              {showConfig ? "收起配置" : "连接配置"}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {showConfig ? (
            <div className="grid grid-cols-2 gap-3 rounded-lg border bg-muted/30 p-3 md:grid-cols-3">
              <div className="space-y-1.5">
                <Label htmlFor="gz-dbtype">数据库类型</Label>
                <Select value={dbType} onValueChange={onDbTypeChange}>
                  <SelectTrigger id="gz-dbtype">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {DB_TYPES.map((t) => (
                      <SelectItem key={t.value} value={t.value}>
                        {t.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="gz-host">{dbType === "sqlite" ? "文件路径" : "主机"}</Label>
                <Input id="gz-host" value={host} onChange={(e) => setHost(e.target.value)} placeholder="127.0.0.1" />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="gz-port">端口</Label>
                <Input
                  id="gz-port"
                  value={port}
                  onChange={(e) => setPort(e.target.value.replace(/\D/g, ""))}
                  placeholder="3306"
                  inputMode="numeric"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="gz-user">用户名</Label>
                <Input id="gz-user" value={username} onChange={(e) => setUsername(e.target.value)} placeholder="root" />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="gz-pass">密码</Label>
                <Input
                  id="gz-pass"
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="数据库密码"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="gz-charset">字符集</Label>
                <Input id="gz-charset" value={databaseCharset} onChange={(e) => setDatabaseCharset(e.target.value)} placeholder="UTF-8" />
              </div>
            </div>
          ) : null}

          <div className="space-y-2">
            <Label htmlFor="gz-db">数据库名（可选）</Label>
            <Input
              id="gz-db"
              value={database}
              onChange={(e) => setDatabase(e.target.value)}
              placeholder="留空使用默认库；填入库名将用于连接串"
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-sql">SQL 语句</Label>
            <Textarea
              id="gz-sql"
              value={sql}
              onChange={(e) => setSql(e.target.value)}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && e.key === "Enter") run();
              }}
              placeholder="SELECT ...，Ctrl/⌘ + Enter 执行"
              rows={4}
              className="font-mono"
            />
          </div>
          <div className="flex justify-end">
            <Button onClick={run} disabled={!sql.trim() || running}>
              {running ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : <PlayIcon className="mr-2 size-4" />}
              执行
            </Button>
          </div>

          {result ? (
            <div className="space-y-2">
              <div className="flex items-center justify-between text-muted-foreground text-xs">
                <span>返回 {result.rows?.length ?? 0} 行</span>
                {result.truncated ? <span>结果已截断</span> : null}
              </div>
              <div className="max-h-96 overflow-auto rounded-md border">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b text-left text-muted-foreground text-xs">
                      {(result.columns ?? []).map((c) => (
                        <th key={c} className="p-2">
                          {c}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {(result.rows ?? []).map((row) => (
                      <tr key={row.join("\u0000")} className="border-b last:border-0">
                        {row.map((cell, ci) => (
                          <td key={`${(result.columns ?? [])[ci] ?? ci}-${cell}`} className="p-2 font-mono text-xs">
                            {cell}
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
                {(result.rows ?? []).length === 0 ? (
                  <p className="p-4 text-muted-foreground text-sm">无结果。</p>
                ) : null}
              </div>
            </div>
          ) : (
            <div className="flex items-center gap-2 text-muted-foreground text-sm">
              <DatabaseIcon className="size-4" />
              尚未执行查询。
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
