package gz.bridge;

import java.util.ArrayList;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * worker 内部使用的极简 JSON 编解码器与请求辅助函数。
 * 哥斯拉 JAR 没有统一 JSON 依赖，worker 也要求零新增第三方库，
 * 因此这里只实现请求/响应所需的对象、数组、字符串、数字、布尔和 null。
 */
public final class Dto {
    private Dto() {}

    public static class GzError extends RuntimeException {
        public final int status;
        public final String code;

        public GzError(int status, String code, String message) {
            super(message);
            this.status = status;
            this.code = code;
        }
    }

    public static GzError bad(String message) {
        return new GzError(400, "BAD_REQUEST", message);
    }

    public static GzError forbidden(String message) {
        return new GzError(403, "FORBIDDEN", message);
    }

    public static GzError notFound(String message) {
        return new GzError(404, "NOT_FOUND", message);
    }

    public static GzError unavailable(String message) {
        return new GzError(503, "UNAVAILABLE", message);
    }

    @SuppressWarnings("unchecked")
    public static Map<String, Object> parseObject(String s) {
        Object value = parse(s);
        if (!(value instanceof Map)) {
            throw bad("请求体必须是 JSON 对象");
        }
        return (Map<String, Object>) value;
    }

    public static Object parse(String s) {
        Parser p = new Parser(s);
        Object value = p.parseValue();
        p.skipWhitespace();
        if (!p.eof()) {
            throw bad("JSON 存在多余内容");
        }
        return value;
    }

    public static String stringify(Object value) {
        StringBuilder sb = new StringBuilder();
        write(value, sb);
        return sb.toString();
    }

    public static String str(Map<String, Object> m, String key) {
        Object value = m == null ? null : m.get(key);
        return value == null ? "" : String.valueOf(value).trim();
    }

    public static String strDefault(Map<String, Object> m, String key, String defaultValue) {
        String v = str(m, key);
        return v.length() == 0 ? defaultValue : v;
    }

    public static boolean bool(Map<String, Object> m, String key, boolean defaultValue) {
        Object value = m == null ? null : m.get(key);
        if (value == null) return defaultValue;
        if (value instanceof Boolean) return ((Boolean) value).booleanValue();
        return Boolean.parseBoolean(String.valueOf(value));
    }

    public static int intVal(Map<String, Object> m, String key, int defaultValue) {
        Object value = m == null ? null : m.get(key);
        if (value == null) return defaultValue;
        try {
            return (int) Math.round(Double.parseDouble(String.valueOf(value)));
        } catch (RuntimeException e) {
            return defaultValue;
        }
    }

    public static long longVal(Map<String, Object> m, String key, long defaultValue) {
        Object value = m == null ? null : m.get(key);
        if (value == null) return defaultValue;
        try {
            return Long.parseLong(String.valueOf(value));
        } catch (RuntimeException e) {
            return defaultValue;
        }
    }

    @SuppressWarnings("unchecked")
    public static List<String> strList(Map<String, Object> m, String key) {
        List<String> result = new ArrayList<String>();
        Object value = m == null ? null : m.get(key);
        if (!(value instanceof List)) return result;
        for (Object item : (List<Object>) value) {
            if (item != null) result.add(String.valueOf(item));
        }
        return result;
    }

    public static byte[] decodeBase64(String value) {
        if (value == null || value.length() == 0) return new byte[0];
        try {
            return Base64.getDecoder().decode(value);
        } catch (IllegalArgumentException e) {
            throw bad("Base64 内容非法");
        }
    }

    public static String encodeBase64(byte[] value) {
        if (value == null) return "";
        return Base64.getEncoder().encodeToString(value);
    }

    private static void write(Object value, StringBuilder sb) {
        if (value == null) {
            sb.append("null");
        } else if (value instanceof String) {
            writeString((String) value, sb);
        } else if (value instanceof Boolean || value instanceof Number) {
            sb.append(value);
        } else if (value instanceof Map) {
            sb.append('{');
            boolean first = true;
            for (Map.Entry<?, ?> e : ((Map<?, ?>) value).entrySet()) {
                if (!first) sb.append(',');
                first = false;
                writeString(String.valueOf(e.getKey()), sb);
                sb.append(':');
                write(e.getValue(), sb);
            }
            sb.append('}');
        } else if (value instanceof List) {
            sb.append('[');
            boolean first = true;
            for (Object item : (List<?>) value) {
                if (!first) sb.append(',');
                first = false;
                write(item, sb);
            }
            sb.append(']');
        } else if (value instanceof Object[]) {
            sb.append('[');
            Object[] arr = (Object[]) value;
            for (int i = 0; i < arr.length; i++) {
                if (i > 0) sb.append(',');
                write(arr[i], sb);
            }
            sb.append(']');
        } else {
            writeString(String.valueOf(value), sb);
        }
    }

    private static void writeString(String s, StringBuilder sb) {
        sb.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\b': sb.append("\\b"); break;
                case '\f': sb.append("\\f"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20) sb.append(String.format("\\u%04x", (int) c));
                    else sb.append(c);
            }
        }
        sb.append('"');
    }

    private static final class Parser {
        private final String s;
        private int i;

        Parser(String s) { this.s = s; }

        boolean eof() { return i >= s.length(); }

        void skipWhitespace() {
            while (i < s.length()) {
                char c = s.charAt(i);
                if (c == ' ' || c == '\n' || c == '\r' || c == '\t') i++;
                else break;
            }
        }

        Object parseValue() {
            skipWhitespace();
            if (eof()) throw bad("JSON 意外结束");
            char c = s.charAt(i);
            switch (c) {
                case '{': return parseObject();
                case '[': return parseArray();
                case '"': return parseString();
                case 't': expect("true"); return Boolean.TRUE;
                case 'f': expect("false"); return Boolean.FALSE;
                case 'n': expect("null"); return null;
                default:
                    if (c == '-' || (c >= '0' && c <= '9')) return parseNumber();
                    throw bad("非法 JSON 字符");
            }
        }

        private void expect(String word) {
            if (!s.startsWith(word, i)) throw bad("非法 JSON 字面量");
            i += word.length();
        }

        private Map<String, Object> parseObject() {
            Map<String, Object> m = new LinkedHashMap<String, Object>();
            i++;
            skipWhitespace();
            if (!eof() && s.charAt(i) == '}') { i++; return m; }
            while (true) {
                skipWhitespace();
                if (eof() || s.charAt(i) != '"') throw bad("对象键必须是字符串");
                String key = parseString();
                skipWhitespace();
                if (eof() || s.charAt(i) != ':') throw bad("对象键后缺少冒号");
                i++;
                m.put(key, parseValue());
                skipWhitespace();
                if (eof()) throw bad("对象未闭合");
                char c = s.charAt(i++);
                if (c == '}') break;
                if (c != ',') throw bad("对象成员间缺少逗号");
            }
            return m;
        }

        private List<Object> parseArray() {
            List<Object> a = new ArrayList<Object>();
            i++;
            skipWhitespace();
            if (!eof() && s.charAt(i) == ']') { i++; return a; }
            while (true) {
                a.add(parseValue());
                skipWhitespace();
                if (eof()) throw bad("数组未闭合");
                char c = s.charAt(i++);
                if (c == ']') break;
                if (c != ',') throw bad("数组元素间缺少逗号");
            }
            return a;
        }

        private String parseString() {
            StringBuilder sb = new StringBuilder();
            i++;
            while (i < s.length()) {
                char c = s.charAt(i++);
                if (c == '"') return sb.toString();
                if (c == '\\') {
                    if (i >= s.length()) throw bad("字符串转义未闭合");
                    char e = s.charAt(i++);
                    switch (e) {
                        case '"': sb.append('"'); break;
                        case '\\': sb.append('\\'); break;
                        case '/': sb.append('/'); break;
                        case 'b': sb.append('\b'); break;
                        case 'f': sb.append('\f'); break;
                        case 'n': sb.append('\n'); break;
                        case 'r': sb.append('\r'); break;
                        case 't': sb.append('\t'); break;
                        case 'u':
                            if (i + 4 > s.length()) throw bad("Unicode 转义不完整");
                            String hex = s.substring(i, i + 4);
                            try { sb.append((char) Integer.parseInt(hex, 16)); }
                            catch (NumberFormatException e2) { throw bad("非法 Unicode 转义"); }
                            i += 4;
                            break;
                        default: throw bad("非法转义字符");
                    }
                } else {
                    if (c < 0x20) throw bad("字符串含控制字符");
                    sb.append(c);
                }
            }
            throw bad("字符串未闭合");
        }

        private Number parseNumber() {
            int start = i;
            if (s.charAt(i) == '-') i++;
            while (i < s.length() && s.charAt(i) >= '0' && s.charAt(i) <= '9') i++;
            boolean isDouble = false;
            if (i < s.length() && s.charAt(i) == '.') {
                isDouble = true;
                i++;
                while (i < s.length() && s.charAt(i) >= '0' && s.charAt(i) <= '9') i++;
            }
            if (i < s.length() && (s.charAt(i) == 'e' || s.charAt(i) == 'E')) {
                isDouble = true;
                i++;
                if (i < s.length() && (s.charAt(i) == '+' || s.charAt(i) == '-')) i++;
                while (i < s.length() && s.charAt(i) >= '0' && s.charAt(i) <= '9') i++;
            }
            String num = s.substring(start, i);
            try {
                return isDouble ? (Number) Double.valueOf(num) : (Number) Long.valueOf(num);
            } catch (NumberFormatException e) {
                throw bad("非法数字");
            }
        }
    }
}
