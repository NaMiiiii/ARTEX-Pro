package gz.bridge;

import core.annotation.PluginAnnotation;
import core.annotation.PropertyAnnotation;
import core.c2profile.C2Profile;
import core.imp.Plugin;
import java.awt.Font;
import java.io.File;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.util.ArrayList;
import java.util.Enumeration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.jar.JarEntry;
import java.util.jar.JarFile;
import org.yaml.snakeyaml.Yaml;

/**
 * 哥斯拉 GUI 运行时适配层。
 *
 * ApplicationContext 的静态块会创建 JFrame，并在 headless 下因 systemDefaultFont 为 null 中断初始化。
 * 这里在类初始化前用 Unsafe 写入一个非 null 字体，使静态块中的字体探测失败后仍保留该值，
 * 从而让 scanPayload/scanCryption/scanPlugin 正常完成，且不创建任何窗口。
 */
public final class RuntimeAdapter {
    private static volatile boolean initialized;

    private RuntimeAdapter() {}

    public static synchronized void init() {
        if (initialized) return;
        System.setProperty("java.awt.headless", "true");
        try {
            ClassLoader loader = Thread.currentThread().getContextClassLoader();
            Class<?> app = Class.forName("core.ApplicationContext", false, loader);

            Class<?> unsafeClass = Class.forName("sun.misc.Unsafe");
            Field theUnsafe = unsafeClass.getDeclaredField("theUnsafe");
            theUnsafe.setAccessible(true);
            Object unsafe = theUnsafe.get(null);
            Method staticFieldOffset = unsafeClass.getMethod("staticFieldOffset", Field.class);
            Method putObject = unsafeClass.getMethod("putObject", Object.class, long.class, Object.class);

            Field fontField = app.getDeclaredField("systemDefaultFont");
            long offset = ((Long) staticFieldOffset.invoke(unsafe, fontField)).longValue();
            putObject.invoke(unsafe, app, offset, new Font("Dialog", Font.PLAIN, 13));

            Class.forName("core.ApplicationContext", true, loader);

            // StartProcessor 与 C2Channel 的生成后处理会弹 ChooseProcessor/ChooseEscapes 对话框。
            // Web worker 不做交互式混淆，清空处理器表以保持 headless 可预测。
            Class<?> startProcessor = Class.forName("core.shellprocessor.StartProcessor", true, loader);
            Object processors = startProcessor.getField("processors").get(null);
            if (processors instanceof Map) ((Map<?, ?>) processors).clear();

            validateRegistry(app);

            // 哥斯拉 GUI 客户端默认信任任意 HTTPS 证书（util.http.Http 的 static 块
            // 调用 trustAllHttpsCertificates + TrustAnyHostnameVerifier）。该类为懒加载，
            // worker 显式触发其初始化，保证自签/过期证书目标可正常建立会话。
            Class.forName("util.http.Http", true, loader);

            initialized = true;
        } catch (Dto.GzError e) {
            throw e;
        } catch (Throwable e) {
            throw new Dto.GzError(500, "INIT_FAILED", "哥斯拉运行时初始化失败");
        }
    }

    private static void validateRegistry(Class<?> app) throws Exception {
        Object payloads = app.getMethod("getAllPayload").invoke(null);
        if (!(payloads instanceof String[]) || ((String[]) payloads).length != 5) {
            throw new IllegalStateException("payload 注册表数量异常");
        }
        int cryptionCount = 0;
        for (String payload : (String[]) payloads) {
            Object list = app.getMethod("getAllCryption", String.class).invoke(null, payload);
            if (list instanceof String[]) cryptionCount += ((String[]) list).length;
        }
        if (cryptionCount != 27) {
            throw new IllegalStateException("cryption 注册表数量异常");
        }
        Object c = app.getMethod("getCryption", String.class, String.class)
                .invoke(null, "JavaDynamicPayload", "JAVA_AES_BASE64");
        if (c == null) {
            throw new IllegalStateException("JAVA_AES_BASE64 不可用");
        }
    }

    /** 按 @PropertyAnnotation 的默认值注入字段；suffix 支持请求覆盖与分号列表取首项。 */
    public static void injectProperties(Object target, String suffixOverride) {
        if (target == null) return;
        Class<?> type = target.getClass();
        while (type != null && type != Object.class) {
            for (Field field : type.getDeclaredFields()) {
                PropertyAnnotation annotation = field.getAnnotation(PropertyAnnotation.class);
                if (annotation == null) continue;
                String value = annotation.Value();
                if ("suffix".equals(field.getName())) {
                    if (suffixOverride != null && suffixOverride.trim().length() > 0) {
                        value = suffixOverride.trim();
                    } else {
                        value = firstSuffix(value);
                    }
                }
                try {
                    field.setAccessible(true);
                    if (field.getType() == String.class) {
                        field.set(target, value);
                    } else if (field.getType() == boolean.class) {
                        field.setBoolean(target, Boolean.parseBoolean(value));
                    } else if (field.getType() == int.class) {
                        field.setInt(target, Integer.parseInt(value));
                    } else if (field.getType() == long.class) {
                        field.setLong(target, Long.parseLong(value));
                    }
                } catch (RuntimeException e) {
                    throw Dto.bad("属性注入失败：" + field.getName());
                } catch (IllegalAccessException e) {
                    throw Dto.bad("属性注入失败：" + field.getName());
                }
            }
            type = type.getSuperclass();
        }
    }

    private static String firstSuffix(String raw) {
        if (raw == null || raw.length() == 0) return "";
        String[] parts = raw.split(";");
        for (String part : parts) {
            if (part != null && part.trim().length() > 0) return part.trim();
        }
        return "";
    }

    /** 插件仅返回注解元数据，不实例化插件类，避免加载 Swing 面板。 */
    public static List<Map<String, Object>> pluginMetadata() {
        List<Map<String, Object>> result = new ArrayList<Map<String, Object>>();
        try {
            URL location = core.ApplicationContext.class.getProtectionDomain().getCodeSource().getLocation();
            File jar = new File(location.toURI());
            JarFile jarFile = new JarFile(jar);
            Enumeration<JarEntry> entries = jarFile.entries();
            ClassLoader loader = Thread.currentThread().getContextClassLoader();
            while (entries.hasMoreElements()) {
                JarEntry entry = entries.nextElement();
                String name = entry.getName();
                if (!name.startsWith("shells/plugins/") || !name.endsWith(".class") || name.contains("$")) continue;
                String className = name.substring(0, name.length() - 6).replace('/', '.');
                try {
                    Class<?> type = Class.forName(className, false, loader);
                    if (!Plugin.class.isAssignableFrom(type) || !type.isAnnotationPresent(PluginAnnotation.class)) continue;
                    PluginAnnotation a = type.getAnnotation(PluginAnnotation.class);
                    Map<String, Object> item = new LinkedHashMap<String, Object>();
                    item.put("payload", a.payloadName());
                    item.put("name", a.Name());
                    item.put("displayName", a.DisplayName());
                    item.put("className", className);
                    result.add(item);
                } catch (Throwable ignored) {
                    // 单个插件元数据失败不影响整体能力清单。
                }
            }
            jarFile.close();
        } catch (Throwable e) {
            throw Dto.unavailable("插件清单读取失败");
        }
        return result;
    }

    /** 生成一个最小可用 C2Profile，不实例化插件、不读取外部 c2profile 目录。 */
    public static String defaultC2ProfileYaml() {
        C2Profile profile = new C2Profile();
        profile.supportPayload = new String[]{"JavaDynamicPayload", "PhpDynamicPayload", "CSharpDynamicPayload"};
        profile.requestEncryptionChain = "aes128->hex";
        profile.responseDecryptionChain = "base64";
        profile.staticVars.put("aes128Key", new byte[]{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16});
        profile.basicConfig.mergeResponseCookie = true;
        profile.basicConfig.clearup = false;
        profile.request.requestQueryString = "";
        profile.request.requestBody = C2Profile.CHANNEL_NAME.getBytes();
        profile.response.responseCode = 200;
        profile.response.responseBody = C2Profile.CHANNEL_NAME.getBytes();
        profile.response.responseHeaders.put("Content-Type", "text/html;charset=utf-8");
        return new Yaml().dump(profile);
    }
}
