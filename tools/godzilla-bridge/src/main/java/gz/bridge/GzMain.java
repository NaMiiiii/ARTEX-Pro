package gz.bridge;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** 哥斯拉 Web worker 入口。仅绑定回环，外部访问由 Go 后端代理。 */
public final class GzMain {
    private static final int MAX_BODY = 4 * 1024 * 1024;
    private static final Pattern SESSION_ID = Pattern.compile("^/session/([^/]+)$");
    private static final Pattern SESSION_ACTION = Pattern.compile("^/session/([^/]+)/(basics|files|exec|sql|plugins)$");

    private GzMain() {}

    public static void main(String[] args) throws Exception {
        System.setProperty("java.awt.headless", "true");
        RuntimeAdapter.init();

        int port = 18091;
        String portValue = System.getenv("GZ_WORKER_PORT");
        if (portValue != null && portValue.trim().length() > 0) {
            try {
                port = Integer.parseInt(portValue.trim());
            } catch (NumberFormatException ignored) {
                port = 18091;
            }
        }
        if (port <= 0 || port > 65535) port = 18091;

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", port), 0);
        server.createContext("/", new Handler());
        server.setExecutor(null);

        Runtime.getRuntime().addShutdownHook(new Thread(new Runnable() {
            public void run() {
                SessionApi.closeAll();
            }
        }, "gz-shutdown"));

        server.start();
        System.out.println("GZ_WORKER_READY port=" + port + " version=4.15");
    }

    private static final class Handler implements HttpHandler {
        public void handle(HttpExchange exchange) throws IOException {
            try {
                route(exchange);
            } catch (Dto.GzError e) {
                write(exchange, e.status, errorBody(e.code, e.getMessage()));
            } catch (Throwable e) {
                write(exchange, 500, errorBody("INTERNAL", "服务器内部错误"));
            } finally {
                exchange.close();
            }
        }
    }

    private static void route(HttpExchange exchange) throws IOException {
        String method = exchange.getRequestMethod();
        String path = exchange.getRequestURI().getPath();

        if ("GET".equals(method) && "/health".equals(path)) {
            Map<String, Object> result = new LinkedHashMap<String, Object>();
            result.put("status", "ok");
            result.put("version", "4.15");
            write(exchange, 200, Dto.stringify(result));
            return;
        }
        if ("GET".equals(method) && "/options".equals(path)) {
            write(exchange, 200, Dto.stringify(OptionsApi.options()));
            return;
        }
        if ("POST".equals(method) && "/generate".equals(path)) {
            write(exchange, 200, Dto.stringify(GenerateApi.generate(readJson(exchange))));
            return;
        }
        if ("POST".equals(method) && "/session".equals(path)) {
            write(exchange, 200, Dto.stringify(SessionApi.open(readJson(exchange))));
            return;
        }
        if ("GET".equals(method) && "/session".equals(path)) {
            write(exchange, 200, Dto.stringify(SessionApi.listSessions()));
            return;
        }

        Matcher idMatcher = SESSION_ID.matcher(path);
        if ("DELETE".equals(method) && idMatcher.matches()) {
            write(exchange, 200, Dto.stringify(SessionApi.close(idMatcher.group(1))));
            return;
        }

        Matcher actionMatcher = SESSION_ACTION.matcher(path);
        if (actionMatcher.matches()) {
            String id = actionMatcher.group(1);
            String action = actionMatcher.group(2);
            if ("basics".equals(action) && "GET".equals(method)) {
                write(exchange, 200, Dto.stringify(SessionApi.basics(id)));
                return;
            }
            if ("files".equals(action)) {
                Map<String, Object> req = "GET".equals(method)
                        ? queryParams(exchange.getRequestURI().getRawQuery())
                        : readJson(exchange);
                if (!req.containsKey("op")) req.put("op", "list");
                write(exchange, 200, Dto.stringify(SessionApi.files(id, req)));
                return;
            }
            if ("exec".equals(action) && "POST".equals(method)) {
                write(exchange, 200, Dto.stringify(SessionApi.exec(id, readJson(exchange))));
                return;
            }
            if ("sql".equals(action) && "POST".equals(method)) {
                write(exchange, 200, Dto.stringify(SessionApi.sql(id, readJson(exchange))));
                return;
            }
            if ("plugins".equals(action)) {
                Map<String, Object> req = "GET".equals(method)
                        ? queryParams(exchange.getRequestURI().getRawQuery())
                        : readJson(exchange);
                if (!req.containsKey("op")) req.put("op", "list");
                write(exchange, 200, Dto.stringify(SessionApi.plugins(id, req)));
                return;
            }
        }

        throw Dto.notFound("未知接口");
    }

    private static Map<String, Object> readJson(HttpExchange exchange) throws IOException {
        byte[] body = readAll(exchange.getRequestBody(), MAX_BODY);
        if (body.length == 0) return new LinkedHashMap<String, Object>();
        String text = new String(body, StandardCharsets.UTF_8);
        return Dto.parseObject(text);
    }

    private static byte[] readAll(InputStream in, int limit) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[8192];
        int total = 0;
        int n;
        while ((n = in.read(buffer)) != -1) {
            total += n;
            if (total > limit) throw Dto.bad("请求正文过大");
            out.write(buffer, 0, n);
        }
        return out.toByteArray();
    }

    private static Map<String, Object> queryParams(String rawQuery) {
        Map<String, Object> result = new LinkedHashMap<String, Object>();
        if (rawQuery == null || rawQuery.length() == 0) return result;
        for (String pair : rawQuery.split("&")) {
            int idx = pair.indexOf('=');
            if (idx <= 0) continue;
            try {
                String key = URLDecoder.decode(pair.substring(0, idx), "UTF-8");
                String value = URLDecoder.decode(pair.substring(idx + 1), "UTF-8");
                result.put(key, value);
            } catch (Exception ignored) {
                // 忽略单个非法查询参数。
            }
        }
        return result;
    }

    private static String errorBody(String code, String message) {
        Map<String, Object> result = new LinkedHashMap<String, Object>();
        result.put("error", message);
        result.put("code", code);
        return Dto.stringify(result);
    }

    private static void write(HttpExchange exchange, int status, String body) throws IOException {
        byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "application/json; charset=utf-8");
        exchange.sendResponseHeaders(status, bytes.length);
        OutputStream os = exchange.getResponseBody();
        os.write(bytes);
        os.flush();
    }
}
