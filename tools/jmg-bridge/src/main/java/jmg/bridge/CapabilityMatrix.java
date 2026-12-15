package jmg.bridge;

import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;

/**
 * 能力矩阵联合校验，依据设计文档 §2.4 与 jmg.core.util.InjectorUtil 的真实映射。
 * 上游 GUI 存在"非 Tomcat 可选 Jakarta*"缺陷（会走到空注入器名），Web 侧必须直接拒绝。
 */
public final class CapabilityMatrix {
    private CapabilityMatrix() {}

    public static final String[] TOOL_TYPES = {
        "Godzilla", "Behinder", "AntSword", "Suo5", "NeoreGeorg", "Custom"
    };
    public static final String[] SERVER_TYPES = {
        "Tomcat", "SpringMVC", "SpringWebFlux", "Jetty", "Resin", "WebLogic",
        "WebSphere", "Undertow", "GlassFish", "JBoss", "Tongweb", "Apusic", "BES", "InforSuite"
    };
    public static final String[] SHELL_TYPES = {
        "Listener", "Filter", "JakartaListener", "JakartaFilter", "Valve", "Interceptor", "WFHandlerMethod"
    };
    public static final String[] OUTPUT_FORMATS = {
        "CLASS", "BCEL", "JSP", "JAR", "JAR_AGENT", "JS", "BASE64", "BIGINTEGER"
    };
    public static final String[] GADGET_TYPES = {
        "JDK_AbstractTranslet", "XALAN_AbstractTranslet", "FastjsonGroovy", "SnakeYaml", "NONE"
    };
    public static final String[] EXPR_ENCODERS = {
        "EL", "SpEL", "OGNL", "FreeMarker", "Velocity", "ScriptEngineManager(JS)"
    };

    // 12 种标准 Servlet 容器（InjectorUtil.classMap 中具有 Listener/Filter 映射者）
    private static final Set<String> SERVLET_CONTAINERS = set(
        "Tomcat", "Jetty", "Resin", "WebLogic", "WebSphere", "Undertow",
        "GlassFish", "JBoss", "Apusic", "BES", "InforSuite", "Tongweb"
    );

    /** 依据 InjectorUtil.classMap，返回某 serverType 可用的 shellType 集合。 */
    private static Set<String> shellsFor(String serverType) {
        if ("Tomcat".equals(serverType)) {
            return set("Listener", "Filter", "JakartaListener", "JakartaFilter", "Valve");
        }
        if ("SpringMVC".equals(serverType)) return set("Interceptor");
        if ("SpringWebFlux".equals(serverType)) return set("WFHandlerMethod");
        if ("Tongweb".equals(serverType)) return set("Listener");
        if (SERVLET_CONTAINERS.contains(serverType)) return set("Listener", "Filter");
        return set();
    }

    private static Set<String> set(String... xs) {
        return new HashSet<String>(Arrays.asList(xs));
    }

    private static boolean oneOf(String v, String... xs) {
        if (v == null) return false;
        for (String x : xs) if (x.equals(v)) return true;
        return false;
    }

    /**
     * 校验请求组合。返回 null 表示合法；否则返回可直接展示的中文原因。
     */
    public static String validate(GenerateRequest r) {
        if (r.toolType == null || !oneOf(r.toolType, TOOL_TYPES)) return "工具类型不合法";
        if (r.serverType == null || !oneOf(r.serverType, SERVER_TYPES)) return "中间件/框架类型不合法";
        if (r.shellType == null || !oneOf(r.shellType, SHELL_TYPES)) return "组件类型不合法";
        if (r.outputFormat == null || !oneOf(r.outputFormat, OUTPUT_FORMATS)) return "输出格式不合法";

        // gadgetType 允许为 null（build 前由 GenerationService 补默认值）
        if (r.gadgetType != null && !oneOf(r.gadgetType, GADGET_TYPES)) return "漏洞封装类型不合法";
        if (r.exprEncoder != null && !oneOf(r.exprEncoder, EXPR_ENCODERS)) return "表达式封装类型不合法";

        Set<String> allowedShells = shellsFor(r.serverType);
        if (!allowedShells.contains(r.shellType)) {
            return "组件类型 " + r.shellType + " 不适用于 " + r.serverType;
        }

        // 上游缺陷拦截：Jakarta 系列与 Valve 仅 Tomcat 有注入模板
        if (("JakartaListener".equals(r.shellType) || "JakartaFilter".equals(r.shellType))
                && !"Tomcat".equals(r.serverType)) {
            return "JakartaListener/JakartaFilter 仅支持 Tomcat";
        }
        if ("Valve".equals(r.shellType) && !"Tomcat".equals(r.serverType)) {
            return "Valve 仅支持 Tomcat";
        }

        // WFHandlerMethod 仅 Godzilla 提供对应 shell
        if ("WFHandlerMethod".equals(r.shellType)) {
            if (!"Godzilla".equals(r.toolType)) return "WFHandlerMethod 仅 Godzilla 支持";
            if (!"SpringWebFlux".equals(r.serverType)) return "WFHandlerMethod 仅支持 SpringWebFlux";
        }
        if ("SpringWebFlux".equals(r.serverType) && !"Godzilla".equals(r.toolType)) {
            return "SpringWebFlux 仅 Godzilla 支持";
        }

        // AntSword 不含 SpringMVC/Interceptor 与 SpringWebFlux
        if ("AntSword".equals(r.toolType)
                && ("SpringMVC".equals(r.serverType) || "SpringWebFlux".equals(r.serverType))) {
            return "AntSword 不支持 SpringMVC/SpringWebFlux";
        }

        // SpringMVC 仅 Interceptor；非 SpringMVC 不支持 Interceptor
        if ("Interceptor".equals(r.shellType) && !"SpringMVC".equals(r.serverType)) {
            return "Interceptor 仅支持 SpringMVC";
        }

        // JAR_AGENT 仅 Tomcat / SpringMVC
        if ("JAR_AGENT".equals(r.outputFormat)
                && !("Tomcat".equals(r.serverType) || "SpringMVC".equals(r.serverType))) {
            return "JAR_AGENT 仅支持 Tomcat/SpringMVC";
        }

        return null;
    }
}
