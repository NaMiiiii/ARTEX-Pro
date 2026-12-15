package jmg.bridge;

import java.util.LinkedHashMap;
import java.util.Map;

/** 单次生成响应 DTO。文本载荷放 text，二进制放 base64，二者互斥。 */
public class GenerateResponse {
    public String format;
    public String contentType;
    public String text;
    public String base64;
    public Map<String, Object> connectionInfo;
    public Map<String, Object> debug;

    public Map<String, Object> toMap() {
        Map<String, Object> m = new LinkedHashMap<String, Object>();
        m.put("format", format);
        m.put("contentType", contentType);
        m.put("text", text);
        m.put("base64", base64);
        m.put("connectionInfo", connectionInfo);
        m.put("debug", debug);
        return m;
    }

    public static Map<String, Object> error(String code, String message) {
        Map<String, Object> m = new LinkedHashMap<String, Object>();
        m.put("error", message);
        m.put("code", code);
        return m;
    }
}
