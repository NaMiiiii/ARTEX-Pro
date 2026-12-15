package jmg.bridge;

import java.util.Map;

/** 单次生成请求 DTO。字段与规范 §1.6 的 worker 请求契约一致。 */
public class GenerateRequest {
    public String toolType;
    public String serverType;
    public String shellType;
    public String outputFormat;
    public String pass;
    public String key;
    public String headerName;
    public String headerValue;
    public String urlPattern;
    public String shellClassName;
    public String injectorClassName;
    public String gadgetType;
    public String exprEncoder;
    public boolean enableBypassJDKModule;
    public String customClassBase64;

    static String opt(Map<String, Object> m, String key) {
        Object v = m.get(key);
        return v == null ? null : (v instanceof String ? (String) v : String.valueOf(v));
    }

    static boolean bool(Map<String, Object> m, String key) {
        Object v = m.get(key);
        return v instanceof Boolean ? (Boolean) v : (v != null && "true".equalsIgnoreCase(String.valueOf(v)));
    }

    public static GenerateRequest from(Map<String, Object> m) throws WorkerError {
        GenerateRequest r = new GenerateRequest();
        r.toolType = opt(m, "toolType");
        r.serverType = opt(m, "serverType");
        r.shellType = opt(m, "shellType");
        r.outputFormat = opt(m, "outputFormat");
        r.pass = opt(m, "pass");
        r.key = opt(m, "key");
        r.headerName = opt(m, "headerName");
        r.headerValue = opt(m, "headerValue");
        r.urlPattern = opt(m, "urlPattern");
        r.shellClassName = opt(m, "shellClassName");
        r.injectorClassName = opt(m, "injectorClassName");
        r.gadgetType = opt(m, "gadgetType");
        r.exprEncoder = opt(m, "exprEncoder");
        r.enableBypassJDKModule = bool(m, "enableBypassJDKModule");
        r.customClassBase64 = opt(m, "customClassBase64");
        if ("".equals(r.exprEncoder)) r.exprEncoder = null;
        if ("".equals(r.gadgetType)) r.gadgetType = null;
        return r;
    }
}
