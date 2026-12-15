package jmg.bridge;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.LinkedHashMap;
import java.util.Map;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;

import jmg.core.config.Constants;

/**
 * Jmg 生成 worker 入口。仅绑定 127.0.0.1；对外能力由 ARTEX Go 后端代理。
 * 仅暴露 GET /health 与 POST /generate，其余路径返回 404。
 */
public final class Main {
    private static final int MAX_BODY = 4 * 1024 * 1024;

    public static void main(String[] args) throws Exception {
        int port = resolvePort(args);
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", port), 0);
        server.createContext("/health", new HealthHandler());
        server.createContext("/generate", new GenerateHandler());
        server.setExecutor(null); // 默认单线程执行器：与 GenerationService 串行化一致
        server.start();
        System.out.println("JMG_WORKER_READY port=" + port + " version=" + Constants.JMG_VERSION);
    }

    private static int resolvePort(String[] args) {
        String env = System.getenv("JMG_WORKER_PORT");
        String raw = env != null && !env.trim().isEmpty() ? env : null;
        for (int i = 0; i < args.length - 1; i++) {
            if ("--port".equals(args[i])) raw = args[i + 1];
        }
        if (raw == null) raw = "18081";
        try {
            int p = Integer.parseInt(raw);
            if (p < 1 || p > 65535) throw new NumberFormatException();
            return p;
        } catch (NumberFormatException e) {
            throw new IllegalArgumentException("无效端口: " + raw);
        }
    }

    static final class HealthHandler implements HttpHandler {
        @Override
        public void handle(HttpExchange ex) throws IOException {
            if (!"GET".equals(ex.getRequestMethod())) {
                send(ex, 405, "{\"error\":\"method not allowed\"}");
                return;
            }
            Map<String, Object> body = new LinkedHashMap<String, Object>();
            body.put("status", "ok");
            body.put("version", Constants.JMG_VERSION);
            send(ex, 200, Json.stringify(body));
        }
    }

    static final class GenerateHandler implements HttpHandler {
        private final GenerationService service = new GenerationService();

        @Override
        public void handle(HttpExchange ex) throws IOException {
            if (!"POST".equals(ex.getRequestMethod())) {
                send(ex, 405, "{\"error\":\"method not allowed\"}");
                return;
            }
            try {
                byte[] raw = readBody(ex);
                Map<String, Object> obj = Json.parseObject(new String(raw, StandardCharsets.UTF_8));
                GenerateRequest req = GenerateRequest.from(obj);
                GenerateResponse resp = service.generate(req);
                send(ex, 200, Json.stringify(resp.toMap()));
            } catch (WorkerError we) {
                int code = "INVALID_COMBINATION".equals(we.getCode())
                        || "BAD_REQUEST".equals(we.getCode())
                        || "INVALID_CUSTOM_CLASS".equals(we.getCode()) ? 400 : 500;
                send(ex, code, Json.stringify(GenerateResponse.error(we.getCode(), we.getMessage())));
            } catch (Throwable t) {
                send(ex, 500, Json.stringify(GenerateResponse.error("INTERNAL_ERROR", "生成服务内部错误")));
            }
        }

        private byte[] readBody(HttpExchange ex) throws IOException, WorkerError {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            int total = 0, n;
            try (InputStream in = ex.getRequestBody()) {
                while ((n = in.read(buf)) != -1) {
                    total += n;
                    if (total > MAX_BODY) throw new WorkerError("BODY_TOO_LARGE", "请求正文过大");
                    out.write(buf, 0, n);
                }
            }
            return out.toByteArray();
        }
    }

    private static void send(HttpExchange ex, int status, String json) throws IOException {
        byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
        ex.getResponseHeaders().set("Content-Type", "application/json; charset=utf-8");
        ex.sendResponseHeaders(status, bytes.length);
        try (OutputStream os = ex.getResponseBody()) {
            os.write(bytes);
        }
    }
}
