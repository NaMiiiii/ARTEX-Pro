package jmg.bridge;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * 极简 JSON 编解码器。Jmg GUI JAR 不含 JSON 库，worker 又要求零新增依赖，
 * 因此内置一个仅覆盖请求/响应所需子集的实现（对象、数组、字符串、数字、布尔、null）。
 * 不追求通用性，但严格处理转义与 UTF-8，避免载荷中的引号/反斜杠破坏响应。
 */
public final class Json {
    private Json() {}

    public static Object parse(String s) throws WorkerError {
        Parser p = new Parser(s);
        Object v = p.parseValue();
        p.skipWhitespace();
        if (!p.eof()) {
            throw new WorkerError("BAD_REQUEST", "JSON 存在多余内容");
        }
        return v;
    }

    @SuppressWarnings("unchecked")
    public static Map<String, Object> parseObject(String s) throws WorkerError {
        Object v = parse(s);
        if (!(v instanceof Map)) {
            throw new WorkerError("BAD_REQUEST", "请求体必须是 JSON 对象");
        }
        return (Map<String, Object>) v;
    }

    public static String stringify(Object v) {
        StringBuilder sb = new StringBuilder();
        write(v, sb);
        return sb.toString();
    }

    private static void write(Object v, StringBuilder sb) {
        if (v == null) {
            sb.append("null");
        } else if (v instanceof String) {
            writeString((String) v, sb);
        } else if (v instanceof Boolean || v instanceof Number) {
            sb.append(v);
        } else if (v instanceof Map) {
            sb.append('{');
            boolean first = true;
            for (Map.Entry<?, ?> e : ((Map<?, ?>) v).entrySet()) {
                if (!first) sb.append(',');
                first = false;
                writeString(String.valueOf(e.getKey()), sb);
                sb.append(':');
                write(e.getValue(), sb);
            }
            sb.append('}');
        } else if (v instanceof List) {
            sb.append('[');
            boolean first = true;
            for (Object o : (List<?>) v) {
                if (!first) sb.append(',');
                first = false;
                write(o, sb);
            }
            sb.append(']');
        } else if (v instanceof Object[]) {
            sb.append('[');
            Object[] arr = (Object[]) v;
            for (int i = 0; i < arr.length; i++) {
                if (i > 0) sb.append(',');
                write(arr[i], sb);
            }
            sb.append(']');
        } else {
            writeString(String.valueOf(v), sb);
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
                    if (c < 0x20) {
                        sb.append(String.format("\\u%04x", (int) c));
                    } else {
                        sb.append(c);
                    }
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

        Object parseValue() throws WorkerError {
            skipWhitespace();
            if (eof()) throw new WorkerError("BAD_REQUEST", "JSON 意外结束");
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
                    throw new WorkerError("BAD_REQUEST", "非法 JSON 字符");
            }
        }

        private void expect(String word) throws WorkerError {
            if (!s.startsWith(word, i)) throw new WorkerError("BAD_REQUEST", "非法 JSON 字面量");
            i += word.length();
        }

        private Map<String, Object> parseObject() throws WorkerError {
            Map<String, Object> m = new LinkedHashMap<String, Object>();
            i++; // {
            skipWhitespace();
            if (!eof() && s.charAt(i) == '}') { i++; return m; }
            while (true) {
                skipWhitespace();
                if (eof() || s.charAt(i) != '"') throw new WorkerError("BAD_REQUEST", "对象键必须是字符串");
                String key = parseString();
                skipWhitespace();
                if (eof() || s.charAt(i) != ':') throw new WorkerError("BAD_REQUEST", "对象键后缺少冒号");
                i++;
                m.put(key, parseValue());
                skipWhitespace();
                if (eof()) throw new WorkerError("BAD_REQUEST", "对象未闭合");
                char c = s.charAt(i++);
                if (c == '}') break;
                if (c != ',') throw new WorkerError("BAD_REQUEST", "对象成员间缺少逗号");
            }
            return m;
        }

        private List<Object> parseArray() throws WorkerError {
            List<Object> a = new ArrayList<Object>();
            i++; // [
            skipWhitespace();
            if (!eof() && s.charAt(i) == ']') { i++; return a; }
            while (true) {
                a.add(parseValue());
                skipWhitespace();
                if (eof()) throw new WorkerError("BAD_REQUEST", "数组未闭合");
                char c = s.charAt(i++);
                if (c == ']') break;
                if (c != ',') throw new WorkerError("BAD_REQUEST", "数组元素间缺少逗号");
            }
            return a;
        }

        private String parseString() throws WorkerError {
            StringBuilder sb = new StringBuilder();
            i++; // "
            while (i < s.length()) {
                char c = s.charAt(i++);
                if (c == '"') return sb.toString();
                if (c == '\\') {
                    if (i >= s.length()) throw new WorkerError("BAD_REQUEST", "字符串转义未闭合");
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
                            if (i + 4 > s.length()) throw new WorkerError("BAD_REQUEST", "Unicode 转义不完整");
                            String hex = s.substring(i, i + 4);
                            try { sb.append((char) Integer.parseInt(hex, 16)); }
                            catch (NumberFormatException ex) { throw new WorkerError("BAD_REQUEST", "非法 Unicode 转义"); }
                            i += 4;
                            break;
                        default: throw new WorkerError("BAD_REQUEST", "非法转义字符");
                    }
                } else {
                    if (c < 0x20) throw new WorkerError("BAD_REQUEST", "字符串含控制字符");
                    sb.append(c);
                }
            }
            throw new WorkerError("BAD_REQUEST", "字符串未闭合");
        }

        private Number parseNumber() throws WorkerError {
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
            } catch (NumberFormatException ex) {
                throw new WorkerError("BAD_REQUEST", "非法数字");
            }
        }
    }
}
